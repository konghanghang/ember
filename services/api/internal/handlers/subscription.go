package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	moviepilotint "github.com/konghang/ember/backend/internal/integrations/moviepilot"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/permission"
	subscriptionpkg "github.com/konghang/ember/backend/internal/services/subscription"
)

type subscriptionHandlerService interface {
	CreateSubscriptionWithResult(ctx context.Context, userID string, req subscriptionpkg.CreateSubscriptionRequest) (*subscriptionpkg.CreateSubscriptionResult, error)
	ResubmitSubscriptionWithResult(ctx context.Context, userID, subscriptionID string, req subscriptionpkg.ResubmitSubscriptionRequest) (*subscriptionpkg.CreateSubscriptionResult, error)
	CheckExisting(ctx context.Context, req subscriptionpkg.CheckExistingRequest) (*subscriptionpkg.CheckExistingResponse, error)
	GetUserSubscriptions(userID string) ([]models.Subscription, error)
	GetUserSubscriptionsPaginated(userID string, status *models.SubscriptionStatus, page, pageSize int) (*subscriptionpkg.GetAllSubscriptionsResponse, error)
	DeleteSubscription(ctx context.Context, subscriptionID, userID string) error
	GetAllSubscriptions(status *models.SubscriptionStatus, page, pageSize int) (*subscriptionpkg.GetAllSubscriptionsResponse, error)
	ApproveSubscription(ctx context.Context, subscriptionID string) error
	RejectSubscription(ctx context.Context, subscriptionID, reason string) error
	CompletePendingReject(ctx context.Context, pendingRequestID string, chatID int64, adminUserID, reason string) (*subscriptionpkg.PendingRejectCompleteResult, error)
	MarkSubscriptionIngestedAsAdmin(ctx context.Context, subscriptionID string) error
	RedispatchSubscription(ctx context.Context, subscriptionID string) error
	ManualSearchSubscription(ctx context.Context, subscriptionID string, req subscriptionpkg.ManualSearchRequest) (*subscriptionpkg.ManualSearchResult, error)
	ManualDispatchSubscription(ctx context.Context, subscriptionID string, req subscriptionpkg.ManualDispatchRequest) (*subscriptionpkg.ManualDispatchResult, error)
	DeleteSubscriptionAsAdmin(subscriptionID string) error
}

type pendingRejectCompleteRequest struct {
	PendingRequestID string `json:"pendingRequestId" binding:"required"`
	ChatID           int64  `json:"chatId" binding:"required"`
	AdminUserID      string `json:"adminUserId" binding:"required"`
	Reason           string `json:"reason" binding:"required"`
}

// SubscriptionHandler 订阅处理器
type SubscriptionHandler struct {
	service subscriptionHandlerService
}

// NewSubscriptionHandler 创建订阅处理器
func NewSubscriptionHandler() *SubscriptionHandler {
	return &SubscriptionHandler{
		service: subscriptionpkg.NewSubscriptionService(),
	}
}

func parseSubscriptionStatus(statusStr string) *models.SubscriptionStatus {
	if statusStr == "" {
		return nil
	}
	s := models.SubscriptionStatus(statusStr)
	if s == models.SubscriptionPending || s == models.SubscriptionApproved || s == models.SubscriptionRejected || s == models.SubscriptionIngested {
		return &s
	}
	return nil
}

// CreateSubscription 用户创建订阅
// POST /api/v1/user/subscriptions
func (h *SubscriptionHandler) CreateSubscription(c *gin.Context) {
	// 获取当前用户 ID
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}

	// 解析请求
	var req subscriptionpkg.CreateSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	// 创建订阅
	result, err := h.service.CreateSubscriptionWithResult(c.Request.Context(), userID.(string), req)
	if err != nil {
		if errors.Is(err, subscriptionpkg.ErrSubscriptionDuplicated) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionInvalidSeason) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionEmbyUnlinked) ||
			errors.Is(err, subscriptionpkg.ErrSubscriptionEmbyDisabled) {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}
	if result != nil && result.ConfirmationRequired {
		c.JSON(http.StatusConflict, gin.H{
			"error":                "库内已存在相关资源，请确认后继续提交",
			"confirmationRequired": true,
			"detectionFailed":      result.DetectionFailed,
			"existingSummary":      result.ExistingSummary,
		})
		return
	}

	if result == nil {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	c.JSON(http.StatusOK, result)
}

