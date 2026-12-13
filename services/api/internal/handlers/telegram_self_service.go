package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	entitlementpkg "github.com/konghang/ember/backend/internal/services/entitlement"
	mediapkg "github.com/konghang/ember/backend/internal/services/media"
	p115accountpkg "github.com/konghang/ember/backend/internal/services/p115account"
	paymentpkg "github.com/konghang/ember/backend/internal/services/payment"
	playbackpkg "github.com/konghang/ember/backend/internal/services/playback"
	subscriptionpkg "github.com/konghang/ember/backend/internal/services/subscription"
	"gorm.io/gorm"
)

type telegramSelfSubscriptionService interface {
	GetUserSubscriptionsPaginated(userID string, status *models.SubscriptionStatus, page, pageSize int) (*subscriptionpkg.GetAllSubscriptionsResponse, error)
	DeleteSubscription(ctx context.Context, subscriptionID, userID string) error
	ResubmitSubscriptionWithResult(ctx context.Context, userID, subscriptionID string, req subscriptionpkg.ResubmitSubscriptionRequest) (*subscriptionpkg.CreateSubscriptionResult, error)
}

type telegramSelfMediaService interface {
	IsEmbyConfigured() bool
	GetEmbyConfig() (mediapkg.EmbyAccessConfig, error)
	GetLatestItems(ctx context.Context, embyUserID, itemType string, limit int) ([]embyint.EmbyItem, error)
}

type telegramSelfPlaybackProfileService interface {
	GetUserProfile(ctx context.Context, userID string, query playbackpkg.PlaybackProfileQuery) (*playbackpkg.UserPlaybackProfileResponse, error)
}

type telegramSelfRankingService interface {
	GetLatestRanking(ctx context.Context, period models.RankingPeriod) (*playbackpkg.RankingResult, error)
}

type telegramSelfPaymentService interface {
	GetPlansForUser(userID string) ([]paymentpkg.PlanView, error)
	CreateCheckoutSession(ctx context.Context, userID string, req *paymentpkg.CreateCheckoutRequest) (*paymentpkg.CreateCheckoutResponse, error)
}

type telegramSelfP115Service interface {
	GetPersonalAccount(ctx context.Context, userID string) (*p115accountpkg.PersonalAccountSummary, error)
	GetPersonalUsage(ctx context.Context, userID string) (*p115accountpkg.PersonalUsageSummary, error)
}

// TelegramSelfServiceHandler 承接 Bot 私聊用户自助查询、求片管理与快捷续费 Internal API。
type TelegramSelfServiceHandler struct {
	findUserByTelegramID func(telegramID int64) (*models.User, error)
	subscription         telegramSelfSubscriptionService
	media                telegramSelfMediaService
	playbackProfile      telegramSelfPlaybackProfileService
	ranking              telegramSelfRankingService
	payment              telegramSelfPaymentService
	p115                 telegramSelfP115Service
	loadTZ               func() *time.Location
}

// NewTelegramSelfServiceHandler 构造默认装配的 Bot 用户自助服务处理器。
func NewTelegramSelfServiceHandler(p115Service *p115accountpkg.Service) *TelegramSelfServiceHandler {
	var p115 telegramSelfP115Service
	if p115Service != nil {
		p115 = p115Service
	}
	return &TelegramSelfServiceHandler{
		findUserByTelegramID: func(telegramID int64) (*models.User, error) {
			var user models.User
			if err := db.DB.Where(`"telegram_id" = ?`, telegramID).First(&user).Error; err != nil {
				return nil, err
			}
			return &user, nil
		},
		subscription:    subscriptionpkg.NewSubscriptionService(),
		media:           mediapkg.NewMediaService(),
		playbackProfile: playbackpkg.NewUserPlaybackProfileService(),
		ranking:         playbackpkg.NewPlaybackRankingService(),
		payment:         paymentpkg.NewPaymentService(),
		p115:            p115,
		loadTZ:          loadTimezone,
	}
}

func (h *TelegramSelfServiceHandler) resolveBoundUser(c *gin.Context, telegramID int64) (*models.User, bool) {
	if telegramID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return nil, false
	}
	user, err := h.findUserByTelegramID(telegramID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "未绑定 Ember 账号，请先使用 /bind 绑定"})
			return nil, false
		}
		httpx.InternalError(c, err)
		return nil, false
	}
	return user, true
}

type telegramSubscriptionsRequest struct {
	TelegramID int64 `json:"telegramId" binding:"required"`
	Page       int   `json:"page"`
	PageSize   int   `json:"pageSize"`
}

