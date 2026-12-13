package tvcalendar

import (
	"context"
	"sync"
	"time"

	"github.com/konghang/ember/backend/internal/async"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

// correctionDebouncer 进程内 channel + ticker 按 seriesId 去重 buffer
// 30s 窗口内同 seriesId 只触发一次持久化写入
type correctionDebouncer struct {
	ch       chan readyCorrection
	mu       sync.Mutex
	pending  map[string]readyCorrection
	interval time.Duration
}

var defaultDebouncer = newCorrectionDebouncer(30 * time.Second)

func newCorrectionDebouncer(interval time.Duration) *correctionDebouncer {
	d := &correctionDebouncer{
		ch:       make(chan readyCorrection, 200),
		pending:  make(map[string]readyCorrection),
		interval: interval,
	}
	async.SafeGoCtx(logging.WithNewTraceID(context.Background()), "tv_calendar.correction.flush", d.run)
	return d
}

func buildReadyCorrectionKey(c readyCorrection) string {
	return c.TmdbID + ":" + buildEpisodeKey(c.Season, c.Episode)
}

func (d *correctionDebouncer) Push(correction readyCorrection) {
	select {
	case d.ch <- correction:
	default:
		// channel 满时直接丢弃（写操作低频，不阻塞 GET 响应）
	}
}

func (d *correctionDebouncer) run(ctx context.Context) {
	ticker := time.NewTicker(d.interval)
	defer ticker.Stop()
	for {
		select {
		case correction := <-d.ch:
			d.mu.Lock()
			d.pending[buildReadyCorrectionKey(correction)] = correction
			d.mu.Unlock()
		case <-ticker.C:
			d.flush(ctx)
		case <-ctx.Done():
			return
		}
	}
}

func (d *correctionDebouncer) flush(workerCtx context.Context) {
	d.mu.Lock()
	corrections := make([]readyCorrection, 0, len(d.pending))
	seriesIDs := make(map[string]struct{}, len(d.pending))
	for _, correction := range d.pending {
		corrections = append(corrections, correction)
		if correction.SeriesID != "" {
			seriesIDs[correction.SeriesID] = struct{}{}
		}
	}
	d.pending = make(map[string]readyCorrection)
	d.mu.Unlock()

	if len(corrections) == 0 {
		return
	}

	// 多个请求合并为一批校正，按非空批次独立追踪。
	ctx := logging.WithNewTraceID(workerCtx)
	// 批次异常关联常驻任务的堆栈，继续由外层 SafeGoCtx 捕获。
	defer func() {
		if recovered := recover(); recovered != nil {
			logging.InfoCtx(ctx, "[TVCalendar] correctionDebouncer flush panic workerTraceId=%s", logging.TraceID(workerCtx))
			panic(recovered)
		}
	}()
	now := time.Now().UTC()
	updatedItems := int64(0)
	for _, correction := range corrections {
		updates := map[string]interface{}{
			"status":       models.TVCalendarStatusReady,
			"last_checked": now,
		}
		if correction.EmbyItemID != "" {
			updates["emby_item_id"] = correction.EmbyItemID
		}
		if correction.SeriesID != "" {
			updates["series_id"] = correction.SeriesID
		}
		result := db.DB.WithContext(ctx).
			Model(&models.TVCalendarItem{}).
			Where(`"tmdb_id" = ? AND season = ? AND episode = ?`, correction.TmdbID, correction.Season, correction.Episode).
			Updates(updates)
		if result.Error != nil {
			logging.InfoCtx(ctx, "[TVCalendar] correctionDebouncer item flush 失败 tmdbId=%s season=%d episode=%d err=%v",
				correction.TmdbID, correction.Season, correction.Episode, result.Error)
			continue
		}
		updatedItems += result.RowsAffected
	}

	if len(seriesIDs) == 0 {
		logging.InfoCtx(ctx, "[TVCalendar] correctionDebouncer flush：更新 %d 条 tv_calendar_items，无需回写 source marker", updatedItems)
		return
	}

	ids := make([]string, 0, len(seriesIDs))
	for seriesID := range seriesIDs {
		ids = append(ids, seriesID)
	}

	result := db.DB.WithContext(ctx).Exec(
		`UPDATE tv_calendar_sources SET "last_correction_at" = now() WHERE "series_id" = ANY(?)`, ids)
	if result.Error != nil {
		logging.InfoCtx(ctx, "[TVCalendar] correctionDebouncer source flush 失败（%d 个 seriesId）：%v", len(ids), result.Error)
	} else {
		logging.InfoCtx(ctx, "[TVCalendar] correctionDebouncer flush：更新 %d 条 tv_calendar_items，回写 %d 个 seriesId 的 lastCorrectionAt", updatedItems, result.RowsAffected)
	}
}
