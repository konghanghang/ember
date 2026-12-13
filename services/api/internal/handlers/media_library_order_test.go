package handlers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
)

func TestHandlePolicyErrorMapsViewOrderErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name string
		err  error
		code int
	}{
		{"mismatch", policypkg.ErrViewOrderMismatch, http.StatusBadRequest},
		{"unavailable", fmt.Errorf("%w: connection refused", policypkg.ErrViewOrderUnavailable), http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			handlePolicyError(c, tc.err)
			if w.Code != tc.code {
				t.Fatalf("want %d, got %d", tc.code, w.Code)
			}
			if tc.name == "unavailable" && w.Body.String() != `{"error":"媒体库顺序暂时不可用，请稍后重试"}` {
				t.Fatalf("upstream detail must not leak: %s", w.Body.String())
			}
		})
	}
}

type fakeDefaultViewOrderManager struct {
	order      *policypkg.DefaultViewOrder
	saveErr    error
	savedIDs   []string
	savedBy    string
	startErr   error
	retryErr   error
	status     *policypkg.DefaultViewOrderApplyStatus
	affected   int
	startCalls int
}

func (f *fakeDefaultViewOrderManager) GetDefaultViewOrder() (*policypkg.DefaultViewOrder, error) {
	return f.order, nil
}

func (f *fakeDefaultViewOrderManager) SaveDefaultViewOrder(ctx context.Context, ids []string, updatedBy string) (*policypkg.DefaultViewOrder, error) {
	f.savedIDs = ids
	f.savedBy = updatedBy
	if f.saveErr != nil {
		return nil, f.saveErr
	}
	return f.order, nil
}

func (f *fakeDefaultViewOrderManager) PreviewApply() (*policypkg.DefaultViewOrderApplyPreview, error) {
	return &policypkg.DefaultViewOrderApplyPreview{AffectedUserCount: f.affected}, nil
}

func (f *fakeDefaultViewOrderManager) StartApply(ctx context.Context) (*policypkg.DefaultViewOrderApplyStatus, error) {
	f.startCalls++
	if f.startErr != nil {
		return nil, f.startErr
	}
	return f.status, nil
}

func (f *fakeDefaultViewOrderManager) ApplyStatus() *policypkg.DefaultViewOrderApplyStatus {
	return f.status
}

func (f *fakeDefaultViewOrderManager) RetryFailed(ctx context.Context) (*policypkg.DefaultViewOrderApplyStatus, error) {
	if f.retryErr != nil {
		return nil, f.retryErr
	}
	return f.status, nil
}

type fakeTelegramViewOrderService struct {
	getErr       error
	saveErr      error
	lastTelegram int64
	lastIDs      []string
}

func (f *fakeTelegramViewOrderService) GetTelegramUserViewOrder(ctx context.Context, telegramID int64) (*policypkg.UserViewOrder, error) {
	f.lastTelegram = telegramID
	if f.getErr != nil {
		return nil, f.getErr
	}
	return &policypkg.UserViewOrder{Libraries: []policypkg.UserViewOrderItem{{ID: "lib_a", Name: "电影", Type: "movies"}}}, nil
}

func (f *fakeTelegramViewOrderService) SaveTelegramUserViewOrder(ctx context.Context, telegramID int64, ids []string) (*policypkg.UserViewOrder, error) {
	f.lastTelegram = telegramID
	f.lastIDs = ids
	if f.saveErr != nil {
		return nil, f.saveErr
	}
	return &policypkg.UserViewOrder{Libraries: []policypkg.UserViewOrderItem{{ID: "lib_b", Name: "剧集", Type: "tvshows"}}}, nil
}

func newMediaLibraryOrderTestRouter(manager *fakeDefaultViewOrderManager, telegram *fakeTelegramViewOrderService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewMediaLibraryOrderHandlerWithDeps(manager, telegram)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("userID", "admin_1") })
	r.GET("/default-order", h.GetDefaultOrder)
	r.PUT("/default-order", h.UpdateDefaultOrder)
	r.GET("/default-order/apply-preview", h.PreviewApplyDefaultOrder)
	r.POST("/default-order/apply", h.ApplyDefaultOrder)
	r.GET("/default-order/apply-status", h.GetApplyDefaultOrderStatus)
	r.POST("/default-order/apply-retry-failed", h.RetryFailedDefaultOrder)
	r.POST("/telegram/order", h.GetTelegramOrder)
	r.PUT("/telegram/order", h.UpdateTelegramOrder)
	return r
}

