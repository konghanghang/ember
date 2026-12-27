package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/permission"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
)

// TelegramModerationHandler 处理 Telegram 群管相关的公开验证、管理后台与 Bot Internal API 请求。
type TelegramModerationHandler struct {
	service *telegrampkg.GroupModerationService
}

// NewTelegramModerationHandler 创建群管 Handler 实例。
func NewTelegramModerationHandler() *TelegramModerationHandler {
	return &TelegramModerationHandler{
		service: telegrampkg.NewGroupModerationService(),
	}
}

// NewTelegramModerationHandlerWithService 允许测试注入自定义群管服务。
func NewTelegramModerationHandlerWithService(svc *telegrampkg.GroupModerationService) *TelegramModerationHandler {
	return &TelegramModerationHandler{service: svc}
}

// GetPublicGroupVerification 返回公开入群验证页所需的状态摘要与 Turnstile Site Key。
func (h *TelegramModerationHandler) GetPublicGroupVerification(c *gin.Context) {
	token := strings.TrimSpace(c.Param("token"))
	info, err := h.service.GetPublicVerification(token)
	if err != nil {
		if errors.Is(err, telegrampkg.ErrGroupVerificationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询验证状态失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": info})
}

// SubmitPublicGroupVerification 返回本次验证的实际进度，申请人可能仍需私聊确认。
func (h *TelegramModerationHandler) SubmitPublicGroupVerification(c *gin.Context) {
	token := strings.TrimSpace(c.Param("token"))
	var req telegrampkg.SubmitGroupVerificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请先完成人机验证"})
		return
	}
	req.ClientIP = c.ClientIP()

	status, err := h.service.SubmitPublicVerification(c.Request.Context(), token, req)
	if err != nil {
		switch {
		case errors.Is(err, telegrampkg.ErrJoinRequestDisabled), errors.Is(err, telegrampkg.ErrJoinRequestUnknown):
			writeJoinRequestError(c, err)
		case errors.Is(err, telegrampkg.ErrGroupVerificationNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, telegrampkg.ErrGroupVerificationExpired):
			c.JSON(http.StatusGone, gin.H{"error": err.Error()})
		case errors.Is(err, telegrampkg.ErrGroupVerificationCompleted):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, telegrampkg.ErrGroupVerificationInitData),
			errors.Is(err, telegrampkg.ErrGroupVerificationUserMismatch),
			errors.Is(err, telegrampkg.ErrGroupVerificationTurnstile):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, telegrampkg.ErrGroupVerificationSyncFailed):
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "验证提交失败，请稍后重试"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"status": status}})
}

// ListAdminKeywordRules 返回管理后台可见的全部关键词规则。
func (h *TelegramModerationHandler) ListAdminKeywordRules(c *gin.Context) {
	rules, err := h.service.ListKeywordRules(false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询关键词规则失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rules, "total": len(rules)})
}

// CreateAdminKeywordRule 新增关键词回复规则。
func (h *TelegramModerationHandler) CreateAdminKeywordRule(c *gin.Context) {
	var req telegrampkg.UpsertKeywordRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数不完整或格式无效"})
		return
	}
	rule, err := h.service.CreateKeywordRule(c.Request.Context(), req)
	if err != nil {
		if errors.Is(err, telegrampkg.ErrKeywordRuleInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建关键词规则失败"})
		return
	}
	audit.Target(c.Request.Context(), "keyword-rules", rule.ID, "")
	c.JSON(http.StatusCreated, gin.H{"data": rule})
}

// UpdateAdminKeywordRule 更新指定关键词回复规则。
func (h *TelegramModerationHandler) UpdateAdminKeywordRule(c *gin.Context) {
	var req telegrampkg.UpsertKeywordRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数不完整或格式无效"})
		return
	}
	rule, err := h.service.UpdateKeywordRule(c.Request.Context(), c.Param("id"), req)
	if err != nil {
		switch {
		case errors.Is(err, telegrampkg.ErrKeywordRuleNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, telegrampkg.ErrKeywordRuleInvalid):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "更新关键词规则失败"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rule})
}