// GetSubscriptions Internal API: 查询绑定用户的求片订阅列表（分页）。
func (h *TelegramSelfServiceHandler) GetSubscriptions(c *gin.Context) {
	var req telegramSubscriptionsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	user, ok := h.resolveBoundUser(c, req.TelegramID)
	if !ok {
		return
	}

	page := req.Page
	if page < 1 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 5
	}
	if pageSize > 20 {
		pageSize = 20
	}

	resp, err := h.subscription.GetUserSubscriptionsPaginated(user.ID, nil, page, pageSize)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	totalPages := int((resp.Total + int64(pageSize) - 1) / int64(pageSize))
	c.JSON(http.StatusOK, gin.H{
		"data":       resp.Data,
		"total":      resp.Total,
		"page":       page,
		"pageSize":   pageSize,
		"totalPages": totalPages,
	})
}

type telegramIDRequest struct {
	TelegramID int64 `json:"telegramId"`
}

// DeleteSubscription Internal API: 原子取消绑定用户本人的 PENDING 求片订阅。
func (h *TelegramSelfServiceHandler) DeleteSubscription(c *gin.Context) {
	subscriptionID := strings.TrimSpace(c.Param("id"))
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	var telegramID int64
	if raw := strings.TrimSpace(c.Query("telegramId")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
			return
		}
		telegramID = parsed
	} else {
		var req telegramIDRequest
		if err := c.ShouldBindJSON(&req); err != nil || req.TelegramID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
			return
		}
		telegramID = req.TelegramID
	}

	user, ok := h.resolveBoundUser(c, telegramID)
	if !ok {
		return
	}

	if err := h.subscription.DeleteSubscription(c.Request.Context(), subscriptionID, user.ID); err != nil {
		switch {
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound),
			errors.Is(err, subscriptionpkg.ErrSubscriptionForbidden),
			errors.Is(err, subscriptionpkg.ErrSubscriptionDeleteForbidden):
			c.JSON(http.StatusNotFound, gin.H{"error": "订阅不存在"})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionDeleteState),
			errors.Is(err, subscriptionpkg.ErrSubscriptionHandled):
			c.JSON(http.StatusConflict, gin.H{"error": "仅待审核的订阅可取消"})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "订阅已取消"})
}

type telegramResubmitSubscriptionRequest struct {
	TelegramID int64  `json:"telegramId" binding:"required"`
	Note       string `json:"note" binding:"required"`
}

// ResubmitSubscription Internal API: 基于绑定用户本人已拒绝订阅补充备注并重新提交。
func (h *TelegramSelfServiceHandler) ResubmitSubscription(c *gin.Context) {
	subscriptionID := strings.TrimSpace(c.Param("id"))
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	var req telegramResubmitSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	note := strings.TrimSpace(req.Note)
	if note == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "重提备注不能为空"})
		return
	}
	if len([]rune(note)) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "备注过长（最多 500 字）"})
		return
	}

	user, ok := h.resolveBoundUser(c, req.TelegramID)
	if !ok {
		return
	}

	result, err := h.subscription.ResubmitSubscriptionWithResult(c.Request.Context(), user.ID, subscriptionID, subscriptionpkg.ResubmitSubscriptionRequest{
		Note: note,
	})
	if err != nil {
		switch {
		case errors.Is(err, subscriptionpkg.ErrSubscriptionDuplicated):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound),
			errors.Is(err, subscriptionpkg.ErrSubscriptionForbidden),
			errors.Is(err, subscriptionpkg.ErrSubscriptionNotRejected):
			c.JSON(http.StatusNotFound, gin.H{"error": subscriptionpkg.ErrSubscriptionNotFound.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionInvalidSeason),
			errors.Is(err, subscriptionpkg.ErrSubscriptionResubmitNote):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionEmbyUnlinked),
			errors.Is(err, subscriptionpkg.ErrSubscriptionEmbyDisabled):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}
	if result != nil && result.ConfirmationRequired {
		c.JSON(http.StatusConflict, gin.H{
			"error":                "库内已存在相关资源，请在网页端确认后提交",
			"confirmationRequired": true,
		})
		return
	}
	if result == nil {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	c.JSON(http.StatusOK, result)
}

type telegramLatestMediaRequest struct {
	TelegramID int64  `json:"telegramId" binding:"required"`
	Type       string `json:"type"`
	Limit      int    `json:"limit"`
}

