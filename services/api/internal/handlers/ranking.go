package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/models"
	playbackpkg "github.com/konghang/ember/backend/internal/services/playback"
)

type RankingHandler struct {
	service rankingService
}

type rankingService interface {
	GetLatestRanking(ctx context.Context, period models.RankingPeriod) (*playbackpkg.RankingResult, error)
	GenerateRanking(ctx context.Context, period models.RankingPeriod, start, end *time.Time) error
	PreviewRanking(ctx context.Context, period models.RankingPeriod) (*playbackpkg.RankingResult, error)
	GetHistoryRanking(period models.RankingPeriod, rangeStart, rangeEnd time.Time) (*playbackpkg.RankingResult, error)
	GetRankingLibraryAllowlist(ctx context.Context) (*playbackpkg.RankingLibraryAllowlistSettings, error)
	UpdateRankingLibraryAllowlist(ctx context.Context, libraryIDs []string, updatedByUserID *string) (*playbackpkg.RankingLibraryAllowlistSettings, error)
}

type RankingItemResponse struct {
	Rank      int    `json:"rank"`
	ItemKey   string `json:"itemKey"`
	ItemName  string `json:"itemName"`
	PlayCount int    `json:"playCount"`
	Duration  int64  `json:"duration"`
}

type RankingResponse struct {
	Period        string                `json:"period"`
	BatchID       string                `json:"batchId,omitempty"`
	SnapshotAt    string                `json:"snapshotAt"`
	PeriodStart   string                `json:"periodStart"`
	PeriodEnd     string                `json:"periodEnd"`
	CutoffAt      string                `json:"cutoffAt"`
	TotalDuration int64                 `json:"totalDuration"`
	Movies        []RankingItemResponse `json:"movies"`
	Episodes      []RankingItemResponse `json:"episodes"`
}

func NewRankingHandler() *RankingHandler {
	return &RankingHandler{
		service: playbackpkg.NewPlaybackRankingService(),
	}
}

type updateRankingLibraryAllowlistRequest struct {
	LibraryIDs []string `json:"libraryIds"`
}

// GetLatestRanking 获取最新排行
// GET /api/v1/rankings/latest?period=daily
func (h *RankingHandler) GetLatestRanking(c *gin.Context) {
	period := models.RankingPeriod(c.DefaultQuery("period", string(models.RankingDaily)))

	if period != models.RankingDaily && period != models.RankingWeekly {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 period 参数"})
		return
	}

	result, err := h.service.GetLatestRanking(c.Request.Context(), period)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, buildRankingResponse(period, result, loadTimezone()))
}

func loadTimezone() *time.Location {
	return configpkg.LoadConfiguredTimezone()
}

// GenerateRanking 手动触发排行榜生成；start/end 是业务时区内含首尾的日期，转换为半开区间交给业务层。
// POST /api/v1/admin/cron/generate-ranking?type=daily
// POST /api/v1/admin/cron/generate-ranking?type=daily&start=2026-02-10&end=2026-02-13
func (h *RankingHandler) GenerateRanking(c *gin.Context) {
	rankType := c.DefaultQuery("type", "daily")

	var period models.RankingPeriod
	switch rankType {
	case "daily":
		period = models.RankingDaily
	case "weekly":
		period = models.RankingWeekly
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "type 参数无效，请用 daily 或 weekly"})
		return
	}

	startStr := c.Query("start")
	endStr := c.Query("end")

	var startPtr, endPtr *time.Time
	if startStr != "" || endStr != "" {
		if startStr == "" || endStr == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "start/end 必须同时传入"})
			return
		}

		tz := loadTimezone()
		startDate, err := time.ParseInLocation("2006-01-02", startStr, tz)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "start 格式无效，请用 YYYY-MM-DD"})
			return
		}
		endDate, err := time.ParseInLocation("2006-01-02", endStr, tz)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "end 格式无效，请用 YYYY-MM-DD"})
			return
		}

		startTime := time.Date(startDate.Year(), startDate.Month(), startDate.Day(), 0, 0, 0, 0, tz)
		endTime := endDate.AddDate(0, 0, 1)
		startPtr = &startTime
		endPtr = &endTime
	}

	if err := h.service.GenerateRanking(c.Request.Context(), period, startPtr, endPtr); err != nil {
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("%s 排行榜生成完成", rankType),
	})
}

// PreviewRanking 预览生成排行榜（不入库、不推送）
// POST /api/v1/admin/rankings/preview?type=daily
func (h *RankingHandler) PreviewRanking(c *gin.Context) {
	rankType := c.DefaultQuery("type", "daily")

	var period models.RankingPeriod
	switch rankType {
	case "daily":
		period = models.RankingDaily
	case "weekly":
		period = models.RankingWeekly
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "type 参数无效，请用 daily 或 weekly"})
		return
	}

	result, err := h.service.PreviewRanking(c.Request.Context(), period)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, buildRankingResponse(period, result, loadTimezone()))
}

