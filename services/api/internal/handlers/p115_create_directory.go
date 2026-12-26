package handlers

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/services/audit"
	p115account "github.com/konghang/ember/backend/internal/services/p115account"
)

type p115DirectoryCreator interface {
	CreatePlaybackDirectory(context.Context, string, string, int64, string) error
}

// CreateDirectory 个人入口只接受当前登录用户的播放账号。
func (h *P115UserAccountHandler) CreateDirectory(c *gin.Context) {
	ownerID, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	creator, _ := h.service.(p115DirectoryCreator)
	createP115Directory(c, creator, ownerID)
}

// CreateDirectory 公共播放账号只允许超级管理员本人确认创建。
func (h *P115AccountHandler) CreateDirectory(c *gin.Context) {
	principal, ok := middleware.GetValidatedPrincipal(c)
	if !ok || !principal.IsAdmin() || c.GetString("authType") != "jwt" {
		c.JSON(http.StatusForbidden, gin.H{"error": "请使用管理员账号登录"})
		return
	}
	creator, _ := h.service.(p115DirectoryCreator)
	createP115Directory(c, creator, "")
}

// createP115Directory 将确认约束在单个账号和配置版本，保存仍由原配置入口处理。
func createP115Directory(c *gin.Context, creator p115DirectoryCreator, ownerID string) {
	var req struct {
		AccountID        string `json:"accountId"`
		TargetParentPath string `json:"targetParentPath"`
		ConfigVersion    int64  `json:"configVersion"`
		Confirmed        bool   `json:"confirmed"`
	}
	if err := decodeStrictP115JSON(c, &req); err != nil || !req.Confirmed || req.ConfigVersion < 1 ||
		strings.TrimSpace(req.TargetParentPath) == "" || strings.TrimSpace(req.AccountID) == "" ||
		(ownerID == "" && req.AccountID != c.Param("id")) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if creator == nil {
		handleP115AccountError(c, p115account.ErrDirectoryResolverUnavailable)
		return
	}
	if ownerID == "" {
		audit.Target(c.Request.Context(), "p115-accounts", req.AccountID, "")
	}
	if err := creator.CreatePlaybackDirectory(c.Request.Context(), ownerID, req.AccountID, req.ConfigVersion, req.TargetParentPath); err != nil {
		handleP115AccountError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"created": true})
}
