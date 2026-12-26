package handlers

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	p115accountpkg "github.com/konghang/ember/backend/internal/services/p115account"
)

type p115AccountService interface {
	List(context.Context) ([]p115accountpkg.AccountSummary, error)
	Get(context.Context, string) (*p115accountpkg.AccountSummary, error)
	BindManualAdmin(context.Context, string, p115accountpkg.CreateAccountInput, p115accountpkg.ManualProof) (*p115accountpkg.AccountSummary, error)
	Validate(context.Context, string) (*p115accountpkg.ValidationResult, error)
	SetEnabled(context.Context, string, bool) (*p115accountpkg.AccountSummary, error)
	UpdateSourceLocation(context.Context, string, p115accountpkg.SourceLocationInput) (*p115accountpkg.AccountSummary, error)
	UpdatePlaybackConfig(context.Context, string, p115accountpkg.PlaybackConfigInput) (*p115accountpkg.AccountSummary, error)
	SetCleanupCapacity(context.Context, string, *int) (*p115accountpkg.AccountSummary, error)
}

// P115AccountHandler exposes JWT-admin-only account management without returning credentials.
type P115AccountHandler struct {
	service p115AccountService
}

type createP115AccountRequest struct {
	Role           models.P115AccountRole `json:"role"`
	Alias          string                 `json:"alias"`
	Cookie         string                 `json:"cookie"`
	AppType        string                 `json:"appType"`
	UserAgent      string                 `json:"userAgent"`
	EmbyPathPrefix string                 `json:"embyPathPrefix"`
	SourceRootID   string                 `json:"sourceRootId"`
	TargetParentID string                 `json:"targetParentId"`
}

type updateP115SourceLocationRequest struct {
	*p115accountpkg.DirectoryRevision
	EmbyPathPrefix string `json:"embyPathPrefix"`
	SourceRootID   string `json:"sourceRootId"`
}

type updateP115PlaybackConfigRequest struct {
	*p115accountpkg.DirectoryRevision
	TargetParentPath     *string `json:"targetParentPath"`
	MaxConcurrentStreams *int    `json:"maxConcurrentStreams"`
}

type replaceP115CookieRequest struct {
	Confirmation string `json:"confirmation"`
	Cookie       string `json:"cookie"`
	AppType      string `json:"appType"`
}

type setP115AccountEnabledRequest struct {
	Enabled *bool `json:"enabled" binding:"required"`
}

// NewP115AccountHandler builds the administrator account handler.
func NewP115AccountHandler(service *p115accountpkg.Service) *P115AccountHandler {
	return &P115AccountHandler{service: service}
}

// List returns all safe 115 account summaries.
func (h *P115AccountHandler) List(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	items, err := h.service.List(c.Request.Context())
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

// Get returns one safe 115 account summary.
func (h *P115AccountHandler) Get(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	account, err := h.service.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, account)
}

// Create 在写入系统账号前验证候选凭证。
func (h *P115AccountHandler) Create(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	var req createP115AccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	account, err := h.service.BindManualAdmin(c.Request.Context(), "", p115accountpkg.CreateAccountInput{
		Role:           req.Role,
		Alias:          req.Alias,
		Cookie:         req.Cookie,
		AppType:        req.AppType,
		UserAgent:      req.UserAgent,
		EmbyPathPrefix: req.EmbyPathPrefix,
		SourceRootID:   req.SourceRootID,
		TargetParentID: req.TargetParentID,
	}, manualProof(c, ""))
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	audit.Target(c.Request.Context(), "p115-accounts", account.ID, "")
	c.JSON(http.StatusCreated, account)
}

// UpdateSourceLocation changes the source account's Emby prefix and 115 root.
func (h *P115AccountHandler) UpdateSourceLocation(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	var req updateP115SourceLocationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	account, err := h.service.UpdateSourceLocation(c.Request.Context(), c.Param("id"), p115accountpkg.SourceLocationInput{
		DirectoryRevision: req.DirectoryRevision,
		EmbyPathPrefix:    req.EmbyPathPrefix,
		SourceRootID:      req.SourceRootID,
	})
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, account)
}

// UpdatePlaybackConfig atomically updates a validated administrator playback account.
func (h *P115AccountHandler) UpdatePlaybackConfig(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	var req updateP115PlaybackConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TargetParentPath == nil || req.MaxConcurrentStreams == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	account, err := h.service.UpdatePlaybackConfig(c.Request.Context(), c.Param("id"), p115accountpkg.PlaybackConfigInput{
		DirectoryRevision:    req.DirectoryRevision,
		TargetParentPath:     *req.TargetParentPath,
		MaxConcurrentStreams: *req.MaxConcurrentStreams,
	})
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, account)
}

// ReplaceCookie 在换号时要求当前会话再次确认。
func (h *P115AccountHandler) ReplaceCookie(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	var req replaceP115CookieRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	account, err := h.service.BindManualAdmin(c.Request.Context(), c.Param("id"), p115accountpkg.CreateAccountInput{
		Cookie:  req.Cookie,
		AppType: req.AppType,
	}, manualProof(c, req.Confirmation))
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, account)
}

