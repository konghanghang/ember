package handlers

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/services/permission"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
	userpkg "github.com/konghang/ember/backend/internal/services/user"
)

func (h *UserHandler) SetOperator(c *gin.Context) {
	var req struct {
		IsOperator *bool `json:"isOperator" binding:"required"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请指定运营身份"})
		return
	}
	if err := h.userService.SetOperator(c.Request.Context(), c.Param("id"), *req.IsOperator); err != nil {
		switch {
		case errors.Is(err, userpkg.ErrUserNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, permission.ErrProtectedTarget):
			protectedTarget(c)
		default:
			httpx.InternalError(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "运营身份已更新", "isOperator": *req.IsOperator})
}

func protectedTarget(c *gin.Context) {
	c.JSON(http.StatusForbidden, gin.H{"code": "TARGET_PROTECTED", "error": permission.ErrProtectedTarget.Error()})
}

func managementContext(c *gin.Context, reason string) context.Context {
	ctx := c.Request.Context()
	if middleware.IsOperator(c) {
		p, _ := middleware.GetValidatedPrincipal(c)
		return permission.WithOperator(ctx, p.UserID, reason)
	}
	if strings.TrimSpace(reason) != "" {
		return permission.WithOperator(ctx, "", reason)
	}
	return ctx
}

func managedUser(c *gin.Context, u *userpkg.UserView) any {
	if middleware.IsOperator(c) {
		return u.OperatorView()
	}
	return u
}

func writeManagedUsers(c *gin.Context, resp *userpkg.GetUsersResponse) {
	if middleware.IsOperator(c) {
		data := make([]map[string]any, 0, len(resp.Data))
		for _, u := range resp.Data {
			data = append(data, u.OperatorView())
		}
		c.JSON(http.StatusOK, gin.H{"data": data, "total": resp.Total, "page": resp.Page, "pageSize": resp.PageSize, "totalPages": resp.TotalPages})
		return
	}
	// 任免提示只需独立审批资格，避免向前端暴露整个审批名单。
	var approvers map[int64]bool
	for i := range resp.Data {
		u := &resp.Data[i]
		if u.TelegramID == nil || u.Role != "user" {
			continue
		}
		if approvers == nil {
			approvers = map[int64]bool{}
			for _, id := range telegrampkg.ConfiguredApprovers(configpkg.NewConfigService()) {
				approvers[id] = true
			}
		}
		u.HasIndependentApproval = approvers[*u.TelegramID]
	}
	c.JSON(http.StatusOK, resp)
}
