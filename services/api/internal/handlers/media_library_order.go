package handlers

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
)

// DefaultViewOrderManager 是默认媒体库顺序与批量应用的服务边界。
type DefaultViewOrderManager interface {
	GetDefaultViewOrder() (*policypkg.DefaultViewOrder, error)
	SaveDefaultViewOrder(ctx context.Context, libraryIDs []string, updatedByUserID string) (*policypkg.DefaultViewOrder, error)
	PreviewApply() (*policypkg.DefaultViewOrderApplyPreview, error)
	StartApply(ctx context.Context) (*policypkg.DefaultViewOrderApplyStatus, error)
	ApplyStatus() *policypkg.DefaultViewOrderApplyStatus
	RetryFailed(ctx context.Context) (*policypkg.DefaultViewOrderApplyStatus, error)
}

// TelegramViewOrderService 是 Bot 按 telegramId 读写媒体库顺序的服务边界。
type TelegramViewOrderService interface {
	GetTelegramUserViewOrder(ctx context.Context, telegramID int64) (*policypkg.UserViewOrder, error)
	SaveTelegramUserViewOrder(ctx context.Context, telegramID int64, libraryIDs []string) (*policypkg.UserViewOrder, error)
}

type updateDefaultViewOrderRequest struct {
	LibraryIDs []string `json:"libraryIds"`
}

type updateTelegramViewOrderRequest struct {
	TelegramID int64    `json:"telegramId" binding:"required"`
	LibraryIDs []string `json:"libraryIds"`
}

// MediaLibraryOrderHandler 处理管理端默认媒体库顺序与 Bot 用户媒体库顺序接口。
type MediaLibraryOrderHandler struct {
	defaultOrder     DefaultViewOrderManager
	newTelegramOrder func() TelegramViewOrderService
}

// NewMediaLibraryOrderHandler 使用进程内共享的默认顺序服务创建 handler，保证批量状态跨请求共享。
func NewMediaLibraryOrderHandler(defaultOrder DefaultViewOrderManager) *MediaLibraryOrderHandler {
	return &MediaLibraryOrderHandler{
		defaultOrder: defaultOrder,
		newTelegramOrder: func() TelegramViewOrderService {
			return policypkg.NewViewOrderService(embyint.GetSharedService())
		},
	}
}

// NewMediaLibraryOrderHandlerWithDeps 以可替换的服务创建 handler，供路由与接口测试注入 fake。
func NewMediaLibraryOrderHandlerWithDeps(defaultOrder DefaultViewOrderManager, telegramOrder TelegramViewOrderService) *MediaLibraryOrderHandler {
	return &MediaLibraryOrderHandler{
		defaultOrder:     defaultOrder,
		newTelegramOrder: func() TelegramViewOrderService { return telegramOrder },
	}
}

// GetDefaultOrder 返回全部媒体库及默认顺序。
// GET /api/v1/admin/media-libraries/default-order
func (h *MediaLibraryOrderHandler) GetDefaultOrder(c *gin.Context) {
	resp, err := h.defaultOrder.GetDefaultViewOrder()
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// UpdateDefaultOrder 保存默认顺序，提交必须是当前全部媒体库的完整排列。
// PUT /api/v1/admin/media-libraries/default-order
func (h *MediaLibraryOrderHandler) UpdateDefaultOrder(c *gin.Context) {
	var req updateDefaultViewOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	operatorID := ""
	if current := currentUserIDPtr(c); current != nil {
		operatorID = *current
	}
	resp, err := h.defaultOrder.SaveDefaultViewOrder(c.Request.Context(), req.LibraryIDs, operatorID)
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// PreviewApplyDefaultOrder 返回批量应用的影响人数。
// GET /api/v1/admin/media-libraries/default-order/apply-preview
func (h *MediaLibraryOrderHandler) PreviewApplyDefaultOrder(c *gin.Context) {
	resp, err := h.defaultOrder.PreviewApply()
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// ApplyDefaultOrder 启动默认顺序批量应用。
// POST /api/v1/admin/media-libraries/default-order/apply
func (h *MediaLibraryOrderHandler) ApplyDefaultOrder(c *gin.Context) {
	resp, err := h.defaultOrder.StartApply(c.Request.Context())
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// GetApplyDefaultOrderStatus 返回最近一次批量应用状态。
// GET /api/v1/admin/media-libraries/default-order/apply-status
func (h *MediaLibraryOrderHandler) GetApplyDefaultOrderStatus(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"data": h.defaultOrder.ApplyStatus()})
}

// RetryFailedDefaultOrder 仅对最近一次批量的失败用户重新应用。
// POST /api/v1/admin/media-libraries/default-order/apply-retry-failed
func (h *MediaLibraryOrderHandler) RetryFailedDefaultOrder(c *gin.Context) {
	resp, err := h.defaultOrder.RetryFailed(c.Request.Context())
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// GetTelegramOrder 按 telegramId 返回绑定用户的首页媒体库顺序。
// POST /api/v1/internal/telegram/media-libraries/order
func (h *MediaLibraryOrderHandler) GetTelegramOrder(c *gin.Context) {
	var req telegramMediaLibrariesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := h.newTelegramOrder().GetTelegramUserViewOrder(c.Request.Context(), req.TelegramID)
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// UpdateTelegramOrder 按 telegramId 保存绑定用户的首页媒体库顺序。
// PUT /api/v1/internal/telegram/media-libraries/order
func (h *MediaLibraryOrderHandler) UpdateTelegramOrder(c *gin.Context) {
	var req updateTelegramViewOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := h.newTelegramOrder().SaveTelegramUserViewOrder(c.Request.Context(), req.TelegramID, req.LibraryIDs)
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}
