package handlers

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/services/permission"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
	userpkg "github.com/konghang/ember/backend/internal/services/user"
	"gorm.io/gorm"
)

type updatePlanGroupLibrariesRequest struct {
	LibraryIDs           []string `json:"libraryIds"`
	ApplyToExistingUsers *bool    `json:"applyToExistingUsers,omitempty"`
}

type updateUserLibrariesRequest struct {
	EnabledLibraryIDs   []string `json:"enabledLibraryIds"`
	AvailableLibraryIDs []string `json:"availableLibraryIds"`
}

type updateUserViewOrderRequest struct {
	LibraryIDs []string `json:"libraryIds"`
}

type telegramMediaLibrariesRequest struct {
	TelegramID int64 `json:"telegramId" binding:"required"`
}

type updateUserEmbyAccessRequest struct {
	Disabled bool   `json:"disabled"`
	Reason   string `json:"reason"`
}

func newPolicyService() *policypkg.Service {
	return policypkg.NewService(embyint.GetSharedService())
}

func currentUserIDPtr(c *gin.Context) *string {
	if value, ok := c.Get("userID"); ok {
		if userID, ok := value.(string); ok && userID != "" {
			return &userID
		}
	}
	return nil
}

func handlePolicyError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, permission.ErrProtectedTarget):
		protectedTarget(c)
	case errors.Is(err, permission.ErrReasonRequired), errors.Is(err, policypkg.ErrNoFailedPolicyTask), errors.Is(err, policypkg.ErrPlanGroupInvalid),
		errors.Is(err, policypkg.ErrLibraryIDInvalid),
		errors.Is(err, policypkg.ErrLibraryOutsideTemplate),
		errors.Is(err, policypkg.ErrPolicyTemplateInvalid),
		errors.Is(err, policypkg.ErrUserEmbyNotBound),
		errors.Is(err, policypkg.ErrDefaultViewOrderNotConfigured),
		errors.Is(err, policypkg.ErrDefaultViewOrderNoFailures):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, policypkg.ErrViewOrderMismatch):
		c.JSON(http.StatusBadRequest, gin.H{"error": policypkg.ErrViewOrderMismatch.Error()})
	case errors.Is(err, policypkg.ErrViewOrderUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": policypkg.ErrViewOrderUnavailable.Error()})
	case errors.Is(err, policypkg.ErrLibraryScopeChanged):
		c.JSON(http.StatusConflict, gin.H{"code": "library_scope_changed", "error": err.Error()})
	case errors.Is(err, policypkg.ErrActivePolicySyncTask),
		errors.Is(err, policypkg.ErrDefaultViewOrderBatchRunning):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, policypkg.ErrPlanGroupNotFound),
		errors.Is(err, policypkg.ErrDefaultPlanGroupNotFound),
		errors.Is(err, userpkg.ErrUserNotFound),
		errors.Is(err, gorm.ErrRecordNotFound),
		errors.Is(err, policypkg.ErrBatchNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, policypkg.ErrTelegramNotBound):
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
	default:
		httpx.InternalError(c, err)
	}
}

// GetAdminMediaLibraries 返回当前 Emby 媒体库列表，供分组模板配置使用。
func (h *PaymentHandler) GetAdminMediaLibraries(c *gin.Context) {
	libraries, err := newPolicyService().GetAdminMediaLibraries()
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": libraries})
}

