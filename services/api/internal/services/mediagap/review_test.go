package mediagap

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/models"
)

// TestGapCategoryQueries 分类统计独立于分类筛选，兼容旧工单与混合状态。
func TestGapCategoryQueries(t *testing.T) {
	for _, grouped := range []bool{true, false} {
		mock := newGapSQLMock(t)
		mock.ExpectQuery(`SELECT status, category, count\(\*\) AS total FROM "media_gaps" GROUP BY status, category`).WillReturnRows(
			sqlmock.NewRows([]string{"status", "category", "total"}).
				AddRow("REQUESTED", "", 2).
				AddRow("MISSING", "TAIL", 1).
				AddRow("SEARCHED", "MIDDLE", 1).
				AddRow("REQUESTED", "NUMBERING", 1).
				AddRow("IGNORED", "MIDDLE", 2))
		rows := sqlmock.NewRows([]string{"id", "tmdb_id", "series_name", "season", "episode", "status", "category"}).
			AddRow("1", "1", "A", 1, 2, "MISSING", "TAIL").
			AddRow("2", "2", "B", 1, 4, "SEARCHED", "MIDDLE").
			AddRow("3", "2", "B", 1, 6, "REQUESTED", "").
			AddRow("4", "2", "B", 1, 7, "REQUESTED", "")
		statement := `SELECT \* FROM "media_gaps" WHERE status IN .* AND category IN .* ORDER BY`
		if !grouped {
			statement += ` CASE WHEN category = 'MIDDLE' AND status NOT IN \('IGNORED', 'INGESTED'\) THEN 0 ELSE 1 END`
		}
		query := mock.ExpectQuery(statement)
		var counts map[string]int64
		if grouped {
			query.WithArgs("MISSING", "SEARCHED", "REQUESTED", "DISPATCH_FAILED", "MIDDLE", "TAIL", "").WillReturnRows(rows)
			got, err := (&Service{}).ListGroupedMediaGaps(context.Background(), GroupedListQuery{Category: "ACTIONABLE", Sort: "priority", Status: "ALL", PageSize: 1})
			if err != nil || got.Total != 2 || got.ItemTotal != 4 || len(got.Data) != 1 || got.Data[0].TmdbID != "2" || len(got.Data[0].Seasons[0].Gaps) != 3 {
				t.Fatalf("grouped=%+v err=%v", got, err)
			}
			counts = got.CategoryCounts
		} else {
			query.WithArgs("MISSING", "SEARCHED", "REQUESTED", "DISPATCH_FAILED", "MIDDLE", "TAIL", "", 20).WillReturnRows(rows)
			got, err := (&Service{}).ListMediaGaps(context.Background(), ListQuery{Category: "ACTIONABLE", Sort: "priority", Status: "ALL"})
			if err != nil || got.Total != 4 || len(got.Data) != 4 {
				t.Fatalf("detail=%+v err=%v", got, err)
			}
			counts = got.CategoryCounts
		}
		if counts["ACTIONABLE"] != 4 || counts["UNKNOWN"] != 2 || counts["MIDDLE"] != 1 || counts["NUMBERING"] != 1 {
			t.Fatalf("counts=%v", counts)
		}
	}
}

// TestReviewGapLocksClassification 只变更本季同类开放工单，锁后版本变化必须回滚。
func TestReviewGapLocksClassification(t *testing.T) {
	for _, scenario := range []string{"RESTORE", "CONFIRM", "stale", "partial"} {
		t.Run(scenario, func(t *testing.T) {
			decision := scenario
			mock := newGapSQLMock(t)
			now := time.Now()
			defer swapLoadGapByIDFunc(models.MediaGap{ID: "a", TmdbID: "7", Season: 2, Status: "REQUESTED", Category: "NUMBERING", UpdatedAt: now})()
			mock.ExpectBegin()
			lockedAt := now
			if decision == "stale" {
				lockedAt = now.Add(time.Minute)
			}
			mock.ExpectQuery(`SELECT .* FROM "media_gaps" WHERE tmdb_id = .* AND season = .* AND category = .* AND status IN .* ORDER BY id ASC FOR UPDATE`).WithArgs("7", 2, "NUMBERING", "MISSING", "SEARCHED", "REQUESTED", "DISPATCH_FAILED").WillReturnRows(sqlmock.NewRows([]string{"id", "updated_at"}).
				AddRow("a", lockedAt).
				AddRow("b", now))
			if decision != "stale" {
				update := `UPDATE "media_gaps" SET "review_decision"=.*,"updated_at"=.* WHERE id IN`
				if decision == "RESTORE" {
					update = `UPDATE "media_gaps" SET "category"=CASE WHEN .*,"category_reason"=.*,"review_decision"=.*,"updated_at"=.* WHERE id IN`
				}
				n := int64(2)
				if decision == "partial" {
					n = 1
				}
				write := mock.ExpectExec(update)
				if decision == "RESTORE" {
					write.WithArgs("MIDDLE", "TAIL", "", "RESTORE", sqlmock.AnyArg(), "a", "b")
				} else {
					write.WithArgs("CONFIRM", sqlmock.AnyArg(), "a", "b")
				}
				write.WillReturnResult(sqlmock.NewResult(0, n))
			}
			wantConflict := decision == "stale" || decision == "partial"
			if wantConflict {
				mock.ExpectRollback()
				decision = "CONFIRM"
			} else {
				mock.ExpectCommit()
			}
			n, err := (&Service{}).ReviewGap(context.Background(), "a", decision, now)
			if wantConflict && (!errors.Is(err, ErrMediaGapStateConflict) || n != 0) || !wantConflict && (err != nil || n != 2) {
				t.Fatalf("n=%d err=%v", n, err)
			}
		})
	}
}

