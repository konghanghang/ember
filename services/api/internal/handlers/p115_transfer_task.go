package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	"github.com/konghang/ember/backend/internal/services/p115ops"
)

type p115TransferTaskService interface {
	List(context.Context, p115ops.TransferTaskQuery) (*p115ops.TransferTaskListResponse, error)
	FailureSummary(context.Context, p115ops.TransferTaskQuery) ([]p115ops.FailureCount, error)
}

// P115TransferTaskHandler 提供 JWT 管理员只读的转存任务查询。
type P115TransferTaskHandler struct {
	service p115TransferTaskService
}

// NewP115TransferTaskHandler 创建转存任务查询处理器。
func NewP115TransferTaskHandler(service *p115ops.TransferTaskService) *P115TransferTaskHandler {
	return &P115TransferTaskHandler{service: service}
}

// List 分页查询转存任务。
// GET /api/v1/admin/p115/transfer-tasks
func (h *P115TransferTaskHandler) List(c *gin.Context) {
	query, ok := bindTransferTaskQuery(c)
	if !ok {
		return
	}
	resp, err := h.service.List(c.Request.Context(), query)
	if err != nil {
		writeTransferTaskError(c, err)
		return
	}
	c.JSON(http.StatusOK, resp)
}

// FailureSummary 返回筛选范围内失败任务的原因分布。
// GET /api/v1/admin/p115/transfer-tasks/failure-summary
func (h *P115TransferTaskHandler) FailureSummary(c *gin.Context) {
	query, ok := bindTransferTaskQuery(c)
	if !ok {
		return
	}
	items, err := h.service.FailureSummary(c.Request.Context(), query)
	if err != nil {
		writeTransferTaskError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

// bindTransferTaskQuery 拒绝 API Key 并绑定查询参数，失败时已写出响应。
func bindTransferTaskQuery(c *gin.Context) (p115ops.TransferTaskQuery, bool) {
	var query p115ops.TransferTaskQuery
	if !requireJWTAdminForP115AccountManagement(c) {
		return query, false
	}
	if err := c.ShouldBindQuery(&query); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return query, false
	}
	return query, true
}

// writeTransferTaskError 参数错误映射 400，数据库不可用映射 503。
func writeTransferTaskError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, p115ops.ErrTransferTaskQueryInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": p115ops.ErrTransferTaskQueryInvalid.Error()})
	case errors.Is(err, p115ops.ErrTransferTaskStoreUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": p115ops.ErrTransferTaskStoreUnavailable.Error()})
	default:
		httpx.InternalError(c, err)
	}
}
