package p115ops

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newMockTransferTaskService 用 sqlmock 构造查询服务，固定业务时区为 Asia/Shanghai。
func newMockTransferTaskService(t *testing.T) (*TransferTaskService, sqlmock.Sqlmock) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: raw}), &gorm.Config{
		DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	service := &TransferTaskService{
		database: func(ctx context.Context) *gorm.DB { return database.WithContext(ctx) },
		location: func() *time.Location { return location },
	}
	return service, mock
}

func taskColumns() []string {
	return []string{"id", "source_account_id", "playback_account_id", "sha1", "size", "file_name", "target_parent_id",
		"status", "target_file_id", "target_pick_code", "attempt_count", "last_error_code", "last_error_message",
		"started_at", "completed_at", "last_accessed_at", "created_at", "updated_at"}
}

func TestListTransferTasksAppliesFiltersPaginationAndAliases(t *testing.T) {
	service, mock := newMockTransferTaskService(t)
	started := time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)
	code := "rapid_upload_failed"

	// 2026-12-01 ~ 2026-12-08（上海时区）应转换为 UTC 半开区间 [11-30 16:00, 12-08 16:00)
	startUTC := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	endUTC := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
	mock.ExpectQuery(`SELECT count\(\*\) FROM "playback_transfer_tasks" WHERE status = \$1 AND playback_account_id = \$2 AND source_account_id = \$3 AND started_at >= \$4 AND started_at < \$5`).
		WithArgs("failed", "pb-1", "src-1", startUTC, endUTC).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(41))
	mock.ExpectQuery(`SELECT \* FROM "playback_transfer_tasks" WHERE .* ORDER BY started_at DESC, id DESC LIMIT \$6 OFFSET \$7`).
		WithArgs("failed", "pb-1", "src-1", startUTC, endUTC, 20, 40).
		WillReturnRows(sqlmock.NewRows(taskColumns()).AddRow(
			"task-1", "src-1", "pb-1", "secret-sha1", int64(1024), "Dune.mkv", "parent-1",
			"failed", "secret-file-id", "secret-pick", 2, code, "rapid upload initialization failed",
			started, nil, nil, started, started))
	mock.ExpectQuery(`SELECT id, alias FROM "p115_accounts" WHERE id IN \(\$1,\$2\)`).
		WithArgs("src-1", "pb-1").
		WillReturnRows(sqlmock.NewRows([]string{"id", "alias"}).AddRow("src-1", "源账号").AddRow("pb-1", "播放账号"))

	resp, err := service.List(context.Background(), TransferTaskQuery{
		Status: "failed", PlaybackAccountID: "pb-1", SourceAccountID: "src-1",
		StartDate: "2026-12-01", EndDate: "2026-12-08", Page: 3, PageSize: 20,
	})
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if resp.Total != 41 || resp.Page != 3 || resp.PageSize != 20 || len(resp.Data) != 1 {
		t.Fatalf("unexpected pagination: %+v", resp)
	}
	item := resp.Data[0]
	if item.SourceAccountAlias != "源账号" || item.PlaybackAccountAlias != "播放账号" || item.LastErrorCode == nil || *item.LastErrorCode != code {
		t.Fatalf("unexpected item: %+v", item)
	}
	raw, _ := json.Marshal(resp)
	for _, forbidden := range []string{"secret-sha1", "secret-file-id", "secret-pick", "targetParentId"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("response leaks %q: %s", forbidden, raw)
		}
	}
}

func TestListTransferTasksDefaultsAndCapsPageSize(t *testing.T) {
	service, mock := newMockTransferTaskService(t)
	mock.ExpectQuery(`SELECT count\(\*\) FROM "playback_transfer_tasks"$`).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery(`SELECT \* FROM "playback_transfer_tasks" ORDER BY started_at DESC, id DESC LIMIT \$1`).
		WithArgs(100).
		WillReturnRows(sqlmock.NewRows(taskColumns()))

	resp, err := service.List(context.Background(), TransferTaskQuery{PageSize: 500})
	if err != nil {
		t.Fatalf("List error: %v", err)
	}
	if resp.Page != 1 || resp.PageSize != 100 || resp.Data == nil || len(resp.Data) != 0 {
		t.Fatalf("unexpected defaults: %+v", resp)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestTransferTaskQueryRejectsInvalidInput(t *testing.T) {
	service, _ := newMockTransferTaskService(t)
	cases := []TransferTaskQuery{
		{Status: "deleted"},
		{StartDate: "2026/12/01"},
		{EndDate: "2026-13-01"},
		{StartDate: "2026-12-08", EndDate: "2026-12-01"},
	}
	for _, query := range cases {
		if _, err := service.List(context.Background(), query); !errors.Is(err, ErrTransferTaskQueryInvalid) {
			t.Errorf("%+v: want ErrTransferTaskQueryInvalid, got %v", query, err)
		}
		if _, err := service.FailureSummary(context.Background(), query); !errors.Is(err, ErrTransferTaskQueryInvalid) {
			t.Errorf("summary %+v: want ErrTransferTaskQueryInvalid, got %v", query, err)
		}
	}
}

func TestFailureSummaryGroupsFailedTasksByCode(t *testing.T) {
	service, mock := newMockTransferTaskService(t)
	mock.ExpectQuery(`SELECT COALESCE\(last_error_code, 'unknown'\) AS code, count\(\*\) AS count FROM "playback_transfer_tasks" WHERE status = \$1 AND playback_account_id = \$2 GROUP BY COALESCE\(last_error_code, 'unknown'\) ORDER BY count DESC, code ASC`).
		WithArgs("failed", "pb-1").
		WillReturnRows(sqlmock.NewRows([]string{"code", "count"}).AddRow("rapid_upload_failed", 5).AddRow("unknown", 1))

	got, err := service.FailureSummary(context.Background(), TransferTaskQuery{Status: "succeeded", PlaybackAccountID: "pb-1"})
	if err != nil {
		t.Fatalf("FailureSummary error: %v", err)
	}
	if len(got) != 2 || got[0].Code != "rapid_upload_failed" || got[0].Count != 5 || got[1].Code != "unknown" {
		t.Fatalf("unexpected summary: %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestListTransferTasksMapsDatabaseError(t *testing.T) {
	service, mock := newMockTransferTaskService(t)
	mock.ExpectQuery(`SELECT count\(\*\)`).WillReturnError(errors.New("connection reset"))

	if _, err := service.List(context.Background(), TransferTaskQuery{}); !errors.Is(err, ErrTransferTaskStoreUnavailable) {
		t.Fatalf("want ErrTransferTaskStoreUnavailable, got %v", err)
	}
}