// GetLatestMedia Internal API: 查询媒体库最近入库条目（校验用户已绑定）。
func (h *TelegramSelfServiceHandler) GetLatestMedia(c *gin.Context) {
	var req telegramLatestMediaRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	user, ok := h.resolveBoundUser(c, req.TelegramID)
	if !ok {
		return
	}

	if !h.media.IsEmbyConfigured() {
		c.JSON(http.StatusOK, gin.H{
			"success":    true,
			"configured": false,
			"bound":      false,
			"data":       []LatestMediaItem{},
		})
		return
	}
	if user.EmbyID == "" {
		c.JSON(http.StatusOK, gin.H{
			"success":    true,
			"configured": true,
			"bound":      false,
			"data":       []LatestMediaItem{},
		})
		return
	}

	itemType := req.Type
	if itemType != "Movie" && itemType != "Series" {
		itemType = "Movie"
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 20 {
		limit = 20
	}

	items, err := h.media.GetLatestItems(c.Request.Context(), user.EmbyID, itemType, limit)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	res := make([]LatestMediaItem, 0, len(items))
	for _, it := range items {
		res = append(res, LatestMediaItem{
			ID:              it.ID,
			Name:            it.Name,
			Type:            it.Type,
			ProductionYear:  it.ProductionYear,
			DateCreated:     normalizeEmbyTime(it.DateCreated),
			CommunityRating: it.CommunityRating,
			OfficialRating:  it.OfficialRating,
			ChildCount:      it.ChildCount,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"success":    true,
		"configured": true,
		"bound":      true,
		"type":       itemType,
		"data":       res,
	})
}

type telegramProfileAnalyticsRequest struct {
	TelegramID int64  `json:"telegramId" binding:"required"`
	Range      string `json:"range"`
}

// GetProfileAnalytics Internal API: 查询绑定用户近 7 天或 30 天观看画像。
func (h *TelegramSelfServiceHandler) GetProfileAnalytics(c *gin.Context) {
	var req telegramProfileAnalyticsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	user, ok := h.resolveBoundUser(c, req.TelegramID)
	if !ok {
		return
	}

	rangeVal := strings.TrimSpace(req.Range)
	if rangeVal == "" {
		rangeVal = "30d"
	}
	if rangeVal != "7d" && rangeVal != "30d" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "range 参数仅支持 7d 或 30d"})
		return
	}

	resp, err := h.playbackProfile.GetUserProfile(c.Request.Context(), user.ID, playbackpkg.PlaybackProfileQuery{
		Range: rangeVal,
	})
	if err != nil {
		switch {
		case errors.Is(err, playbackpkg.ErrPlaybackHistoryInvalidUserID),
			errors.Is(err, playbackpkg.ErrPlaybackProfileInvalidDate),
			errors.Is(err, playbackpkg.ErrPlaybackProfileInvalidRange),
			errors.Is(err, playbackpkg.ErrPlaybackProfileRangeTooLarge):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, playbackpkg.ErrPlaybackHistoryUserNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, playbackpkg.ErrPlaybackHistoryQueryFailed):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, resp)
}

type telegramLatestRankingRequest struct {
	TelegramID int64  `json:"telegramId" binding:"required"`
	Period     string `json:"period"`
}

// GetLatestRanking Internal API: 读取最新一期日榜或周榜（校验用户已绑定）。
func (h *TelegramSelfServiceHandler) GetLatestRanking(c *gin.Context) {
	var req telegramLatestRankingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if _, ok := h.resolveBoundUser(c, req.TelegramID); !ok {
		return
	}

	period := models.RankingPeriod(strings.TrimSpace(req.Period))
	if period == "" {
		period = models.RankingDaily
	}
	if period != models.RankingDaily && period != models.RankingWeekly {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 period 参数"})
		return
	}

	result, err := h.ranking.GetLatestRanking(c.Request.Context(), period)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	tz := time.UTC
	if h.loadTZ != nil {
		tz = h.loadTZ()
	}
	c.JSON(http.StatusOK, buildRankingResponse(period, result, tz))
}