// TestGapCategorySelection 单类筛选不改变全量分类统计，旧数据按空值查询。
func TestGapCategorySelection(t *testing.T) {
	for _, category := range []string{"UNKNOWN", "COMPILATION", "invalid"} {
		t.Run(category, func(t *testing.T) {
			mock := newGapSQLMock(t)
			if category != "invalid" {
				stored := category
				if stored == "UNKNOWN" {
					stored = ""
				}
				mock.ExpectQuery(`SELECT status, category, count.* WHERE status = .* GROUP BY`).WithArgs("SEARCHED").WillReturnRows(sqlmock.NewRows([]string{"status", "category", "total"}).AddRow("SEARCHED", stored, 1).AddRow("SEARCHED", "TAIL", 2))
				mock.ExpectQuery(`SELECT \* FROM "media_gaps" WHERE status = .* AND status IN .* AND category = .* ORDER BY`).WithArgs("SEARCHED", "MISSING", "SEARCHED", "REQUESTED", "DISPATCH_FAILED", stored, 20).WillReturnRows(sqlmock.NewRows([]string{"id", "category", "status"}).AddRow("a", stored, "SEARCHED"))
			}
			got, err := (&Service{}).ListMediaGaps(context.Background(), ListQuery{Status: "SEARCHED", Category: category})
			if category == "invalid" {
				if !errors.Is(err, ErrInvalidGapCategory) {
					t.Fatalf("err=%v", err)
				}
			} else if err != nil || got.Total != 1 || got.CategoryCounts[category] != 1 || got.CategoryCounts["TAIL"] != 2 {
				t.Fatalf("result=%+v err=%v", got, err)
			}
		})
	}
}

// TestReviewGapRejectsUnrelatedWork 已收口、普通缺集和失联工单都不能确认异常。
func TestReviewGapRejectsUnrelatedWork(t *testing.T) {
	for _, gap := range []models.MediaGap{
		{TmdbID: "7", Category: "COMPILATION", Status: "IGNORED"},
		{TmdbID: "7", Category: "TAIL", Status: "MISSING"},
		{TmdbID: "7", Category: "REVIEW", Status: "MISSING"},
	} {
		restore := swapLoadGapByIDFunc(gap)
		_, err := (&Service{}).ReviewGap(context.Background(), "a", "CONFIRM", time.Now())
		restore()
		if !errors.Is(err, ErrMediaGapStateConflict) {
			t.Fatalf("gap=%+v err=%v", gap, err)
		}
	}
}

// TestPriorityOpensMiddleSeason 聚合页展开首季首条时应直接展示中间断集。
func TestPriorityOpensMiddleSeason(t *testing.T) {
	items := []models.MediaGap{
		{TmdbID: "1", Season: 1, Episode: 4, Category: "TAIL", Status: "MISSING"},
		{TmdbID: "1", Season: 2, Episode: 1, Category: "MIDDLE", Status: "INGESTED"},
		{TmdbID: "1", Season: 3, Episode: 7, Category: "TAIL", Status: "MISSING"},
		{TmdbID: "1", Season: 3, Episode: 3, Category: "MIDDLE", Status: "REQUESTED"},
	}
	grouped, _ := buildGroupedSeries(items, "priority")
	g := grouped[0]
	if g.Gaps[0].Episode != 3 || g.Seasons[0].Season != 3 || g.Seasons[0].Gaps[0].Episode != 3 {
		t.Fatalf("priority failed")
	}
	grouped, _ = buildGroupedSeries(items, "missing")
	if grouped[0].Seasons[0].Season != 1 || grouped[0].Gaps[0].Episode != 4 {
		t.Fatalf("legacy order changed")
	}
}