func (h *RankingHandler) GetRankingLibraryAllowlist(c *gin.Context) {
	resp, err := h.service.GetRankingLibraryAllowlist(c.Request.Context())
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func (h *RankingHandler) UpdateRankingLibraryAllowlist(c *gin.Context) {
	var req updateRankingLibraryAllowlistRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	var updatedBy *string
	if value, ok := c.Get("userID"); ok {
		if userID, ok := value.(string); ok && userID != "" {
			updatedBy = &userID
		}
	}

	resp, err := h.service.UpdateRankingLibraryAllowlist(c.Request.Context(), req.LibraryIDs, updatedBy)
	if err != nil {
		if errors.Is(err, playbackpkg.ErrRankingLibraryIDInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"data": resp})
}

func dateRangeByPeriod(tz *time.Location, period models.RankingPeriod, date time.Time) (time.Time, time.Time, error) {
	d := date.In(tz)

	switch period {
	case models.RankingDaily:
		start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, tz)
		end := start.AddDate(0, 0, 1)
		return start, end, nil
	case models.RankingWeekly:
		weekday := int(d.Weekday()) // Sunday=0
		daysSinceMonday := weekday - 1
		if weekday == 0 {
			daysSinceMonday = 6
		}
		monday := d.AddDate(0, 0, -daysSinceMonday)
		start := time.Date(monday.Year(), monday.Month(), monday.Day(), 0, 0, 0, 0, tz)
		end := start.AddDate(0, 0, 7)
		return start, end, nil
	default:
		return time.Time{}, time.Time{}, fmt.Errorf("无效的 period: %s", period)
	}
}

// GetHistoryRanking 按日期查询某一天/某一周的排行快照
// GET /api/v1/rankings/history?period=daily&date=2026-02-15
func (h *RankingHandler) GetHistoryRanking(c *gin.Context) {
	period := models.RankingPeriod(c.DefaultQuery("period", string(models.RankingDaily)))
	dateStr := c.Query("date")
	if dateStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 date 参数"})
		return
	}

	if period != models.RankingDaily && period != models.RankingWeekly {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 period 参数"})
		return
	}

	tz := loadTimezone()
	date, err := time.ParseInLocation("2006-01-02", dateStr, tz)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date 格式无效，请用 YYYY-MM-DD"})
		return
	}

	rangeStart, rangeEnd, err := dateRangeByPeriod(tz, period, date)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.service.GetHistoryRanking(period, rangeStart, rangeEnd)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	response := buildRankingResponse(period, result, tz)
	if result == nil {
		response.PeriodStart = rangeStart.Format("2006-01-02")
		if period == models.RankingWeekly {
			response.PeriodEnd = rangeStart.AddDate(0, 0, 6).Format("2006-01-02")
		} else {
			response.PeriodEnd = rangeStart.Format("2006-01-02")
		}
	}

	c.JSON(http.StatusOK, response)
}

// buildRankingResponse 将存储时间转换为业务时区展示，保留空榜的批次和日期信息。
func buildRankingResponse(period models.RankingPeriod, result *playbackpkg.RankingResult, tz *time.Location) RankingResponse {
	if result == nil {
		return RankingResponse{
			Period:   string(period),
			Movies:   []RankingItemResponse{},
			Episodes: []RankingItemResponse{},
		}
	}

	return RankingResponse{
		Period:        string(result.Period),
		BatchID:       result.BatchID,
		SnapshotAt:    formatRFC3339(result.SnapshotAt.In(tz)),
		PeriodStart:   formatDateInLocation(result.PeriodStart, tz),
		PeriodEnd:     formatDateInLocation(playbackpkg.RankingDisplayEnd(result.PeriodStart, result.PeriodEnd, tz), tz),
		CutoffAt:      formatClockInLocation(result.SnapshotAt, tz),
		TotalDuration: result.TotalDuration,
		Movies:        buildRankingItemsResponse(result.Movies),
		Episodes:      buildRankingItemsResponse(result.Episodes),
	}
}

func buildRankingItemsResponse(items []playbackpkg.RankingResultItem) []RankingItemResponse {
	out := make([]RankingItemResponse, 0, len(items))
	for _, item := range items {
		out = append(out, RankingItemResponse{
			Rank:      item.Rank,
			ItemKey:   item.ItemKey,
			ItemName:  item.ItemName,
			PlayCount: item.PlayCount,
			Duration:  item.Duration,
		})
	}
	return out
}

func formatRFC3339(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Format(time.RFC3339)
}

func formatDateInLocation(value time.Time, tz *time.Location) string {
	if value.IsZero() {
		return ""
	}
	return value.In(tz).Format("2006-01-02")
}

func formatClockInLocation(value time.Time, tz *time.Location) string {
	if value.IsZero() {
		return ""
	}
	return value.In(tz).Format("15:04")
}
