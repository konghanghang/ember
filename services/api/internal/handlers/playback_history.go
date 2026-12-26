package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	"github.com/konghang/ember/backend/internal/middleware"
	playbackpkg "github.com/konghang/ember/backend/internal/services/playback"
)

type PlaybackHistoryHandler struct {
	// query 默认指向 PlaybackHistoryService.GetPlaybackHistory，测试可替换以避免访问 Playback Reporting。
	query func(ctx context.Context, req playbackpkg.PlaybackHistoryRequest) (*playbackpkg.PlaybackHistoryResponse, error)
}

func NewPlaybackHistoryHandler() *PlaybackHistoryHandler {
	return &PlaybackHistoryHandler{
		query: playbackpkg.NewPlaybackHistoryService().GetPlaybackHistory,
	}
}

// userPlaybackHistoryRequest 是用户端历史查询参数；不含 userId / username，用户身份只取自登录态。
type userPlaybackHistoryRequest struct {
	Keyword   string `form:"keyword"`
	StartDate string `form:"startDate"`
	EndDate   string `form:"endDate"`
	Page      int    `form:"page"`
	PageSize  int    `form:"pageSize"`
}

// userPlaybackHistoryItem 是用户端历史条目，不返回 Emby 用户 ID 与用户名。
type userPlaybackHistoryItem struct {
	ItemName              string    `json:"itemName"`
	ItemType              string    `json:"itemType"`
	PlayedAt              time.Time `json:"playedAt"`
	DeviceName            string    `json:"deviceName"`
	ClientName            string    `json:"clientName"`
	PlayDuration          int64     `json:"playDuration"`
	PlayDurationFormatted string    `json:"playDurationFormatted"`
}

// GetPlaybackHistory 分页查询播放历史（管理员）
// GET /api/v1/admin/playback-history
func (h *PlaybackHistoryHandler) GetPlaybackHistory(c *gin.Context) {
	var req playbackpkg.PlaybackHistoryRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	req.Operator = middleware.IsOperator(c)
	resp, err := h.query(c.Request.Context(), req)
	if err != nil {
		writePlaybackHistoryError(c, err)
		return
	}

	c.JSON(http.StatusOK, resp)
}

// GetCurrentUserPlaybackHistory 分页查询当前登录用户自己的播放历史，忽略请求中的任何用户参数。
// GET /api/v1/profile/playback-history
func (h *PlaybackHistoryHandler) GetCurrentUserPlaybackHistory(c *gin.Context) {
	userID := c.GetString("userID")
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}

	var req userPlaybackHistoryRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	resp, err := h.query(c.Request.Context(), playbackpkg.PlaybackHistoryRequest{
		UserID:    userID,
		Keyword:   req.Keyword,
		StartDate: req.StartDate,
		EndDate:   req.EndDate,
		Page:      req.Page,
		PageSize:  req.PageSize,
	})
	if err != nil {
		writePlaybackHistoryError(c, err)
		return
	}

	items := make([]userPlaybackHistoryItem, 0, len(resp.Data))
	for _, item := range resp.Data {
		items = append(items, userPlaybackHistoryItem{
			ItemName:              item.ItemName,
			ItemType:              item.ItemType,
			PlayedAt:              item.PlayedAt,
			DeviceName:            item.DeviceName,
			ClientName:            item.ClientName,
			PlayDuration:          item.PlayDuration,
			PlayDurationFormatted: item.PlayDurationFormatted,
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": items, "total": resp.Total, "page": resp.Page, "pageSize": resp.PageSize})
}

// writePlaybackHistoryError 统一播放历史错误映射：参数类错误 400，Playback Reporting 不可用 503，其余 500。
func writePlaybackHistoryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, playbackpkg.ErrPlaybackHistoryInvalidDate),
		errors.Is(err, playbackpkg.ErrPlaybackHistoryInvalidKeyword),
		errors.Is(err, playbackpkg.ErrPlaybackHistoryInvalidUserID),
		errors.Is(err, playbackpkg.ErrPlaybackHistorySchemaUnsupported),
		errors.Is(err, playbackpkg.ErrPlaybackHistoryUserNotFound):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, playbackpkg.ErrPlaybackHistoryQueryFailed):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": playbackpkg.ErrPlaybackHistoryQueryFailed.Error()})
	default:
		httpx.InternalError(c, err)
	}
}
