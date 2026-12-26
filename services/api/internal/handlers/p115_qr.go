package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	p "github.com/konghang/ember/backend/internal/services/p115account"
)

type P115QRHandler struct {
	Service interface {
		InvalidatePersonal(context.Context, string)
		Start(context.Context, p.QRScope, string, string, p.CreateAccountInput) (p.QRResult, error)
		Step(context.Context, p.QRScope, string, string) (p.QRResult, error)
	}
}

func qrScope(c *gin.Context) (p.QRScope, bool) {
	c.Header("Cache-Control", "no-store")
	principal, ok := middleware.GetValidatedPrincipal(c)
	if !ok || !principal.IsActive || c.GetHeader("Authorization") == "" || c.GetString("authType") == "api_key" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "请使用本人登录会话"})
		return p.QRScope{}, false
	}
	return p.QRScope{UserID: principal.UserID, Session: manualProof(c, "").Session, Admin: principal.IsAdmin()}, true
}

// P115QRDevices 读取本地候选设备，无需创建扫码会话或请求 115。
func (h *P115QRHandler) P115QRDevices(c *gin.Context) {
	if _, ok := qrScope(c); !ok {
		return
	}
	devices := p115.QRDevices()
	c.JSON(http.StatusOK, gin.H{"data": devices, "defaultDevice": devices[0].Value})
}

func (h *P115QRHandler) StartP115QR(c *gin.Context) {
	scope, ok := qrScope(c)
	if !ok {
		return
	}
	var req struct {
		Device         string                 `json:"device"`
		AccountID      string                 `json:"accountId"`
		Role           models.P115AccountRole `json:"role"`
		Alias          string                 `json:"alias"`
		UserAgent      string                 `json:"userAgent"`
		EmbyPathPrefix string                 `json:"embyPathPrefix"`
		SourceRootID   string                 `json:"sourceRootId"`
	}
	if decodeStrictP115JSON(c, &req) != nil || (!scope.Admin && (req.Role != "" || req.Alias != "" || req.UserAgent != "" || req.EmbyPathPrefix != "" || req.SourceRootID != "")) ||
		(scope.Admin && req.AccountID == "" && req.Role != models.P115AccountRoleSource && req.Role != models.P115AccountRolePlayback) {
		c.JSON(400, gin.H{"error": "请检查扫码设备或账号配置"})
		return
	}
	in := p.CreateAccountInput{Role: req.Role, Alias: req.Alias, UserAgent: req.UserAgent, EmbyPathPrefix: req.EmbyPathPrefix, SourceRootID: req.SourceRootID}
	audit.Target(c.Request.Context(), "p115-accounts", req.AccountID, "")
	r, err := h.Service.Start(c.Request.Context(), scope, req.AccountID, req.Device, in)
	sendQRResult(c, r, err)
}

func (h *P115QRHandler) StepP115QR(c *gin.Context) {
	scope, ok := qrScope(c)
	if !ok {
		return
	}
	var req struct {
		SessionID string `json:"sessionId"`
		Action    string `json:"action"`
	}
	if decodeStrictP115JSON(c, &req) != nil || req.SessionID == "" || (req.Action != "poll" && req.Action != "confirm" && req.Action != "cancel") {
		c.JSON(400, gin.H{"error": "请检查扫码操作"})
		return
	}
	r, err := h.Service.Step(c.Request.Context(), scope, req.SessionID, req.Action)
	if r.AccountID != "" {
		audit.Target(c.Request.Context(), "p115-accounts", r.AccountID, "")
	}
	if err == nil && (r.Replay || (req.Action == "poll" && r.Status != "completed" && r.Status != "failed")) {
		c.Set("p115QRReadOnly", true)
	}
	sendQRResult(c, r, err)
}

func sendQRResult(c *gin.Context, r p.QRResult, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, r)
	case errors.Is(err, p.ErrQRUnavailable):
		c.JSON(503, gin.H{"error": p.ErrQRUnavailable.Error()})
	case errors.Is(err, p.ErrQRBusy):
		c.JSON(429, gin.H{"error": p.ErrQRBusy.Error()})
	case errors.Is(err, p.ErrQRExpired):
		c.JSON(410, gin.H{"error": p.ErrQRExpired.Error()})
	case errors.Is(err, p115.ErrInvalidRequest):
		c.JSON(400, gin.H{"error": "扫码参数无效"})
	case errors.Is(err, p115.ErrProviderRejected), errors.Is(err, p115.ErrProxyConfigUnavailable), errors.Is(err, context.DeadlineExceeded):
		c.JSON(502, gin.H{"error": "115 扫码暂不可用，请重试"})
	default:
		handleP115AccountError(c, err)
	}
}

// 首次绑定没有旧账号版本，手动变更后需同步废弃尚未确认的扫码。
func (h *P115QRHandler) InvalidatePersonalQR(c *gin.Context) {
	c.Next()
	if c.Writer.Status() >= 200 && c.Writer.Status() < 300 {
		h.Service.InvalidatePersonal(c.Request.Context(), c.GetString("userID"))
	}
}
