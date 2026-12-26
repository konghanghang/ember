package handlers

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	devicepkg "github.com/konghang/ember/backend/internal/services/device"
	mediapkg "github.com/konghang/ember/backend/internal/services/media"
	paymentpkg "github.com/konghang/ember/backend/internal/services/payment"
	"github.com/konghang/ember/backend/internal/services/permission"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
	redemptionpkg "github.com/konghang/ember/backend/internal/services/redemption"
	systempkg "github.com/konghang/ember/backend/internal/services/system"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
	userpkg "github.com/konghang/ember/backend/internal/services/user"
	"gorm.io/gorm"
)

const tempPasswordAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789"

type internalAdminConfigReader interface {
	GetString(key string) string
	ResolveString(key string) (string, string, error)
}

type internalAdminSessionReader interface {
	GetSessions() ([]embyint.EmbySession, error)
}

type internalAdminSystemService interface {
	GetSystemInfo() (*systempkg.SystemInfo, error)
	TestEmbyConnection() error
}

type internalAdminMediaService interface {
	GetMediaStats() (*embyint.MediaStats, error)
}

type internalAdminUserService interface {
	GetUsers(req *userpkg.GetUsersRequest) (*userpkg.GetUsersResponse, error)
	ExtendExpiry(ctx context.Context, userID string, days int) (*userpkg.UserView, error)
	ResetPassword(ctx context.Context, userID string, newPassword string) error
}

type internalAdminPolicyService interface {
	UpdateUserEmbyAccessWithContext(ctx context.Context, userID string, disabled bool, operatorID string) error
}

type internalAdminPaymentService interface {
	GetPlanGroups() (*paymentpkg.GetPlanGroupsResponse, error)
}

type internalAdminRedemptionService interface {
	CreateRedemptionCode(req *redemptionpkg.CreateRedemptionCodeRequest) (*models.RedemptionCode, error)
}

type internalAdminDeviceService interface {
	LogoutDeviceWithContext(ctx context.Context, deviceID, operatorID string) error
}

// InternalAdminHandler 提供供 Telegram Bot 管理员私聊调用的双层鉴权运维接口。
type InternalAdminHandler struct {
	lookupOperator func(context.Context, int64) (string, error)
	config         internalAdminConfigReader
	sessions       internalAdminSessionReader
	system         internalAdminSystemService
	media          internalAdminMediaService
	user           internalAdminUserService
	policy         internalAdminPolicyService
	payment        internalAdminPaymentService
	redemption     internalAdminRedemptionService
	device         internalAdminDeviceService
	countPendingFn func(ctx context.Context) (int64, error)
	loadUserByIDFn func(ctx context.Context, userID string) (*models.User, error)
}

// NewInternalAdminHandler 创建 Telegram Bot 管理员内部运维处理器。
func NewInternalAdminHandler() *InternalAdminHandler {
	embySvc := embyint.GetSharedService()
	return &InternalAdminHandler{
		lookupOperator: telegrampkg.LookupOperator,
		config:         configpkg.NewConfigService(),
		sessions:       embySvc,
		system:         systempkg.NewSystemService(),
		media:          mediapkg.NewMediaService(),
		user:           userpkg.NewUserService(),
		policy:         policypkg.NewService(embySvc),
		payment:        paymentpkg.NewPaymentService(),
		redemption:     &redemptionpkg.RedemptionCodeService{},
		device:         devicepkg.NewDeviceService(),
		countPendingFn: func(ctx context.Context) (int64, error) {
			var count int64
			err := db.DB.WithContext(ctx).Model(&models.Subscription{}).
				Where("status = ?", models.SubscriptionPending).Count(&count).Error
			return count, err
		},
		loadUserByIDFn: func(ctx context.Context, userID string) (*models.User, error) {
			var u models.User
			err := db.DB.WithContext(ctx).Where("id = ?", userID).First(&u).Error
			if err != nil {
				return nil, err
			}
			return &u, nil
		},
	}
}

