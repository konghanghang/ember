package mediagap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalidGapCategory = errors.New("缺集分类无效")
	ErrInvalidGapReview   = errors.New("请提供有效的复核决定和工单版本")
	openGapStatuses       = []models.MediaGapStatus{models.MediaGapStatusMissing, models.MediaGapStatusSearched, models.MediaGapStatusRequested, models.MediaGapStatusDispatchFailed}
)

// filterGapCategory 按状态等条件汇总开放分类，在分页前收窄列表；未复核的老工单也计入待补。
func filterGapCategory(query *gorm.DB, status, category string) (*gorm.DB, map[string]int64, int64, error) {
	counts := map[string]int64{
		"ACTIONABLE": 0, "UNKNOWN": 0, models.GapMiddle: 0, models.GapTail: 0, models.GapCompilation: 0, models.GapNumbering: 0, models.GapReview: 0,
	}
	category = strings.ToUpper(strings.TrimSpace(category))
	if _, valid := counts[category]; category != "" && !valid {
		return nil, nil, 0, ErrInvalidGapCategory
	}

	// 独立会话避免 GROUP BY 和投影污染后续工单查询。
	var rows []struct {
		Status   models.MediaGapStatus
		Category string
		Total    int64
	}
	if err := query.Session(&gorm.Session{}).Select("status, category, count(*) AS total").Group("status, category").Find(&rows).Error; err != nil {
		return nil, nil, 0, fmt.Errorf("查询缺集分类统计失败: %w", err)
	}
	var total int64
	for _, row := range rows {
		total += row.Total
		if !slices.Contains(openGapStatuses, row.Status) {
			continue
		}
		if row.Category == "" {
			row.Category = "UNKNOWN"
		}
		counts[row.Category] += row.Total
	}
	counts["ACTIONABLE"] = counts[models.GapMiddle] + counts[models.GapTail] + counts["UNKNOWN"]
	if category == "" {
		return query, counts, total, nil
	}
	if status != "OPEN" {
		query = query.Where("status IN ?", openGapStatuses)
	}
	switch category {
	case "ACTIONABLE":
		query = query.Where("category IN ?", []string{models.GapMiddle, models.GapTail, ""})
	case "UNKNOWN":
		query = query.Where("category = ?", "")
	default:
		query = query.Where("category = ?", category)
	}
	return query, counts, counts[category], nil
}

// ReviewGap 管理员按同季同类复核，运营仅能恢复指定的单条工单。
func (s *Service) ReviewGap(ctx context.Context, id, decision string, expected time.Time) (int64, error) {
	if strings.TrimSpace(id) == "" || expected.IsZero() || (decision != "CONFIRM" && decision != "RESTORE") {
		return 0, ErrInvalidGapReview
	}
	operator, _ := permission.Operator(ctx)
	if operator != "" && decision != "RESTORE" {
		return 0, permission.ErrProtectedTarget
	}
	gap, err := loadGapByIDFunc(ctx, id)
	if err != nil {
		return 0, err
	}
	if gap.TmdbID == "" || !slices.Contains(openGapStatuses, gap.Status) || (gap.Category != models.GapCompilation && gap.Category != models.GapNumbering) {
		return 0, ErrMediaGapStateConflict
	}
	var count int64
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 按固定顺序锁定，再校验操作者看到的版本。并发核销的工单不参与更新。
		var rows []models.MediaGap
		query := tx.Select("id", "updated_at").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tmdb_id = ? AND season = ? AND category = ? AND status IN ?", gap.TmdbID, gap.Season, gap.Category, openGapStatuses)
		if operator != "" {
			query = query.Where("id = ?", gap.ID)
		}
		if err := query.Order("id ASC").Find(&rows).Error; err != nil {
			return fmt.Errorf("锁定待复核工单失败: %w", err)
		}
		ids := make([]string, 0, len(rows))
		current := false
		for _, row := range rows {
			ids = append(ids, row.ID)
			if row.ID == gap.ID {
				current = row.UpdatedAt.Equal(expected)
			}
		}
		if !current {
			return ErrMediaGapStateConflict
		}
		updates := map[string]any{"review_decision": decision}
		if decision == "RESTORE" {
			updates["category"] = gorm.Expr("CASE WHEN max_episode <= 0 THEN '' WHEN episode < max_episode THEN ? ELSE ? END", models.GapMiddle, models.GapTail)
			updates["category_reason"] = ""
		}
		result := tx.Model(&models.MediaGap{}).Where("id IN ?", ids).Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("复核缺集分类失败: %w", result.Error)
		}
		if result.RowsAffected != int64(len(ids)) {
			return ErrMediaGapStateConflict
		}
		count = result.RowsAffected
		return nil
	})
	if err != nil {
		logging.InfoCtx(ctx, "[MediaGap] 复核失败 gapId=%s decision=%s err=%v", gap.ID, decision, err)
		return 0, err
	}
	logging.InfoCtx(ctx, "[MediaGap] 复核完成 tmdbId=%s season=%d category=%s decision=%s count=%d", gap.TmdbID, gap.Season, gap.Category, decision, count)
	return count, nil
}