// GetPlanGroupMediaLibraries 返回某个分组已保存的媒体库模板。
func (h *PaymentHandler) GetPlanGroupMediaLibraries(c *gin.Context) {
	resp, err := newPolicyService().GetPlanGroupMediaLibraries(c.Param("key"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// UpdatePlanGroupMediaLibraries 保存分组媒体库模板，并按请求决定是否立刻同步现有用户。
func (h *PaymentHandler) UpdatePlanGroupMediaLibraries(c *gin.Context) {
	var req updatePlanGroupLibrariesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	applyToExistingUsers := true
	if req.ApplyToExistingUsers != nil {
		applyToExistingUsers = *req.ApplyToExistingUsers
	}
	resp, err := newPolicyService().UpdatePlanGroupMediaLibraries(c.Request.Context(), c.Param("key"), req.LibraryIDs, applyToExistingUsers, currentUserIDPtr(c))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *PaymentHandler) GetPlanGroupEmbyPolicyTemplate(c *gin.Context) {
	resp, err := newPolicyService().GetPlanGroupEmbyPolicyTemplate(c.Param("key"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *PaymentHandler) UpdatePlanGroupEmbyPolicyTemplate(c *gin.Context) {
	var req policypkg.PlanGroupEmbyPolicyTemplateUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := newPolicyService().UpdatePlanGroupEmbyPolicyTemplate(c.Request.Context(), c.Param("key"), req, currentUserIDPtr(c))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *PaymentHandler) GetEmbyPolicySyncBatch(c *gin.Context) {
	resp, err := newPolicyService().GetEmbyPolicySyncBatch(c.Param("id"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *PaymentHandler) RetryFailedEmbyPolicySyncBatch(c *gin.Context) {
	resp, err := newPolicyService().RetryFailedEmbyPolicySyncBatch(c.Request.Context(), c.Param("id"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *PaymentHandler) PreviewPlanGroupMediaLibrarySync(c *gin.Context) {
	resp, err := newPolicyService().BuildPlanGroupMediaLibrarySyncPreview(c.Param("key"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *PaymentHandler) ApplyPlanGroupMediaLibrarySync(c *gin.Context) {
	var req policypkg.MediaLibrarySyncApplyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := newPolicyService().ApplyPlanGroupMediaLibrarySync(c.Request.Context(), c.Param("key"), req, currentUserIDPtr(c))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *UserHandler) GetUserMediaLibraries(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	resp, err := newPolicyService().GetUserMediaLibrarySettings(userID.(string))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *UserHandler) UpdateUserMediaLibraries(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	var req updateUserLibrariesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := newPolicyService().SaveUserMediaLibraryPreferences(c.Request.Context(), userID.(string), req.EnabledLibraryIDs, req.AvailableLibraryIDs)
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// GetUserMediaLibraryOrder 返回当前用户首页媒体库顺序，以 Emby 实时返回为准。
// GET /api/v1/user/media-libraries/order
func (h *UserHandler) GetUserMediaLibraryOrder(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	resp, err := policypkg.NewViewOrderService(embyint.GetSharedService()).GetUserViewOrder(c.Request.Context(), userID.(string))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// UpdateUserMediaLibraryOrder 保存当前用户首页媒体库顺序到 Emby。
// PUT /api/v1/user/media-libraries/order
func (h *UserHandler) UpdateUserMediaLibraryOrder(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	var req updateUserViewOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := policypkg.NewViewOrderService(embyint.GetSharedService()).SaveUserViewOrder(c.Request.Context(), userID.(string), req.LibraryIDs)
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *UserHandler) ResetUserMediaLibraryPreferences(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	resp, err := newPolicyService().ResetUserMediaLibraryPreferences(c.Request.Context(), userID.(string))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// ApplyCurrentUserMediaLibraryPolicy 立即把当前登录用户的有效媒体库设置同步到 Emby。
func (h *UserHandler) ApplyCurrentUserMediaLibraryPolicy(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	resp, err := newPolicyService().ApplyUserCurrentPolicy(c.Request.Context(), userID.(string), "user_media_library_apply_current")
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *UserHandler) ClearAdminUserMediaLibraryPreferences(c *gin.Context) {
	resp, err := newPolicyService().ResetUserMediaLibraryPreferences(c.Request.Context(), c.Param("id"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *UserHandler) SyncAdminUserMediaLibraryPreferences(c *gin.Context) {
	resp, err := newPolicyService().SyncUserMediaLibraryPreferencesFromEmby(c.Request.Context(), c.Param("id"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

// ApplyAdminUserCurrentPolicy 立即把目标用户当前有效的媒体库设置同步到 Emby。
func (h *UserHandler) ApplyAdminUserCurrentPolicy(c *gin.Context) {
	if _, err := newPolicyService().ApplyUserCurrentPolicy(c.Request.Context(), c.Param("id"), "admin_user_policy_apply_current"); err != nil {
		handlePolicyError(c, err)
		return
	}
	user, err := h.userService.GetUserByID(c.Param("id"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": user})
}

// RetryAdminUserPolicySync 由管理员手动重试单个用户当前有效 Emby Policy 同步。
func (h *UserHandler) RetryAdminUserPolicySync(c *gin.Context) {
	if err := newPolicyService().RetryUserPolicySyncFailure(managementContext(c, ""), c.Param("id")); err != nil {
		handlePolicyError(c, err)
		return
	}
	user, err := h.userService.GetUserByID(c.Param("id"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": managedUser(c, user)})
}

func (h *UserHandler) UpdateAdminUserEmbyAccess(c *gin.Context) {
	var req updateUserEmbyAccessRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	operatorID := ""
	if current := currentUserIDPtr(c); current != nil {
		operatorID = *current
	}
	if err := newPolicyService().UpdateUserEmbyAccessWithContext(managementContext(c, req.Reason), c.Param("id"), req.Disabled, operatorID); err != nil {
		handlePolicyError(c, err)
		return
	}
	user, err := h.userService.GetUserByID(c.Param("id"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": managedUser(c, user)})
}

func (h *TelegramHandler) GetMediaLibraries(c *gin.Context) {
	var req telegramMediaLibrariesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := newPolicyService().GetTelegramMediaLibrarySettings(req.TelegramID)
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *TelegramHandler) ToggleMediaLibrary(c *gin.Context) {
	var req telegramMediaLibrariesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := newPolicyService().ToggleTelegramMediaLibrary(c.Request.Context(), req.TelegramID, c.Param("libraryId"))
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *TelegramHandler) ResetMediaLibraryPreferences(c *gin.Context) {
	var req telegramMediaLibrariesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	resp, err := newPolicyService().ResetTelegramMediaLibraryPreferences(c.Request.Context(), req.TelegramID)
	if err != nil {
		handlePolicyError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}