// DeleteAdminKeywordRule 删除指定关键词回复规则。
func (h *TelegramModerationHandler) DeleteAdminKeywordRule(c *gin.Context) {
	if err := h.service.DeleteKeywordRule(c.Request.Context(), c.Param("id")); err != nil {
		if errors.Is(err, telegrampkg.ErrKeywordRuleNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除关键词规则失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已删除"})
}

// ListAdminGroupVerifications 分页返回入群验证记录列表。
func (h *TelegramModerationHandler) ListAdminGroupVerifications(c *gin.Context) {
	page, pageSize := parseModerationPagination(c)
	rows, total, err := h.service.ListGroupVerifications(telegrampkg.ListGroupVerificationsRequest{
		Page:     page,
		PageSize: pageSize,
		Status:   c.Query("status"),
		Keyword:  c.Query("keyword"),
		Operator: middleware.IsOperator(c),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询验证记录失败"})
		return
	}
	var data any = rows
	if middleware.IsOperator(c) {
		data = telegrampkg.OperatorVerificationViews(rows)
	}
	c.JSON(http.StatusOK, gin.H{
		"data":     data,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

// ListAdminGroupBans 分页返回群封禁名单列表。
func (h *TelegramModerationHandler) ListAdminGroupBans(c *gin.Context) {
	page, pageSize := parseModerationPagination(c)
	rows, total, err := h.service.ListGroupBans(telegrampkg.ListGroupBansRequest{
		Page:     page,
		PageSize: pageSize,
		Status:   c.Query("status"),
		Keyword:  c.Query("keyword"),
		Operator: middleware.IsOperator(c),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询封禁名单失败"})
		return
	}
	var data any = rows
	if middleware.IsOperator(c) {
		data, err = h.service.OperatorBanViews(rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "查询封禁名单失败"})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"data":     data,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

// AdminUnbanGroupMember 管理后台触发一键解封群成员。
func (h *TelegramModerationHandler) AdminUnbanGroupMember(c *gin.Context) {
	operatorName := "管理后台"
	if name, ok := c.Get("username"); ok {
		if s, ok := name.(string); ok && strings.TrimSpace(s) != "" {
			operatorName = s
		}
	}
	record, err := h.service.AdminUnbanGroupMember(c.Request.Context(), c.Param("id"), operatorName)
	if err != nil {
		switch {
		case errors.Is(err, permission.ErrProtectedTarget):
			protectedTarget(c)
		case errors.Is(err, telegrampkg.ErrGroupBanNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, telegrampkg.ErrGroupBanNotActive):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		}
		return
	}
	if middleware.IsOperator(c) {
		c.JSON(http.StatusOK, gin.H{"data": telegrampkg.OperatorBanView(*record, false)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": record})
}

// InternalCreateGroupVerification 供 Bot 创建待验证单。
func (h *TelegramModerationHandler) InternalCreateGroupVerification(c *gin.Context) {
	var req telegrampkg.CreateGroupVerificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数无效"})
		return
	}
	res, err := h.service.CreateGroupVerification(req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建验证记录失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": res})
}

// InternalAttachVerificationMessage 供 Bot 回填群内验证提示消息 ID。
func (h *TelegramModerationHandler) InternalAttachVerificationMessage(c *gin.Context) {
	var req struct {
		ID              string `json:"id" binding:"required"`
		PromptMessageID int64  `json:"promptMessageId" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数无效"})
		return
	}
	if err := h.service.AttachVerificationMessage(req.ID, req.PromptMessageID); err != nil {
		if errors.Is(err, telegrampkg.ErrGroupVerificationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新验证消息失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": true}})
}

// InternalLookupGroupVerification 供 Bot 私聊 /start verify_<token> 校验归属用户。
func (h *TelegramModerationHandler) InternalLookupGroupVerification(c *gin.Context) {
	var req struct {
		Token string `json:"token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数无效"})
		return
	}
	res, err := h.service.LookupVerificationByToken(req.Token)
	if err != nil {
		if errors.Is(err, telegrampkg.ErrGroupVerificationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询验证记录失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": res})
}

// GroupActor 区分 Ember 运营授权、Telegram 原生管理事件和自动验证任务。
type GroupActor struct {
	AdminTelegramID int64 `json:"adminTelegramId"`
	OperatorOnly    bool  `json:"operatorOnly"`
}

func (actor GroupActor) authorize(c *gin.Context) bool {
	ctx := c.Request.Context()
	if actor.AdminTelegramID > 0 {
		audit.Bot(ctx, actor.AdminTelegramID)
	}
	if !actor.OperatorOnly {
		return true
	}
	if actor.AdminTelegramID <= 0 {
		protectedTarget(c)
		return false
	}
	id, err := telegrampkg.LookupOperator(ctx, actor.AdminTelegramID)
	if err != nil || id == "" {
		protectedTarget(c)
		return false
	}
	c.Request = c.Request.WithContext(permission.WithOperator(ctx, id, ""))
	return true
}

// InternalBanGroupVerification 接收 Bot 已二次确认的群管请求，运营仍按当前绑定与目标授权。
func (h *TelegramModerationHandler) InternalBanGroupVerification(c *gin.Context) {
	var req struct {
		GroupActor
		telegrampkg.BanGroupVerificationRequest
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.AdminTelegramID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数无效"})
		return
	}
	ctx := c.Request.Context()
	audit.Target(ctx, "group-verifications", req.VerificationID, "")
	audit.Reason(ctx, "入群验证时管理员永久封禁")
	if !req.authorize(c) {
		return
	}
	if req.OperatorOnly && !permission.Allows("user", true, "telegram.ban.manage") {
		protectedTarget(c)
		return
	}
	err := h.service.BanGroupVerification(c.Request.Context(), req.BanGroupVerificationRequest, req.AdminTelegramID)
	switch {
	case errors.Is(err, permission.ErrProtectedTarget):
		protectedTarget(c)
	case errors.Is(err, telegrampkg.ErrGroupVerificationCompleted):
		c.JSON(http.StatusConflict, gin.H{"error": "验证已处理、已过期或消息不匹配"})
	case errors.Is(err, telegrampkg.ErrGroupVerificationBanFailed):
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "入群封禁失败"})
	default:
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"updated": true}})
	}
}

// InternalResolveGroupVerification 供 Bot 回写管理员放行或退群终态。
func (h *TelegramModerationHandler) InternalResolveGroupVerification(c *gin.Context) {
	var req struct {
		GroupActor
		telegrampkg.ResolveGroupVerificationRequest
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数无效"})
		return
	}
	if !req.authorize(c) {
		return
	}

	audit.Target(c.Request.Context(), "group-verifications", req.ID, "")
	res, err := h.service.ResolveGroupVerification(c.Request.Context(), req.ResolveGroupVerificationRequest)
	if errors.Is(err, permission.ErrProtectedTarget) {
		protectedTarget(c)
		return
	}
	if errors.Is(err, telegrampkg.ErrGroupVerificationCompleted) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		if errors.Is(err, telegrampkg.ErrGroupVerificationNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	audit.Target(c.Request.Context(), "group-verifications", res.ID, "")
	c.JSON(http.StatusOK, gin.H{"data": res})
}

// InternalListKeywordRules 供 Bot 拉取已启用的关键词规则。
func (h *TelegramModerationHandler) InternalListKeywordRules(c *gin.Context) {
	rules, err := h.service.ListKeywordRules(true)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询关键词规则失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rules})
}

// InternalRecordGroupBan 供 Bot 同步群成员封禁记录。
func (h *TelegramModerationHandler) InternalRecordGroupBan(c *gin.Context) {
	var req struct {
		GroupActor
		telegrampkg.RecordGroupBanRequest
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数无效"})
		return
	}
	if !req.authorize(c) {
		return
	}
	audit.Reason(c.Request.Context(), req.Reason)
	record, err := h.service.RecordGroupBan(c.Request.Context(), req.RecordGroupBanRequest)
	if errors.Is(err, permission.ErrProtectedTarget) {
		protectedTarget(c)
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "写入封禁记录失败"})
		return
	}
	audit.Target(c.Request.Context(), "group-bans", record.ID, "")
	c.JSON(http.StatusOK, gin.H{"data": record})
}

// InternalLookupGroupBan 按封禁记录 ID 返回记录，不改变状态。
func (h *TelegramModerationHandler) InternalLookupGroupBan(c *gin.Context) {
	var req struct {
		BanID string `json:"banId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数无效"})
		return
	}
	record, err := h.service.LookupGroupBan(req.BanID)
	if err != nil {
		if errors.Is(err, telegrampkg.ErrGroupBanNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询封禁记录失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": record})
}

// InternalMarkGroupUnbanned 供 Bot 同步群成员解封记录。
func (h *TelegramModerationHandler) InternalMarkGroupUnbanned(c *gin.Context) {
	var req struct {
		GroupActor
		telegrampkg.MarkGroupUnbannedRequest
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数无效"})
		return
	}
	if !req.authorize(c) {
		return
	}

	audit.Target(c.Request.Context(), "group-bans", req.BanID, "")
	record, err := h.service.MarkGroupUnbanned(c.Request.Context(), req.MarkGroupUnbannedRequest)
	if errors.Is(err, permission.ErrProtectedTarget) {
		protectedTarget(c)
		return
	}
	if err != nil {
		if errors.Is(err, telegrampkg.ErrGroupBanNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新解封记录失败"})
		return
	}
	audit.Target(c.Request.Context(), "group-bans", record.ID, "")
	c.JSON(http.StatusOK, gin.H{"data": record})
}

func parseModerationPagination(c *gin.Context) (int, int) {
	page, err := strconv.Atoi(strings.TrimSpace(c.DefaultQuery("page", "1")))
	if err != nil || page <= 0 {
		page = 1
	}
	pageSize, err := strconv.Atoi(strings.TrimSpace(c.DefaultQuery("pageSize", "20")))
	if err != nil || pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}
