package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/p115seat"
	"github.com/konghang/ember/backend/internal/services/permission"
)

type P115SeatHandler struct {
	service *p115seat.Service
}

func NewP115SeatHandler(s *p115seat.Service) *P115SeatHandler {
	return &P115SeatHandler{service: s}
}

func (h *P115SeatHandler) Host(c *gin.Context) {
	id, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	view, err := h.service.Host(c.Request.Context(), id)
	respondSeat(c, view, err)
}

func (h *P115SeatHandler) SetSharing(c *gin.Context) {
	id, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	var req struct {
		Enabled      *bool  `json:"sharingEnabled"`
		Version      string `json:"sharingVersion"`
		Acknowledged bool   `json:"riskAcknowledged"`
	}
	// 关闭共享会解散整个车队，缺失开关时不能默认关闭。
	if decodeStrictP115JSON(c, &req) != nil || req.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请明确是否开启共享"})
		return
	}
	if !*req.Enabled && strings.TrimSpace(req.Version) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请刷新车队信息后再关闭共享"})
		return
	}
	respondSeat(c, nil, h.service.SetSharing(c.Request.Context(), id, *req.Enabled, req.Acknowledged, req.Version))
}

func (h *P115SeatHandler) CreateInvite(c *gin.Context) {
	id, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	invite, err := h.service.CreateInvite(c.Request.Context(), id)
	c.Header("Cache-Control", "no-store")
	respondSeat(c, invite, err)
}

func (h *P115SeatHandler) RevokeInvite(c *gin.Context) {
	id, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	respondSeat(c, nil, h.service.RevokeInvite(c.Request.Context(), id, c.Param("inviteId")))
}

func (h *P115SeatHandler) Remove(c *gin.Context) {
	id, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	respondSeat(c, nil, h.service.Remove(c.Request.Context(), id, c.Param("seatId")))
}

func (h *P115SeatHandler) Seat(c *gin.Context) {
	id, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	view, err := h.service.Seat(c.Request.Context(), id)
	respondSeat(c, view, err)
}

func (h *P115SeatHandler) Join(c *gin.Context) {
	id, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	var req struct {
		Code string `json:"inviteCode"`
	}
	if decodeStrictP115JSON(c, &req) != nil || strings.TrimSpace(req.Code) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入邀请码"})
		return
	}
	respondSeat(c, nil, h.service.Join(c.Request.Context(), id, strings.TrimSpace(req.Code)))
}

func (h *P115SeatHandler) Leave(c *gin.Context) {
	id, ok := p115CurrentUserID(c)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(c.Query("seatId"))
	if seatID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请刷新车位信息后再退出"})
		return
	}
	respondSeat(c, nil, h.service.Leave(c.Request.Context(), id, seatID))
}

func (h *P115SeatHandler) ListP115Seats(c *gin.Context) {
	var query struct {
		Keyword  string `form:"keyword" binding:"max=100"`
		Page     int    `form:"page,default=1" binding:"min=1,max=1000000"`
		PageSize int    `form:"pageSize,default=20" binding:"min=1,max=100"`
	}
	if c.ShouldBindQuery(&query) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "查询参数无效"})
		return
	}
	rows, total, err := h.service.List(c.Request.Context(), strings.TrimSpace(query.Keyword), query.Page, query.PageSize)
	respondSeat(c, gin.H{"data": rows, "total": total, "page": query.Page, "pageSize": query.PageSize}, err)
}

func (h *P115SeatHandler) EndP115Seat(c *gin.Context) {
	var req struct {
		Reason string `json:"reason"`
	}
	if c.Request.ContentLength != 0 && decodeStrictP115JSON(c, &req) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	ctx := c.Request.Context()
	audit.Reason(ctx, req.Reason)
	if actor, _ := permission.Operator(ctx); actor != "" {
		ctx = permission.WithOperator(ctx, actor, req.Reason)
	}
	respondSeat(c, nil, h.service.End(ctx, c.Param("id")))
}

func (h *P115SeatHandler) CloseP115SeatHost(c *gin.Context) {
	var req struct {
		Version string `json:"sharingVersion"`
	}
	if decodeStrictP115JSON(c, &req) != nil || strings.TrimSpace(req.Version) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请刷新车队信息后再关闭共享"})
		return
	}
	respondSeat(c, nil, h.service.Close(c.Request.Context(), c.Param("id"), req.Version))
}

func respondSeat(c *gin.Context, data any, err error) {
	if err == nil {
		if data == nil {
			data = gin.H{"message": "操作成功"}
		}
		c.JSON(http.StatusOK, data)
		return
	}
	var status int
	switch {
	case errors.Is(err, permission.ErrProtectedTarget), errors.Is(err, p115seat.ErrHostDisabled):
		status = http.StatusForbidden
	case errors.Is(err, p115seat.ErrInvalidInvite), errors.Is(err, p115seat.ErrRiskRequired), errors.Is(err, permission.ErrReasonRequired):
		status = http.StatusBadRequest
	case errors.Is(err, p115seat.ErrRateLimited):
		status = http.StatusTooManyRequests
	case errors.Is(err, p115seat.ErrStale), errors.Is(err, p115seat.ErrConflict), errors.Is(err, p115seat.ErrUnavailable):
		status = http.StatusConflict
	case errors.Is(err, p115seat.ErrNotFound):
		status = http.StatusNotFound
	default:
		httpx.InternalError(c, err)
		return
	}
	c.JSON(status, gin.H{"error": err.Error()})
}
