package handlers

import (
	"errors"
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/permission"
)

func ListOperationLogs(c *gin.Context) {
	var f audit.Filter
	if c.ShouldBindQuery(&f) != nil {
		c.JSON(400, gin.H{"error": "分页参数无效"})
		return
	}
	rows, total, err := audit.List(c.Request.Context(), f)
	if errors.Is(err, audit.ErrDate) {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(200, gin.H{"data": rows, "total": total})
}

// GroupActionFailure 仅记录 Bot 已执行但未成功的群管动作，不触发重试。
func GroupActionFailure(c *gin.Context) {
	var req struct {
		Admin  int64  `json:"adminTelegramId" binding:"gt=0"`
		Target int64  `json:"targetTelegramId" binding:"gt=0"`
		Action string `json:"action" binding:"oneof=ban unban verify"`
	}
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(400, gin.H{"error": "参数无效"})
		return
	}
	ctx := c.Request.Context()
	audit.Bot(ctx, req.Admin)
	e := audit.Entry(ctx)
	e.TargetID = permission.MaskTelegramID(req.Target)
	e.TargetType = "telegram"
	e.Action = req.Action
	e.Result = "failed"
	e.ErrorMessage = "Telegram 群操作失败"
	c.JSON(http.StatusOK, gin.H{"message": "已接收"})
}

var botActionName = regexp.MustCompile(`^[a-zA-Z.]{1,60}$`)
var botTargetID = regexp.MustCompile(`^[a-zA-Z0-9_-]{0,64}$`)

// BotActionDenied 记录在 Bot 本地被拦截、未进入业务接口的管理动作。
func BotActionDenied(c *gin.Context) {
	var req struct {
		Admin  int64  `json:"adminTelegramId" binding:"gt=0"`
		Action string `json:"action"`
		Target string `json:"targetId"`
	}
	if c.ShouldBindJSON(&req) != nil || !botActionName.MatchString(req.Action) || !botTargetID.MatchString(req.Target) {
		c.JSON(400, gin.H{"error": "参数无效"})
		return
	}
	ctx := c.Request.Context()
	audit.Bot(ctx, req.Admin)
	e := audit.Entry(ctx)
	e.TargetID = req.Target
	e.TargetType = "telegram"
	e.Action = req.Action
	e.Result = "denied"
	e.ErrorMessage = "无权执行此操作"
	c.JSON(http.StatusOK, gin.H{"message": "已接收"})
}