func serveMediaLibraryOrder(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestDefaultOrderHandlersReturnDataPayloads(t *testing.T) {
	manager := &fakeDefaultViewOrderManager{
		order: &policypkg.DefaultViewOrder{Configured: true, Libraries: []policypkg.MediaLibraryOption{{ID: "lib_a", Name: "电影", Type: "movies", ItemCount: 2}}},
		status: &policypkg.DefaultViewOrderApplyStatus{
			Status:   policypkg.DefaultViewOrderStatusIdle,
			Failures: []policypkg.DefaultViewOrderApplyFailure{},
		},
		affected: 5,
	}
	r := newMediaLibraryOrderTestRouter(manager, &fakeTelegramViewOrderService{})

	w := serveMediaLibraryOrder(r, http.MethodGet, "/default-order", "")
	if w.Code != http.StatusOK || w.Body.String() != `{"data":{"configured":true,"libraries":[{"id":"lib_a","name":"电影","type":"movies","itemCount":2}]}}` {
		t.Fatalf("unexpected GET response: %d %s", w.Code, w.Body.String())
	}

	w = serveMediaLibraryOrder(r, http.MethodPut, "/default-order", `{"libraryIds":["lib_a"]}`)
	if w.Code != http.StatusOK || manager.savedBy != "admin_1" || len(manager.savedIDs) != 1 {
		t.Fatalf("unexpected PUT: %d %s saved=%v by=%s", w.Code, w.Body.String(), manager.savedIDs, manager.savedBy)
	}

	w = serveMediaLibraryOrder(r, http.MethodGet, "/default-order/apply-preview", "")
	if w.Code != http.StatusOK || w.Body.String() != `{"data":{"affectedUserCount":5}}` {
		t.Fatalf("unexpected preview: %d %s", w.Code, w.Body.String())
	}

	w = serveMediaLibraryOrder(r, http.MethodGet, "/default-order/apply-status", "")
	if w.Code != http.StatusOK || w.Body.String() != `{"data":{"status":"idle","total":0,"completed":0,"failed":0,"failures":[]}}` {
		t.Fatalf("unexpected status: %d %s", w.Code, w.Body.String())
	}
}

func TestDefaultOrderHandlersMapErrors(t *testing.T) {
	cases := []struct {
		name    string
		manager *fakeDefaultViewOrderManager
		method  string
		path    string
		body    string
		code    int
	}{
		{"put mismatch", &fakeDefaultViewOrderManager{saveErr: policypkg.ErrViewOrderMismatch}, http.MethodPut, "/default-order", `{"libraryIds":["x"]}`, http.StatusBadRequest},
		{"put bad body", &fakeDefaultViewOrderManager{}, http.MethodPut, "/default-order", `{`, http.StatusBadRequest},
		{"apply unconfigured", &fakeDefaultViewOrderManager{startErr: policypkg.ErrDefaultViewOrderNotConfigured}, http.MethodPost, "/default-order/apply", "", http.StatusBadRequest},
		{"apply running", &fakeDefaultViewOrderManager{startErr: policypkg.ErrDefaultViewOrderBatchRunning}, http.MethodPost, "/default-order/apply", "", http.StatusConflict},
		{"retry no failures", &fakeDefaultViewOrderManager{retryErr: policypkg.ErrDefaultViewOrderNoFailures}, http.MethodPost, "/default-order/apply-retry-failed", "", http.StatusBadRequest},
		{"retry running", &fakeDefaultViewOrderManager{retryErr: policypkg.ErrDefaultViewOrderBatchRunning}, http.MethodPost, "/default-order/apply-retry-failed", "", http.StatusConflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newMediaLibraryOrderTestRouter(tc.manager, &fakeTelegramViewOrderService{})
			w := serveMediaLibraryOrder(r, tc.method, tc.path, tc.body)
			if w.Code != tc.code {
				t.Fatalf("want %d, got %d %s", tc.code, w.Code, w.Body.String())
			}
		})
	}
}

func TestTelegramOrderHandlers(t *testing.T) {
	telegram := &fakeTelegramViewOrderService{}
	r := newMediaLibraryOrderTestRouter(&fakeDefaultViewOrderManager{}, telegram)

	w := serveMediaLibraryOrder(r, http.MethodPost, "/telegram/order", `{"telegramId":42}`)
	if w.Code != http.StatusOK || telegram.lastTelegram != 42 || w.Body.String() != `{"data":{"libraries":[{"id":"lib_a","name":"电影","type":"movies"}]}}` {
		t.Fatalf("unexpected telegram GET: %d %s", w.Code, w.Body.String())
	}

	w = serveMediaLibraryOrder(r, http.MethodPut, "/telegram/order", `{"telegramId":42,"libraryIds":["lib_b","lib_a"]}`)
	if w.Code != http.StatusOK || len(telegram.lastIDs) != 2 || telegram.lastIDs[0] != "lib_b" {
		t.Fatalf("unexpected telegram PUT: %d %s ids=%v", w.Code, w.Body.String(), telegram.lastIDs)
	}

	if w = serveMediaLibraryOrder(r, http.MethodPost, "/telegram/order", `{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("missing telegramId must be rejected, got %d", w.Code)
	}

	errCases := []struct {
		name string
		err  error
		code int
	}{
		{"not bound", policypkg.ErrTelegramNotBound, http.StatusBadRequest},
		{"emby not bound", policypkg.ErrUserEmbyNotBound, http.StatusBadRequest},
		{"mismatch", policypkg.ErrViewOrderMismatch, http.StatusBadRequest},
		{"unavailable", fmt.Errorf("%w: timeout", policypkg.ErrViewOrderUnavailable), http.StatusServiceUnavailable},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			failing := &fakeTelegramViewOrderService{getErr: tc.err, saveErr: tc.err}
			r := newMediaLibraryOrderTestRouter(&fakeDefaultViewOrderManager{}, failing)
			if w := serveMediaLibraryOrder(r, http.MethodPost, "/telegram/order", `{"telegramId":1}`); w.Code != tc.code {
				t.Fatalf("GET want %d, got %d", tc.code, w.Code)
			}
			if w := serveMediaLibraryOrder(r, http.MethodPut, "/telegram/order", `{"telegramId":1,"libraryIds":[]}`); w.Code != tc.code {
				t.Fatalf("PUT want %d, got %d", tc.code, w.Code)
			}
		})
	}
}
