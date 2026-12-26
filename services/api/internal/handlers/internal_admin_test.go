package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
	paymentpkg "github.com/konghang/ember/backend/internal/services/payment"
	redemptionpkg "github.com/konghang/ember/backend/internal/services/redemption"
	systempkg "github.com/konghang/ember/backend/internal/services/system"
	userpkg "github.com/konghang/ember/backend/internal/services/user"
)

type stubAdminConfig map[string]string

func (s stubAdminConfig) GetString(key string) string { return s[key] }

type stubAdminSessions struct {
	sessions []embyint.EmbySession
	err      error
}

func (s *stubAdminSessions) GetSessions() ([]embyint.EmbySession, error) { return s.sessions, s.err }

type stubAdminSystem struct {
	info    *systempkg.SystemInfo
	embyErr error
}

func (s *stubAdminSystem) GetSystemInfo() (*systempkg.SystemInfo, error) { return s.info, nil }
func (s *stubAdminSystem) TestEmbyConnection() error                     { return s.embyErr }

type stubAdminMedia struct {
	stats *embyint.MediaStats
}

func (s *stubAdminMedia) GetMediaStats() (*embyint.MediaStats, error) { return s.stats, nil }

type stubAdminUser struct {
	listResp   *userpkg.GetUsersResponse
	extendResp *userpkg.UserView
	extendErr  error
	resetPwd   string
	resetErr   error
}

func (s *stubAdminUser) GetUsers(req *userpkg.GetUsersRequest) (*userpkg.GetUsersResponse, error) {
	return s.listResp, nil
}
func (s *stubAdminUser) ExtendExpiry(ctx context.Context, userID string, days int) (*userpkg.UserView, error) {
	return s.extendResp, s.extendErr
}
func (s *stubAdminUser) ResetPassword(ctx context.Context, userID string, newPassword string) error {
	s.resetPwd = newPassword
	return s.resetErr
}

type stubAdminPolicy struct {
	lastDisabled bool
	lastOperator string
	err          error
}

func (s *stubAdminPolicy) UpdateUserEmbyAccessWithContext(ctx context.Context, userID string, disabled bool, operatorID string) error {
	s.lastDisabled = disabled
	s.lastOperator = operatorID
	return s.err
}

type stubAdminPayment struct {
	groups *paymentpkg.GetPlanGroupsResponse
}

func (s *stubAdminPayment) GetPlanGroups() (*paymentpkg.GetPlanGroupsResponse, error) {
	return s.groups, nil
}

type stubAdminRedemption struct {
	created *models.RedemptionCode
	err     error
}

func (s *stubAdminRedemption) CreateRedemptionCode(ctx context.Context, req *redemptionpkg.CreateRedemptionCodeRequest) (*models.RedemptionCode, error) {
	return s.created, s.err
}

type stubAdminDevice struct {
	err          error
	lastDeviceID string
	lastOperator string
}

func (s *stubAdminDevice) LogoutDeviceWithContext(ctx context.Context, deviceID, operatorID string) error {
	s.lastDeviceID = deviceID
	s.lastOperator = operatorID
	return s.err
}

