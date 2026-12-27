package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/logging"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
)

// InternalCreateJoinRequest 接收目标群入群申请，返回处理进度及必要的投递参数。
func (h *TelegramModerationHandler) InternalCreateJoinRequest(c *gin.Context) {
	handleJoinRequest(c, h.service.CreateJoinRequest)
}

// InternalDeliverJoinRequest 回写私聊验证消息的投递结果。
func (h *TelegramModerationHandler) InternalDeliverJoinRequest(c *gin.Context) {
	handleJoinRequest(c, h.service.DeliverJoinRequest)
}

// InternalConfirmJoinRequest 转交私聊按钮的实际操作者和原始消息供服务层核对。
func (h *TelegramModerationHandler) InternalConfirmJoinRequest(c *gin.Context) {
	handleJoinRequest(c, h.service.ConfirmJoinRequest)
}

// InternalObserveJoinMember 根据成员变更决定是否跳过群内重复验证及发送欢迎语。
func (h *TelegramModerationHandler) InternalObserveJoinMember(c *gin.Context) {
	handleJoinRequest(c, h.service.ObserveJoinMember)
}

// InternalCheckJoinRequest 供 Bot 在审批前复核当前申请。
func (h *TelegramModerationHandler) InternalCheckJoinRequest(c *gin.Context) {
	handleJoinRequest(c, h.service.CheckJoinRequest)
}

// handleJoinRequest 统一绑定内部事件，具体授权、幂等和状态流转由服务层负责。
func handleJoinRequest[T any](c *gin.Context, process func(context.Context, T) (*telegrampkg.JoinRequestResult, error)) {
	var req T
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "入群申请参数无效"})
		return
	}
	result, err := process(c.Request.Context(), req)
	if err != nil {
		writeJoinRequestError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": result})
}

// writeJoinRequestError 仅返回固定文案，防止封装的错误携带私聊链接或上游响应。
func writeJoinRequestError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, telegrampkg.ErrGroupVerificationNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "入群申请不存在"})
	case errors.Is(err, telegrampkg.ErrGroupVerificationExpired):
		c.JSON(http.StatusGone, gin.H{"error": "入群申请已超时"})
	case errors.Is(err, telegrampkg.ErrGroupVerificationCompleted):
		c.JSON(http.StatusConflict, gin.H{"error": "入群申请状态已变更"})
	case errors.Is(err, telegrampkg.ErrGroupVerificationUserMismatch), errors.Is(err, telegrampkg.ErrJoinRequestDisabled):
		c.JSON(http.StatusForbidden, gin.H{"error": "当前无法处理该入群申请"})
	case errors.Is(err, telegrampkg.ErrJoinRequestUnknown):
		c.JSON(http.StatusBadGateway, gin.H{"error": "入群审批结果未确认，请联系群管理员核对"})
	default:
		logging.InfoCtx(c.Request.Context(), "[GroupVerify] 入群申请处理失败 errorType=%T", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "入群申请处理失败"})
	}
}
