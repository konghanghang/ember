package handlers

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/permission"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
)

func (h *InternalAdminHandler) GetApprovalRecipients(c *gin.Context) {
	ids, err := telegrampkg.ApprovalRecipients(c.Request.Context(), h.config)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": ids})
}

// GetPermissions 仅公开 Bot 支持的运营动作，群管预检同时校验实际目标。
func (h *InternalAdminHandler) GetPermissions(c *gin.Context) {
	id := parseAdminTelegramIDQuery(c)
	if id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 Telegram ID"})
		return
	}
	ctx := c.Request.Context()
	actor, err := h.lookupOperator(ctx, id)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	actions := []string{}
	if h.canApprove(id, actor) {
		actions = append(actions, "subscription.approve")
	}
	if actor != "" {
		for _, action := range []string{"user.read", "user.embyAccess", "telegram.ban.manage"} {
			if !permission.Allows("user", true, action) {
				continue
			}
			if action == "telegram.ban.manage" && c.Request.URL.Query().Has("targetTelegramId") {
				target, err := strconv.ParseInt(c.Query("targetTelegramId"), 10, 64)
				if err != nil || target <= 0 {
					continue
				}
				err = permission.CheckTelegramTarget(permission.WithOperator(ctx, actor, ""), db.DB, target)
				if errors.Is(err, permission.ErrProtectedTarget) {
					continue
				}
				if err != nil {
					httpx.InternalError(c, err)
					return
				}
			}
			actions = append(actions, action)
		}
	}
	c.JSON(http.StatusOK, gin.H{"isOperator": actor != "", "data": actions})
}

func (h *InternalAdminHandler) canApprove(id int64, actor string) bool {
	return permission.Allows("user", actor != "", "subscription.approve") || slices.Contains(telegrampkg.ConfiguredApprovers(h.config), id)
}

// RequireApproval 在每次审批、拒绝交互时重新检查当前授权。显式审批人若同时是运营，也要受本人求片限制。
func (h *InternalAdminHandler) RequireApproval(c *gin.Context) {
	id := parseAdminTelegramIDQuery(c)
	if c.Request.Method == http.MethodPost {
		var req pendingRejectPopRequest
		if err := c.ShouldBindBodyWithJSON(&req); err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
			return
		}
		var err error
		id, err = strconv.ParseInt(req.AdminUserID, 10, 64)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "无效的 Telegram ID"})
			return
		}
	}
	ctx := c.Request.Context()
	audit.Bot(ctx, id)
	if id <= 0 {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "需要审批权限"})
		return
	}
	actor, err := h.lookupOperator(ctx, id)
	if err != nil {
		c.Abort()
		httpx.InternalError(c, err)
		return
	}
	if !h.canApprove(id, actor) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "需要审批权限"})
		return
	}
	if actor != "" {
		c.Request = c.Request.WithContext(permission.WithOperator(ctx, actor, ""))
	}
	c.Next()
}

// authorizeUserAction 独立配置的 Bot 管理员沿用原有授权；运营按用户操作逐项校验。
func (h *InternalAdminHandler) authorizeUserAction(c *gin.Context, id int64, action string) (string, bool) {
	ctx := c.Request.Context()
	audit.Bot(ctx, id)
	configured, err := strconv.ParseInt(strings.TrimSpace(h.config.GetString("TELEGRAM_ADMIN_CHAT_ID")), 10, 64)
	if id > 0 && err == nil && configured == id {
		return "", true
	}
	if id > 0 {
		actor, err := h.lookupOperator(ctx, id)
		if err != nil {
			httpx.InternalError(c, err)
			return "", false
		}
		if permission.Allows("user", actor != "", action) {
			return actor, true
		}
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "无权执行管理员操作"})
	return "", false
}