func TestInternalAdminHandlerAuthorizationAndFlows(t *testing.T) {
	gin.SetMode(gin.TestMode)

	exp := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	email := "alice@example.com"
	tgID := int64(2002)

	userStub := &stubAdminUser{
		listResp: &userpkg.GetUsersResponse{
			Data: []userpkg.UserView{{
				User:                   models.User{ID: "u_1", Username: "alice", Email: email, Role: "user", IsActive: true, TelegramID: &tgID, ExpiresAt: &exp},
				EffectivePlanGroup:     "vip",
				EffectivePlanGroupName: "VIP",
			}},
			Total: 1,
		},
		extendResp: &userpkg.UserView{User: models.User{ID: "u_1", Username: "alice", ExpiresAt: &exp}},
	}
	policyStub := &stubAdminPolicy{}
	deviceStub := &stubAdminDevice{}

	usersByID := map[string]*models.User{
		"u_1":     {ID: "u_1", Username: "alice", Role: "user", IsActive: true},
		"admin_1": {ID: "admin_1", Username: "root", Role: "admin", IsActive: true},
	}

	h := &InternalAdminHandler{
		config: stubAdminConfig{
			"TELEGRAM_ADMIN_CHAT_ID": "90001",
			"CRON_TIMEZONE":          "Asia/Shanghai",
		},
		sessions: &stubAdminSessions{
			sessions: []embyint.EmbySession{
				{ID: "s1", UserName: "alice", Client: "Infuse", DeviceName: "Apple TV", NowPlayingItem: &embyint.EmbyNowPlayingItem{Name: "Dune", Type: "Movie", RunTimeTicks: 1000}},
				{ID: "s2", UserName: "idle", Client: "Web"},
			},
		},
		system: &stubAdminSystem{info: &systempkg.SystemInfo{UserCount: 10, ActiveUserCount: 8, RedemptionCodeCount: 5}},
		media:  &stubAdminMedia{stats: &embyint.MediaStats{MovieCount: 100, SeriesCount: 20, EpisodeCount: 300}},
		user:   userStub,
		policy: policyStub,
		payment: &stubAdminPayment{
			groups: &paymentpkg.GetPlanGroupsResponse{Data: []paymentpkg.PlanGroupView{{PlanGroup: models.PlanGroup{Key: "vip", Name: "VIP"}}}},
		},
		redemption: &stubAdminRedemption{
			created: &models.RedemptionCode{Code: "EMBER-ABCD", RegistrationPlanGroup: "vip", ValidityType: "duration", DefaultDays: 30},
		},
		device: deviceStub,
		countPendingFn: func(ctx context.Context) (int64, error) {
			return 2, nil
		},
		loadUserByIDFn: func(ctx context.Context, userID string) (*models.User, error) {
			u, ok := usersByID[userID]
			if !ok {
				return nil, errors.New("not found")
			}
			return u, nil
		},
	}

	r := gin.New()
	r.GET("/api/v1/internal/admin/sessions", h.GetSessions)
	r.GET("/api/v1/internal/admin/status", h.GetStatus)
	r.POST("/api/v1/internal/admin/users/search", h.SearchUsers)
	r.POST("/api/v1/internal/admin/users/:id/extend", h.ExtendUserExpiry)
	r.PUT("/api/v1/internal/admin/users/:id/emby-access", h.UpdateUserEmbyAccess)
	r.POST("/api/v1/internal/admin/users/:id/reset-password", h.ResetUserPassword)
	r.GET("/api/v1/internal/admin/plan-groups", h.GetPlanGroups)
	r.POST("/api/v1/internal/admin/redemption-codes", h.CreateRedemptionCode)
	r.POST("/api/v1/internal/admin/devices/logout/:deviceId", h.LogoutDevice)

	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. 非管理员越权拦截
	if w := call(http.MethodGet, "/api/v1/internal/admin/sessions?adminTelegramId=11111", ""); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin, got %d", w.Code)
	}

	// 2. /sessions 只返回正在播放的会话
	w := call(http.MethodGet, "/api/v1/internal/admin/sessions?adminTelegramId=90001", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 sessions, got %d", w.Code)
	}
	var sessResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &sessResp)
	if int(sessResp["total"].(float64)) != 1 {
		t.Fatalf("expected 1 playing session, got %+v", sessResp)
	}

	// 3. /status
	w = call(http.MethodGet, "/api/v1/internal/admin/status?adminTelegramId=90001", "")
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"embyConnected":true`)) {
		t.Fatalf("unexpected status response: code=%d body=%s", w.Code, w.Body.String())
	}

	// 4. /users/search
	w = call(http.MethodPost, "/api/v1/internal/admin/users/search", `{"adminTelegramId":90001,"keyword":"alice"}`)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"username":"alice"`)) {
		t.Fatalf("unexpected search response: code=%d body=%s", w.Code, w.Body.String())
	}

	// 5. 禁止重置管理员密码
	w = call(http.MethodPost, "/api/v1/internal/admin/users/admin_1/reset-password", `{"adminTelegramId":90001}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 resetting admin password, got %d", w.Code)
	}

	// 6. 正常重置普通用户密码
	w = call(http.MethodPost, "/api/v1/internal/admin/users/u_1/reset-password", `{"adminTelegramId":90001}`)
	if w.Code != http.StatusOK || len(userStub.resetPwd) != 12 {
		t.Fatalf("expected 200 and 12-char temp password, got code=%d len=%d", w.Code, len(userStub.resetPwd))
	}

	// 7. 延期与 Emby 访问开关
	w = call(http.MethodPost, "/api/v1/internal/admin/users/u_1/extend", `{"adminTelegramId":90001,"days":30}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 extend, got %d", w.Code)
	}
	w = call(http.MethodPut, "/api/v1/internal/admin/users/u_1/emby-access", `{"adminTelegramId":90001,"disabled":true}`)
	if w.Code != http.StatusOK || !policyStub.lastDisabled || policyStub.lastOperator != "telegram_bot:90001" {
		t.Fatalf("unexpected emby-access result: code=%d disabled=%v op=%s", w.Code, policyStub.lastDisabled, policyStub.lastOperator)
	}

	// 8. 生成兑换码与分组列表
	w = call(http.MethodGet, "/api/v1/internal/admin/plan-groups?adminTelegramId=90001", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 plan-groups, got %d", w.Code)
	}
	w = call(http.MethodPost, "/api/v1/internal/admin/redemption-codes", `{"adminTelegramId":90001,"registrationPlanGroup":"vip","validityType":"duration","defaultDays":30}`)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"EMBER-ABCD"`)) {
		t.Fatalf("unexpected create code response: code=%d body=%s", w.Code, w.Body.String())
	}

	// 9. 设备注销及已离线幂等
	w = call(http.MethodPost, "/api/v1/internal/admin/devices/logout/dev-1", `{"adminTelegramId":90001,"riskEventId":"evt-1"}`)
	if w.Code != http.StatusOK || deviceStub.lastDeviceID != "dev-1" || deviceStub.lastOperator != "telegram_bot:90001" {
		t.Fatalf("unexpected device logout: code=%d dev=%s op=%s", w.Code, deviceStub.lastDeviceID, deviceStub.lastOperator)
	}
	deviceStub.err = errors.New("device not found")
	w = call(http.MethodPost, "/api/v1/internal/admin/devices/logout/dev-1", `{"adminTelegramId":90001}`)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"alreadyOffline":true`)) {
		t.Fatalf("expected idempotent alreadyOffline=true, got code=%d body=%s", w.Code, w.Body.String())
	}
}
