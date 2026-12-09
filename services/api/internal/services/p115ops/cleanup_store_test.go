package p115ops

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	dbpkg "github.com/konghang/ember/backend/internal/db"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// useMockGlobalDB 临时替换全局数据库为 sqlmock，测试结束后恢复。
func useMockGlobalDB(t *testing.T) sqlmock.Sqlmock {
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
	previous := dbpkg.DB
	dbpkg.DB = database
	t.Cleanup(func() { dbpkg.DB = previous })
	return mock
}

const cleanableWhere = `WHERE \(?playback_account_id = \$1 AND target_parent_id = \$2 AND status = \$3 AND cleaned_at IS NULL AND target_file_id IS NOT NULL\)?`

func TestGormCleanupStoreUsageOnlyCountsCleanableTasks(t *testing.T) {
	mock := useMockGlobalDB(t)
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(size\), 0\) FROM "playback_transfer_tasks" `+cleanableWhere).
		WithArgs("pb", "900", "succeeded").
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(int64(5) << 30))

	total, err := gormCleanupStore{}.TransferUsage(context.Background(), "pb", "900")
	if err != nil || total != int64(5)<<30 {
		t.Fatalf("total=%d err=%v", total, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormCleanupStoreCandidatesOrderOldestFirstAndExcludeRecent(t *testing.T) {
	mock := useMockGlobalDB(t)
	cutoff := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
	fileID := "file-1"
	mock.ExpectQuery(`SELECT \* FROM "playback_transfer_tasks" `+cleanableWhere+
		` AND COALESCE\(last_accessed_at, completed_at, started_at\) < \$4 ORDER BY COALESCE\(last_accessed_at, completed_at, started_at\) ASC, id ASC LIMIT \$5`).
		WithArgs("pb", "900", "succeeded", cutoff, 500).
		WillReturnRows(sqlmock.NewRows([]string{"id", "sha1", "size", "target_file_id", "target_parent_id"}).
			AddRow("task-1", "sha", int64(10), fileID, "900"))

	got, err := gormCleanupStore{}.Candidates(context.Background(), "pb", "900", cutoff, 500)
	if err != nil || len(got) != 1 || got[0] != (CleanupCandidate{TaskID: "task-1", SHA1: "sha", Size: 10, TargetFileID: fileID, TargetParentID: "900"}) {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormCleanupStoreListsOnlyActiveEnabledPlaybackWithCapacity(t *testing.T) {
	mock := useMockGlobalDB(t)
	mock.ExpectQuery(`SELECT id, cleanup_capacity_gb FROM "p115_accounts" WHERE role = \$1 AND enabled = \$2 AND status = \$3 AND cleanup_capacity_gb IS NOT NULL ORDER BY id ASC`).
		WithArgs("playback", true, "active").
		WillReturnRows(sqlmock.NewRows([]string{"id", "cleanup_capacity_gb"}).AddRow("pb", 300))

	refs, err := gormCleanupStore{}.ListCleanupAccounts(context.Background())
	if err != nil || len(refs) != 1 || refs[0] != (CleanupAccountRef{AccountID: "pb", CapacityGB: 300}) {
		t.Fatalf("refs=%+v err=%v", refs, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormCleanupStoreMarkCleanedIsConditional(t *testing.T) {
	mock := useMockGlobalDB(t)
	at := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	mock.ExpectExec(`UPDATE "playback_transfer_tasks" SET "cleaned_at"=\$1,"updated_at"=\$2 WHERE id = \$3 AND cleaned_at IS NULL`).
		WithArgs(at, at, "task-1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := (gormCleanupStore{}).MarkCleaned(context.Background(), "task-1", at); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