// GetPaymentPlans Internal API: 读取绑定用户当前可购付费方案列表。
func (h *TelegramSelfServiceHandler) GetPaymentPlans(c *gin.Context) {
	var req telegramIDRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TelegramID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	user, ok := h.resolveBoundUser(c, req.TelegramID)
	if !ok {
		return
	}

	plans, err := h.payment.GetPlansForUser(user.ID)
	if err != nil {
		switch {
		case errors.Is(err, entitlementpkg.ErrInvalidBenefit),
			errors.Is(err, entitlementpkg.ErrAlreadyOwned),
			errors.Is(err, entitlementpkg.ErrGroupsNotReady),
			errors.Is(err, paymentpkg.ErrWatchRetentionInvalid),
			errors.Is(err, paymentpkg.ErrPlanGroupInvalid),
			errors.Is(err, paymentpkg.ErrDefaultPlanGroupNotFound):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": plans})
}

type telegramCreateCheckoutRequest struct {
	TelegramID int64  `json:"telegramId" binding:"required"`
	PlanID     string `json:"planId" binding:"required"`
}

// CreatePaymentCheckout Internal API: 为绑定用户生成指定方案的 Stripe Checkout 支付链接。
func (h *TelegramSelfServiceHandler) CreatePaymentCheckout(c *gin.Context) {
	var req telegramCreateCheckoutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	user, ok := h.resolveBoundUser(c, req.TelegramID)
	if !ok {
		return
	}

	resp, err := h.payment.CreateCheckoutSession(c.Request.Context(), user.ID, &paymentpkg.CreateCheckoutRequest{
		PlanID: req.PlanID,
	})
	if err != nil {
		switch {
		case errors.Is(err, entitlementpkg.ErrInvalidBenefit),
			errors.Is(err, entitlementpkg.ErrAlreadyOwned),
			errors.Is(err, entitlementpkg.ErrGroupsNotReady),
			errors.Is(err, paymentpkg.ErrWatchRetentionInvalid),
			errors.Is(err, paymentpkg.ErrPlanGroupInvalid),
			errors.Is(err, paymentpkg.ErrPlanGroupNotFound),
			errors.Is(err, paymentpkg.ErrDefaultPlanGroupNotFound):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, paymentpkg.ErrPlanNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, paymentpkg.ErrStripeNotConfigured):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, resp)
}

type telegramP115Summary struct {
	Configured           bool   `json:"configured"`
	Status               string `json:"status,omitempty"`
	Enabled              bool   `json:"enabled"`
	MaxConcurrentStreams *int   `json:"maxConcurrentStreams,omitempty"`
	UsageAvailable       bool   `json:"usageAvailable"`
	HourlyUsed           *int   `json:"hourlyUsed"`
	HourlyLimit          int    `json:"hourlyLimit"`
	DailyUsed            *int   `json:"dailyUsed"`
	DailyLimit           int    `json:"dailyLimit"`
}

// GetServerInfo Internal API: 返回绑定用户的 Emby 入口地址、用户名与个人 115 只读脱敏摘要。
func (h *TelegramSelfServiceHandler) GetServerInfo(c *gin.Context) {
	var req telegramIDRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TelegramID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	user, ok := h.resolveBoundUser(c, req.TelegramID)
	if !ok {
		return
	}

	embyConfigured := h.media.IsEmbyConfigured()
	var embyURL, gatewayURL string
	if embyConfigured {
		cfg, err := h.media.GetEmbyConfig()
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		embyURL = cfg.URL
		gatewayURL = cfg.GatewayURL
		if embyURL == "" && gatewayURL == "" {
			embyConfigured = false
		}
	}

	resp := gin.H{
		"embyConfigured": embyConfigured,
		"embyUrl":        embyURL,
		"gatewayUrl":     gatewayURL,
		"username":       user.Username,
		"embyDisabled":   user.EmbyDisabled,
	}

	if h.p115 != nil {
		summary := &telegramP115Summary{}
		account, accErr := h.p115.GetPersonalAccount(c.Request.Context(), user.ID)
		if accErr != nil {
			logging.InfoCtx(c.Request.Context(), "[TelegramSelfService] 读取用户 115 账号摘要失败 userId=%s err=%v", user.ID, accErr)
		} else if account != nil {
			summary.Configured = true
			summary.Status = string(account.Status)
			summary.Enabled = account.Enabled
			summary.MaxConcurrentStreams = account.MaxConcurrentStreams
		}

		usage, usageErr := h.p115.GetPersonalUsage(c.Request.Context(), user.ID)
		if usageErr != nil {
			logging.InfoCtx(c.Request.Context(), "[TelegramSelfService] 读取用户 115 用量失败 userId=%s err=%v", user.ID, usageErr)
		} else if usage != nil {
			summary.UsageAvailable = usage.UsageAvailable
			summary.HourlyUsed = usage.TransferHourlyUsed
			summary.HourlyLimit = usage.TransferHourlyLimit
			summary.DailyUsed = usage.TransferDailyUsed
			summary.DailyLimit = usage.TransferDailyLimit
		}

		if summary.Configured || summary.HourlyLimit > 0 || summary.DailyLimit > 0 {
			resp["p115Summary"] = summary
		}
	}

	c.JSON(http.StatusOK, resp)
}