// ResubmitSubscription 用户从已拒绝订阅重新提交
// POST /api/v1/subscriptions/:id/resubmit
func (h *SubscriptionHandler) ResubmitSubscription(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}

	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	var req subscriptionpkg.ResubmitSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	result, err := h.service.ResubmitSubscriptionWithResult(c.Request.Context(), userID.(string), subscriptionID, req)
	if err != nil {
		if errors.Is(err, subscriptionpkg.ErrSubscriptionDuplicated) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionForbidden) ||
			errors.Is(err, subscriptionpkg.ErrSubscriptionNotRejected) {
			c.JSON(http.StatusNotFound, gin.H{"error": subscriptionpkg.ErrSubscriptionNotFound.Error()})
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionInvalidSeason) ||
			errors.Is(err, subscriptionpkg.ErrSubscriptionResubmitNote) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionEmbyUnlinked) ||
			errors.Is(err, subscriptionpkg.ErrSubscriptionEmbyDisabled) {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}
	if result != nil && result.ConfirmationRequired {
		c.JSON(http.StatusConflict, gin.H{
			"error":                "库内已存在相关资源，请确认后继续提交",
			"confirmationRequired": true,
			"detectionFailed":      result.DetectionFailed,
			"existingSummary":      result.ExistingSummary,
		})
		return
	}

	if result == nil {
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	}
	c.JSON(http.StatusOK, result)
}

// CheckExisting 提交前库内检测
// POST /api/v1/subscriptions/check-existing
func (h *SubscriptionHandler) CheckExisting(c *gin.Context) {
	var req subscriptionpkg.CheckExistingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	result, err := h.service.CheckExisting(c.Request.Context(), req)
	if err != nil {
		if errors.Is(err, subscriptionpkg.ErrSubscriptionInvalidSeason) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, result)
}

// GetMySubscriptions 获取我的订阅列表
// GET /api/v1/user/subscriptions
func (h *SubscriptionHandler) GetMySubscriptions(c *gin.Context) {
	// 获取当前用户 ID
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}

	// 查询订阅列表
	subscriptions, err := h.service.GetUserSubscriptions(userID.(string))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, subscriptions)
}

// GetSubscriptions 统一订阅列表（角色感知）
// GET /api/v1/subscriptions
func (h *SubscriptionHandler) GetSubscriptions(c *gin.Context) {
	principal, hasPrincipal := middleware.GetValidatedPrincipal(c)
	if !hasPrincipal {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}

	statusStr := c.Query("status")
	pageStr := c.DefaultQuery("page", "1")
	pageSizeStr := c.DefaultQuery("pageSize", "12")

	page, err := strconv.Atoi(pageStr)
	if err != nil || page < 1 {
		page = 1
	}
	pageSize, err := strconv.Atoi(pageSizeStr)
	if err != nil || pageSize < 1 || pageSize > 100 {
		pageSize = 12
	}

	status := parseSubscriptionStatus(statusStr)
	result, err := h.getSubscriptionsForPrincipal(principal, status, page, pageSize)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, result)
}

func (h *SubscriptionHandler) getSubscriptionsForPrincipal(
	principal middleware.AuthPrincipal,
	status *models.SubscriptionStatus,
	page int,
	pageSize int,
) (*subscriptionpkg.GetAllSubscriptionsResponse, error) {
	if principal.IsAdmin() {
		return h.service.GetAllSubscriptions(status, page, pageSize)
	}
	return h.service.GetUserSubscriptionsPaginated(principal.UserID, status, page, pageSize)
}