func (h *InternalAdminHandler) authorizeAdminTelegramID(c *gin.Context, adminTelegramID int64) bool {
	audit.Bot(c.Request.Context(), adminTelegramID)
	if adminTelegramID <= 0 {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权执行管理员操作"})
		return false
	}
	configuredRaw := strings.TrimSpace(h.config.GetString("TELEGRAM_ADMIN_CHAT_ID"))
	if configuredRaw == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "未配置管理员 Telegram Chat ID"})
		return false
	}
	configuredID, err := strconv.ParseInt(configuredRaw, 10, 64)
	if err != nil || configuredID != adminTelegramID {
		logging.InfoCtx(c.Request.Context(), "[InternalAdmin] 拒绝越权管理请求 adminTelegramId=%d", adminTelegramID)
		c.JSON(http.StatusForbidden, gin.H{"error": "无权执行管理员操作"})
		return false
	}
	return true
}

func parseAdminTelegramIDQuery(c *gin.Context) int64 {
	raw := strings.TrimSpace(c.Query("adminTelegramId"))
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// GetSessions 查询当前 Emby 实时活跃播放会话。
// GET /api/v1/internal/admin/sessions?adminTelegramId=...
func (h *InternalAdminHandler) GetSessions(c *gin.Context) {
	adminID := parseAdminTelegramIDQuery(c)
	if !h.authorizeAdminTelegramID(c, adminID) {
		return
	}

	rawSessions, err := h.sessions.GetSessions()
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	type sessionItem struct {
		ID            string `json:"id"`
		UserName      string `json:"userName"`
		Client        string `json:"client"`
		DeviceName    string `json:"deviceName"`
		ItemName      string `json:"itemName,omitempty"`
		SeriesName    string `json:"seriesName,omitempty"`
		ItemType      string `json:"itemType,omitempty"`
		PlayMethod    string `json:"playMethod,omitempty"`
		IsPaused      bool   `json:"isPaused"`
		PositionTicks int64  `json:"positionTicks"`
		RunTimeTicks  int64  `json:"runTimeTicks"`
	}

	playing := make([]sessionItem, 0, len(rawSessions))
	for _, s := range rawSessions {
		if s.NowPlayingItem == nil {
			continue
		}
		item := sessionItem{
			ID:           s.ID,
			UserName:     s.UserName,
			Client:       s.Client,
			DeviceName:   s.DeviceName,
			ItemName:     s.NowPlayingItem.Name,
			SeriesName:   s.NowPlayingItem.SeriesName,
			ItemType:     s.NowPlayingItem.Type,
			RunTimeTicks: s.NowPlayingItem.RunTimeTicks,
		}
		if s.PlayState != nil {
			item.PlayMethod = s.PlayState.PlayMethod
			item.IsPaused = s.PlayState.IsPaused
			item.PositionTicks = s.PlayState.PositionTicks
		}
		playing = append(playing, item)
	}

	c.JSON(http.StatusOK, gin.H{
		"data":  playing,
		"total": len(playing),
	})
}

// GetStatus 查询系统概览、Emby 连通性与待审核订阅数。
// GET /api/v1/internal/admin/status?adminTelegramId=...
func (h *InternalAdminHandler) GetStatus(c *gin.Context) {
	adminID := parseAdminTelegramIDQuery(c)
	if !h.authorizeAdminTelegramID(c, adminID) {
		return
	}

	sysInfo, err := h.system.GetSystemInfo()
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	embyConnected := true
	embyErrText := ""
	if err := h.system.TestEmbyConnection(); err != nil {
		embyConnected = false
		embyErrText = "Emby 连接异常"
	}

	var pendingSubs int64
	if h.countPendingFn != nil {
		if cnt, cntErr := h.countPendingFn(c.Request.Context()); cntErr == nil {
			pendingSubs = cnt
		}
	}

	var mediaStats *embyint.MediaStats
	if h.media != nil {
		if st, stErr := h.media.GetMediaStats(); stErr == nil {
			mediaStats = st
		}
	}

	loc := configpkg.LoadConfiguredTimezone()
	tzName := strings.TrimSpace(h.config.GetString("CRON_TIMEZONE"))
	if tzName == "" {
		tzName = loc.String()
	}

	c.JSON(http.StatusOK, gin.H{
		"embyConnected":        embyConnected,
		"embyError":            embyErrText,
		"userCount":            sysInfo.UserCount,
		"activeUserCount":      sysInfo.ActiveUserCount,
		"redemptionCodeCount":  sysInfo.RedemptionCodeCount,
		"pendingSubscriptions": pendingSubs,
		"mediaStats":           mediaStats,
		"checkedAt":            time.Now().In(loc).Format(time.RFC3339),
		"businessTimezone":     tzName,
	})
}

// SearchUsers 按用户名或邮箱搜索用户详情摘要（最多返回 5 条，不含敏感凭证）。
// POST /api/v1/internal/admin/users/search
func (h *InternalAdminHandler) SearchUsers(c *gin.Context) {
	var req struct {
		AdminTelegramID int64  `json:"adminTelegramId" binding:"required"`
		Keyword         string `json:"keyword" binding:"required"`
		Limit           int    `json:"limit"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	actor, allowed := h.authorizeUserAction(c, req.AdminTelegramID, "user.read")
	if !allowed {
		return
	}

	keyword := strings.TrimSpace(req.Keyword)
	if keyword == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入用户名或邮箱关键词"})
		return
	}
	limit := req.Limit
	if limit <= 0 || limit > 5 {
		limit = 5
	}

	resp, err := h.user.GetUsers(&userpkg.GetUsersRequest{
		Page:         1,
		PageSize:     limit,
		Search:       keyword,
		OperatorView: actor != "",
	})
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	type userSummary struct {
		ID                     string     `json:"id"`
		Username               string     `json:"username"`
		Email                  string     `json:"email"`
		Role                   string     `json:"role"`
		IsActive               bool       `json:"isActive"`
		IsExpired              bool       `json:"isExpired"`
		EmbyAccessDisabled     bool       `json:"embyAccessDisabled"`
		IsOperator             bool       `json:"isOperator"`
		TelegramBound          bool       `json:"telegramBound"`
		EffectivePlanGroup     string     `json:"effectivePlanGroup"`
		EffectivePlanGroupName string     `json:"effectivePlanGroupName"`
		ExpiresAt              *time.Time `json:"expiresAt"`
	}

	items := make([]userSummary, 0, len(resp.Data))
	for _, u := range resp.Data {
		if actor != "" {
			u.Email = permission.MaskEmail(u.Email)
		}
		items = append(items, userSummary{
			IsOperator:             u.IsOperator,
			ID:                     u.ID,
			Username:               u.Username,
			Email:                  u.Email,
			Role:                   u.Role,
			IsActive:               u.IsActive,
			IsExpired:              u.IsExpired,
			EmbyAccessDisabled:     u.EmbyAccessDisabled,
			TelegramBound:          u.TelegramID != nil,
			EffectivePlanGroup:     u.EffectivePlanGroup,
			EffectivePlanGroupName: u.EffectivePlanGroupName,
			ExpiresAt:              u.ExpiresAt,
		})
	}

	tzName := strings.TrimSpace(h.config.GetString("CRON_TIMEZONE"))
	if tzName == "" {
		tzName = "Asia/Shanghai"
	}

	c.JSON(http.StatusOK, gin.H{
		"data":             items,
		"total":            resp.Total,
		"businessTimezone": tzName,
	})
}

// ExtendUserExpiry 为指定用户延长有效期（复用现有合并延期逻辑）。
// POST /api/v1/internal/admin/users/:id/extend
func (h *InternalAdminHandler) ExtendUserExpiry(c *gin.Context) {
	var req struct {
		AdminTelegramID int64 `json:"adminTelegramId" binding:"required"`
		Days            int   `json:"days" binding:"required,min=1,max=3650"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if !h.authorizeAdminTelegramID(c, req.AdminTelegramID) {
		return
	}

	userID := strings.TrimSpace(c.Param("id"))
	updated, err := h.user.ExtendExpiry(c.Request.Context(), userID, req.Days)
	if err != nil {
		if errors.Is(err, userpkg.ErrUserNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	logging.InfoCtx(c.Request.Context(), "[InternalAdmin] action=extend_expiry source=telegram_bot adminTelegramId=%d userId=%s days=%d", req.AdminTelegramID, userID, req.Days)
	c.JSON(http.StatusOK, gin.H{
		"userId":    updated.ID,
		"username":  updated.Username,
		"days":      req.Days,
		"expiresAt": updated.ExpiresAt,
	})
}

// UpdateUserEmbyAccess 禁用或恢复指定用户的 Emby 访问权限。
// PUT /api/v1/internal/admin/users/:id/emby-access
func (h *InternalAdminHandler) UpdateUserEmbyAccess(c *gin.Context) {
	var req struct {
		AdminTelegramID int64  `json:"adminTelegramId" binding:"required"`
		Reason          string `json:"reason"`
		Disabled        bool   `json:"disabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	actor, allowed := h.authorizeUserAction(c, req.AdminTelegramID, "user.embyAccess")
	if !allowed {
		return
	}

	userID := strings.TrimSpace(c.Param("id"))
	operator := fmt.Sprintf("telegram_bot:%d", req.AdminTelegramID)
	ctx := c.Request.Context()
	if actor != "" {
		if strings.TrimSpace(req.Reason) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": permission.ErrReasonRequired.Error()})
			return
		}
		operator = actor
	}
	ctx = permission.WithOperator(ctx, actor, req.Reason)
	audit.Reason(ctx, req.Reason)
	if err := h.policy.UpdateUserEmbyAccessWithContext(ctx, userID, req.Disabled, operator); err != nil {
		if errors.Is(err, permission.ErrProtectedTarget) {
			protectedTarget(c)
			return
		}
		handlePolicyError(c, err)
		return
	}

	logging.InfoCtx(c.Request.Context(), "[InternalAdmin] action=update_emby_access source=telegram_bot adminTelegramId=%d userId=%s disabled=%v", req.AdminTelegramID, userID, req.Disabled)
	c.JSON(http.StatusOK, gin.H{
		"userId":   userID,
		"disabled": req.Disabled,
		"message":  "Emby 访问状态已更新",
	})
}

// ResetUserPassword 为普通用户生成一次性随机临时密码并重置（禁止重置管理员密码）。
// POST /api/v1/internal/admin/users/:id/reset-password
func (h *InternalAdminHandler) ResetUserPassword(c *gin.Context) {
	var req struct {
		AdminTelegramID int64 `json:"adminTelegramId" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if !h.authorizeAdminTelegramID(c, req.AdminTelegramID) {
		return
	}

	userID := strings.TrimSpace(c.Param("id"))
	target, err := h.loadUserByIDFn(c.Request.Context(), userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return
		}
		httpx.InternalError(c, err)
		return
	}
	if target.IsAdmin() {
		logging.InfoCtx(c.Request.Context(), "[InternalAdmin] action=reset_password outcome=rejected reason=target_is_admin adminTelegramId=%d userId=%s", req.AdminTelegramID, userID)
		c.JSON(http.StatusForbidden, gin.H{"error": "禁止通过 Bot 重置管理员密码"})
		return
	}

	tempPassword, err := generateRandomTemporaryPassword(12)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if err := h.user.ResetPassword(c.Request.Context(), userID, tempPassword); err != nil {
		httpx.InternalError(c, err)
		return
	}

	logging.InfoCtx(c.Request.Context(), "[InternalAdmin] action=reset_password source=telegram_bot adminTelegramId=%d userId=%s outcome=ok", req.AdminTelegramID, userID)
	c.JSON(http.StatusOK, gin.H{
		"userId":            target.ID,
		"username":          target.Username,
		"temporaryPassword": tempPassword,
	})
}

// GetPlanGroups 返回可选套餐分组列表，供 /gencode 交互式选择。
// GET /api/v1/internal/admin/plan-groups?adminTelegramId=...
func (h *InternalAdminHandler) GetPlanGroups(c *gin.Context) {
	adminID := parseAdminTelegramIDQuery(c)
	if !h.authorizeAdminTelegramID(c, adminID) {
		return
	}

	resp, err := h.payment.GetPlanGroups()
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

// CreateRedemptionCode 创建单张兑换码（maxUses=1）。
// POST /api/v1/internal/admin/redemption-codes
func (h *InternalAdminHandler) CreateRedemptionCode(c *gin.Context) {
	var req struct {
		AdminTelegramID       int64  `json:"adminTelegramId" binding:"required"`
		RegistrationPlanGroup string `json:"registrationPlanGroup" binding:"required"`
		ValidityType          string `json:"validityType"`
		DefaultDays           int    `json:"defaultDays"`
		Notes                 string `json:"notes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if !h.authorizeAdminTelegramID(c, req.AdminTelegramID) {
		return
	}

	validityType := strings.TrimSpace(req.ValidityType)
	if validityType == "" {
		validityType = "duration"
	}
	notes := strings.TrimSpace(req.Notes)
	if notes == "" {
		notes = fmt.Sprintf("telegram_bot:%d", req.AdminTelegramID)
	}

	created, err := h.redemption.CreateRedemptionCode(&redemptionpkg.CreateRedemptionCodeRequest{
		RedemptionCodeCreateOptions: redemptionpkg.RedemptionCodeCreateOptions{
			ValidityType:          validityType,
			MaxUses:               1,
			DefaultDays:           req.DefaultDays,
			RegistrationPlanGroup: strings.TrimSpace(req.RegistrationPlanGroup),
			Notes:                 notes,
		},
	})
	if err != nil {
		if errors.Is(err, redemptionpkg.ErrRegistrationPlanGroupRequired) ||
			errors.Is(err, redemptionpkg.ErrRegistrationPlanGroupNotFound) ||
			errors.Is(err, redemptionpkg.ErrRedemptionCodeInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	audit.Target(c.Request.Context(), "redemption-codes", created.ID, "")
	logging.InfoCtx(c.Request.Context(), "[InternalAdmin] action=create_redemption_code source=telegram_bot adminTelegramId=%d group=%s validityType=%s days=%d",
		req.AdminTelegramID, created.RegistrationPlanGroup, created.ValidityType, created.DefaultDays)
	c.JSON(http.StatusOK, gin.H{
		"code":                  created.Code,
		"registrationPlanGroup": created.RegistrationPlanGroup,
		"validityType":          created.ValidityType,
		"defaultDays":           created.DefaultDays,
	})
}

// LogoutDevice 强制注销指定设备并写入 device_actions 审计；设备已离线时按幂等成功返回。
// POST /api/v1/internal/admin/devices/logout/:deviceId
func (h *InternalAdminHandler) LogoutDevice(c *gin.Context) {
	var req struct {
		AdminTelegramID int64  `json:"adminTelegramId" binding:"required"`
		RiskEventID     string `json:"riskEventId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if !h.authorizeAdminTelegramID(c, req.AdminTelegramID) {
		return
	}

	deviceID := strings.TrimSpace(c.Param("deviceId"))
	if deviceID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "deviceId 不能为空"})
		return
	}

	operator := fmt.Sprintf("telegram_bot:%d", req.AdminTelegramID)
	err := h.device.LogoutDeviceWithContext(c.Request.Context(), deviceID, operator)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") || strings.Contains(err.Error(), "不存在") {
			logging.InfoCtx(c.Request.Context(), "[InternalAdmin] action=logout_device source=telegram_bot adminTelegramId=%d deviceId=%s outcome=already_offline", req.AdminTelegramID, deviceID)
			c.JSON(http.StatusOK, gin.H{
				"ok":             true,
				"alreadyOffline": true,
				"message":        "设备已离线或已注销",
			})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	logging.InfoCtx(c.Request.Context(), "[InternalAdmin] action=logout_device source=telegram_bot adminTelegramId=%d deviceId=%s riskEventId=%s outcome=ok",
		req.AdminTelegramID, deviceID, strings.TrimSpace(req.RiskEventID))
	c.JSON(http.StatusOK, gin.H{
		"ok":             true,
		"alreadyOffline": false,
		"message":        "设备已强制注销",
	})
}

func generateRandomTemporaryPassword(length int) (string, error) {
	buf := make([]byte, length)
	max := big.NewInt(int64(len(tempPasswordAlphabet)))
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		buf[i] = tempPasswordAlphabet[n.Int64()]
	}
	return string(buf), nil
}