// Validate performs the explicit read-only Cookie check and persists its state transition.
func (h *P115AccountHandler) Validate(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	result, err := h.service.Validate(c.Request.Context(), c.Param("id"))
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// SetEnabled enables a validated account or disables an existing account.
func (h *P115AccountHandler) SetEnabled(c *gin.Context) {
	if !requireJWTAdminForP115AccountManagement(c) {
		return
	}
	var req setP115AccountEnabledRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	account, err := h.service.SetEnabled(c.Request.Context(), c.Param("id"), *req.Enabled)
	if err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, account)
}

func requireJWTAdminForP115AccountManagement(c *gin.Context) bool {
	authType, _ := c.Get("authType")
	if authType == "api_key" {
		c.JSON(http.StatusForbidden, gin.H{"error": "API Key 不能管理 115 账号"})
		c.Abort()
		return false
	}
	return true
}

func manualProof(c *gin.Context, confirmation string) p115accountpkg.ManualProof {
	c.Header("Cache-Control", "no-store")
	return p115accountpkg.ManualProof{Session: fmt.Sprintf("%x", sha256.Sum256([]byte(c.GetHeader("Authorization")))), Confirmation: confirmation}
}

func handleP115AccountError(c *gin.Context, err error) {
	var change *p115accountpkg.AccountChange
	switch {
	case errors.As(err, &change):
		c.JSON(http.StatusConflict, gin.H{"code": "account_change_required", "previous": change.Previous, "next": change.Next, "confirmation": change.Confirmation, "error": change.Error()})
	case errors.Is(err, p115integration.ErrCredentialRejected):
		c.JSON(http.StatusBadRequest, gin.H{"error": "115 登录凭证无效，请重新绑定"})
	case errors.Is(err, p115integration.ErrDirectoryNotFound):
		c.JSON(http.StatusBadRequest, gin.H{"code": "directory_not_found", "error": err.Error()})
	case errors.Is(err, p115accountpkg.ErrAccountNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case isP115AccountInputError(err):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, p115accountpkg.ErrAccountUnavailable),
		errors.Is(err, p115accountpkg.ErrCredentialChanged),
		errors.Is(err, p115accountpkg.ErrRuntimeStateChanged),
		errors.Is(err, p115accountpkg.ErrRoleAlreadyEnabled),
		errors.Is(err, p115accountpkg.ErrProviderUserAlreadyEnabled),
		errors.Is(err, p115accountpkg.ErrPersonalAccountAlreadyExists):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, p115integration.ErrProviderUnavailable),
		errors.Is(err, p115integration.ErrProviderProtocol),
		errors.Is(err, p115integration.ErrProviderRateLimited),
		errors.Is(err, p115integration.ErrProviderRiskControl):
		c.JSON(http.StatusBadGateway, gin.H{"error": "115 服务暂不可用"})
	case errors.Is(err, p115accountpkg.ErrPersonalPlanPolicyUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
	default:
		httpx.InternalError(c, err)
	}
}

func isP115AccountInputError(err error) bool {
	return errors.Is(err, p115accountpkg.ErrAccountIDRequired) ||
		errors.Is(err, p115accountpkg.ErrCleanupCapacityInvalid) ||
		errors.Is(err, p115accountpkg.ErrCleanupPlaybackOnly) ||
		errors.Is(err, p115accountpkg.ErrOwnerUserIDRequired) ||
		errors.Is(err, p115accountpkg.ErrInvalidRole) ||
		errors.Is(err, p115accountpkg.ErrAliasRequired) ||
		errors.Is(err, p115accountpkg.ErrAliasInvalid) ||
		errors.Is(err, p115accountpkg.ErrCookieRequired) ||
		errors.Is(err, p115accountpkg.ErrCookieInvalid) ||
		errors.Is(err, p115accountpkg.ErrAppTypeRequired) ||
		errors.Is(err, p115accountpkg.ErrAppTypeInvalid) ||
		errors.Is(err, p115accountpkg.ErrUserAgentRequired) ||
		errors.Is(err, p115accountpkg.ErrUserAgentInvalid) ||
		errors.Is(err, p115accountpkg.ErrTargetParentInvalid) ||
		errors.Is(err, p115accountpkg.ErrPlaybackTargetParentRequired) ||
		errors.Is(err, p115accountpkg.ErrSourceTargetParentUnexpected) ||
		errors.Is(err, p115accountpkg.ErrEmbyPathPrefixRequired) ||
		errors.Is(err, p115accountpkg.ErrEmbyPathPrefixInvalid) ||
		errors.Is(err, p115accountpkg.ErrSourceRootIDRequired) ||
		errors.Is(err, p115accountpkg.ErrSourceRootIDInvalid) ||
		errors.Is(err, p115accountpkg.ErrPlaybackSourceLocationUnexpected) ||
		errors.Is(err, p115accountpkg.ErrSourceLocationOnly) ||
		errors.Is(err, p115accountpkg.ErrPlaybackConfigOnly) ||
		errors.Is(err, p115accountpkg.ErrTargetParentPathRequired) ||
		errors.Is(err, p115accountpkg.ErrSeatCapacityConflict) ||
		errors.Is(err, p115accountpkg.ErrSeatCleanupRequired) ||
		errors.Is(err, p115accountpkg.ErrMaxConcurrentStreamsInvalid) ||
		errors.Is(err, p115integration.ErrDirectoryAmbiguous) ||
		errors.Is(err, p115integration.ErrInvalidRequest)
}