// DeleteSubscription 删除订阅（仅 PENDING 状态）
// DELETE /api/v1/user/subscriptions/:id
func (h *SubscriptionHandler) DeleteSubscription(c *gin.Context) {
	// 获取当前用户 ID
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}

	// 获取订阅 ID
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	// 删除订阅
	if err := h.service.DeleteSubscription(c.Request.Context(), subscriptionID, userID.(string)); err != nil {
		switch {
		case errors.Is(err, subscriptionpkg.ErrSubscriptionStateConflict):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionDeleteForbidden),
			errors.Is(err, subscriptionpkg.ErrSubscriptionDeleteState):
			c.JSON(http.StatusNotFound, gin.H{"error": subscriptionpkg.ErrSubscriptionNotFound.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// GetAllSubscriptions 管理员查看所有订阅（分页）
// GET /api/v1/admin/subscriptions
// Query: status, page, pageSize
func (h *SubscriptionHandler) GetAllSubscriptions(c *gin.Context) {
	// 解析查询参数
	statusStr := c.Query("status")
	pageStr := c.DefaultQuery("page", "1")
	pageSizeStr := c.DefaultQuery("pageSize", "10")

	page, err := strconv.Atoi(pageStr)
	if err != nil || page < 1 {
		page = 1
	}

	pageSize, err := strconv.Atoi(pageSizeStr)
	if err != nil || pageSize < 1 || pageSize > 100 {
		pageSize = 10
	}

	status := parseSubscriptionStatus(statusStr)

	// 查询订阅列表
	result, err := h.service.GetAllSubscriptions(status, page, pageSize)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	if middleware.IsOperator(c) {
		for i := range result.Data {
			item := &result.Data[i]
			item.User.Email = permission.MaskEmail(item.User.Email)
			if item.MpError != nil && *item.MpError != "" {
				msg := "下发失败"
				item.MpError = &msg
			}
		}
	}
	c.JSON(http.StatusOK, result)
}

// ApproveSubscription 批准订阅
// PUT /api/v1/admin/subscriptions/:id/approve
func (h *SubscriptionHandler) ApproveSubscription(c *gin.Context) {
	// 获取订阅 ID
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	// 批准订阅
	if err := h.service.ApproveSubscription(c.Request.Context(), subscriptionID); err != nil {
		switch {
		case errors.Is(err, permission.ErrProtectedTarget):
			protectedTarget(c)
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionStateConflict):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionHandled):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// RejectSubscription 拒绝订阅
// PUT /api/v1/admin/subscriptions/:id/reject
func (h *SubscriptionHandler) RejectSubscription(c *gin.Context) {
	// 获取订阅 ID
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	var req subscriptionpkg.RejectSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	// 拒绝订阅
	audit.Reason(c.Request.Context(), req.Reason)
	if err := h.service.RejectSubscription(c.Request.Context(), subscriptionID, req.Reason); err != nil {
		switch {
		case errors.Is(err, permission.ErrProtectedTarget):
			protectedTarget(c)
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionStateConflict):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionHandled),
			errors.Is(err, subscriptionpkg.ErrSubscriptionRejectReason):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// CompletePendingReject 完成 Bot 拒绝原因提交，按 pending request 固定记录重试。
func (h *SubscriptionHandler) CompletePendingReject(c *gin.Context) {
	var req pendingRejectCompleteRequest
	if err := c.ShouldBindBodyWithJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	audit.Reason(c.Request.Context(), req.Reason)
	result, err := h.service.CompletePendingReject(c.Request.Context(), req.PendingRequestID, req.ChatID, req.AdminUserID, req.Reason)
	if err != nil {
		switch {
		case errors.Is(err, permission.ErrProtectedTarget):
			protectedTarget(c)
		case errors.Is(err, subscriptionpkg.ErrPendingRejectNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionRejectReason):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionStateConflict):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionHandled):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, result)
}

// MarkSubscriptionIngested 校验库内存在后标记订阅已入库
// PUT /api/v1/admin/subscriptions/:id/ingest
func (h *SubscriptionHandler) MarkSubscriptionIngested(c *gin.Context) {
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	if err := h.service.MarkSubscriptionIngestedAsAdmin(c.Request.Context(), subscriptionID); err != nil {
		if errors.Is(err, permission.ErrProtectedTarget) {
			protectedTarget(c)
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionNotApproved) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, subscriptionpkg.ErrSubscriptionNotInLibrary) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// RedispatchSubscription 管理员重试 MoviePilot 调用
// PUT /api/v1/admin/subscriptions/:id/redispatch
func (h *SubscriptionHandler) RedispatchSubscription(c *gin.Context) {
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	if err := h.service.RedispatchSubscription(c.Request.Context(), subscriptionID); err != nil {
		switch {
		case errors.Is(err, permission.ErrProtectedTarget):
			protectedTarget(c)
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionRedispatchSafe):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// ManualSearchSubscription 管理员按 TMDB 精确搜索手动补偿候选
// POST /api/v1/admin/subscriptions/:id/manual-search
func (h *SubscriptionHandler) ManualSearchSubscription(c *gin.Context) {
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	var req subscriptionpkg.ManualSearchRequest
	if c.Request.Body != nil && c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
			return
		}
	}

	result, err := h.service.ManualSearchSubscription(c.Request.Context(), subscriptionID, req)
	if err != nil {
		switch {
		case errors.Is(err, permission.ErrProtectedTarget):
			protectedTarget(c)
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotApproved):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionManualSeason),
			errors.Is(err, subscriptionpkg.ErrSubscriptionInvalidTMDBID):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": result})
}

// ManualDispatchSubscription 管理员下发手动选定的 MoviePilot 候选资源
// POST /api/v1/admin/subscriptions/:id/manual-dispatch
func (h *SubscriptionHandler) ManualDispatchSubscription(c *gin.Context) {
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	var req subscriptionpkg.ManualDispatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	result, err := h.service.ManualDispatchSubscription(c.Request.Context(), subscriptionID, req)
	if err != nil {
		switch {
		case errors.Is(err, permission.ErrProtectedTarget):
			protectedTarget(c)
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionNotApproved):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, subscriptionpkg.ErrSubscriptionManualCandidate),
			errors.Is(err, subscriptionpkg.ErrSubscriptionManualSeason),
			errors.Is(err, subscriptionpkg.ErrSubscriptionInvalidTMDBID):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, moviepilotint.ErrMoviePilotBusinessRejected):
			// MoviePilot 业务拒绝（重复添加 / 种子无效等）属于状态冲突：上游服务正常，
			// 仅业务规则不满足。映射为 409 Conflict，而非 500 基础设施故障，
			// 让管理员能看到上游给出的业务原因。
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": result})
}

// AdminDeleteSubscription 管理员删除订阅
// DELETE /api/v1/admin/subscriptions/:id
func (h *SubscriptionHandler) AdminDeleteSubscription(c *gin.Context) {
	subscriptionID := c.Param("id")
	if subscriptionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "订阅 ID 不能为空"})
		return
	}

	if err := h.service.DeleteSubscriptionAsAdmin(subscriptionID); err != nil {
		if errors.Is(err, subscriptionpkg.ErrSubscriptionNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}
