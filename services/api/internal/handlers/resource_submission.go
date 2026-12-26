package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/models"
	rp "github.com/konghang/ember/backend/internal/services/resourcepoints"
)

type ResourceSubmissionHandler struct{ Service *rp.Service }

func submissionResponse(c *gin.Context, value any, err error) {
	c.Header("Cache-Control", "no-store")
	if err == nil {
		c.JSON(http.StatusOK, value)
		return
	}
	status := http.StatusBadRequest
	switch err {
	case rp.ErrInvalid, rp.ErrShare:
	case rp.ErrMemberRequired, rp.ErrBinding, rp.ErrForbidden, rp.ErrDisabled:
		status = http.StatusForbidden
	case rp.ErrRateLimit, rp.ErrQuota:
		status = http.StatusTooManyRequests
	case rp.ErrLibraryMissing, rp.ErrOfferChanged, rp.ErrBalance, rp.ErrRequestConflict, rp.ErrConflict, rp.ErrPoints, rp.ErrDuplicate:
		status = http.StatusConflict
	case rp.ErrNotFound:
		status = http.StatusNotFound
	case rp.ErrUnavailable:
		status = http.StatusServiceUnavailable
	default:
		logging.InfoCtx(c.Request.Context(), "[Submission] 操作失败 action=%s errorType=%T", c.HandlerName(), err)
		status = http.StatusInternalServerError
		err = rp.ErrUnavailable
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

func bindSubmission(c *gin.Context, target any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(target) != nil || !errors.Is(dec.Decode(&struct{}{}), io.EOF) {
		submissionResponse(c, nil, rp.ErrInvalid)
		return false
	}
	return true
}

func (h *ResourceSubmissionHandler) list(c *gin.Context, m rp.Member, actor *models.User) {
	var q rp.Query
	if c.ShouldBindQuery(&q) != nil {
		submissionResponse(c, nil, rp.ErrInvalid)
		return
	}
	page, err := h.Service.List(c.Request.Context(), q, m, actor)
	submissionResponse(c, page, err)
}

func (h *ResourceSubmissionHandler) Mine(c *gin.Context) {
	h.list(c, rp.Member{UserID: c.GetString("userID")}, nil)
}
func (h *ResourceSubmissionHandler) Create(c *gin.Context) {
	var req rp.Input
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.Submit(c.Request.Context(), rp.Member{UserID: c.GetString("userID")}, req)
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) TelegramList(c *gin.Context) {
	tid, err := strconv.ParseInt(c.Query("telegramId"), 10, 64)
	if err != nil || tid <= 0 {
		submissionResponse(c, nil, rp.ErrBinding)
		return
	}
	h.list(c, rp.Member{TelegramID: tid}, nil)
}
func (h *ResourceSubmissionHandler) TelegramSubmit(c *gin.Context) {
	var req struct {
		rp.Input
		TelegramID int64  `json:"telegramId"`
		UserID     string `json:"userId"`
	}
	if !bindSubmission(c, &req) {
		return
	}
	if req.TelegramID <= 0 || req.UserID == "" {
		submissionResponse(c, nil, rp.ErrBinding)
		return
	}
	v, err := h.Service.Submit(c.Request.Context(), rp.Member{UserID: req.UserID, TelegramID: req.TelegramID}, req.Input)
	submissionResponse(c, v, err)
}

func submissionActor(c *gin.Context) *models.User {
	p, _ := middleware.GetValidatedPrincipal(c)
	return &models.User{ID: p.UserID, IsActive: p.IsActive, Role: p.Role, IsOperator: p.IsOperator}
}
func (h *ResourceSubmissionHandler) List(c *gin.Context) {
	h.list(c, rp.Member{}, submissionActor(c))
}
func (h *ResourceSubmissionHandler) Detail(c *gin.Context) {
	v, err := h.Service.Detail(c.Request.Context(), submissionActor(c), c.Param("id"))
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) TransferResourceSubmission(c *gin.Context) {
	var req struct {
		rp.ExpectedReview
		ItemIDs []string `json:"itemIds"`
	}
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.Transfer(c.Request.Context(), c.GetString("userID"), c.Param("id"), req.ItemIDs, req.ExpectedReview)
	submissionResponse(c, v, err)
}
func (h *ResourceSubmissionHandler) ReconcileResourceSubmission(c *gin.Context) {
	var req rp.ReconcileInput
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.Reconcile(c.Request.Context(), c.GetString("userID"), c.Param("id"), req)
	submissionResponse(c, v, err)
}
func (h *ResourceSubmissionHandler) RejectResourceSubmission(c *gin.Context) {
	var req struct {
		rp.ExpectedReview
		ReviewNote string `json:"reviewNote"`
	}
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.Reject(c.Request.Context(), c.GetString("userID"), c.Param("id"), req.ReviewNote, req.ExpectedReview)
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) ApproveResourceSubmission(c *gin.Context) {
	var req rp.ApproveInput
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.Approve(c.Request.Context(), c.GetString("userID"), c.Param("id"), req)
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) points(c *gin.Context, m rp.Member, actor *models.User) {
	var q rp.Query
	if c.ShouldBindQuery(&q) != nil {
		submissionResponse(c, nil, rp.ErrInvalid)
		return
	}
	v, err := h.Service.Points(c.Request.Context(), q, m, actor)
	submissionResponse(c, v, err)
}

func (h *ResourceSubmissionHandler) MyPoints(c *gin.Context) {
	h.points(c, rp.Member{UserID: c.GetString("userID")}, nil)
}

func (h *ResourceSubmissionHandler) MemberPoints(c *gin.Context) {
	h.points(c, rp.Member{UserID: c.Param("id")}, submissionActor(c))
}

func (h *ResourceSubmissionHandler) TelegramPoints(c *gin.Context) {
	tid, err := strconv.ParseInt(c.Query("telegramId"), 10, 64)
	if err != nil || tid <= 0 {
		submissionResponse(c, nil, rp.ErrBinding)
		return
	}
	h.points(c, rp.Member{TelegramID: tid}, nil)
}

func (h *ResourceSubmissionHandler) AdjustUserPoints(c *gin.Context) {
	var req rp.Adjustment
	if !bindSubmission(c, &req) {
		return
	}
	v, err := h.Service.Adjust(c.Request.Context(), submissionActor(c), c.Param("id"), req)
	// 仅明确未入账的业务拒绝允许前端解除待核对状态。
	switch err {
	case rp.ErrInvalid:
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_adjustment", "error": err.Error()})
	case rp.ErrBalance:
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusConflict, gin.H{"code": "point_balance_out_of_range", "error": err.Error()})
	default:
		submissionResponse(c, v, err)
	}
}
