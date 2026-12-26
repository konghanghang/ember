package p115account

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestUpdateCleanupCapacityOnlyWritesCapacityColumn 锁定容量上限写入不改 updated_at/config_version，
// 否则进行中的运行期健康 CAS 会因 updated_at 变化而全部失败。
func TestUpdateCleanupCapacityOnlyWritesCapacityColumn(t *testing.T) {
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
	capacity := 300
	mock.ExpectExec(`^UPDATE "p115_accounts" SET "cleanup_capacity_gb"=\$1 WHERE id = \$2 AND status <> \$3$`).
		WithArgs(capacity, "pb", "revoked").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT \* FROM "p115_accounts"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "cleanup_capacity_gb"}).AddRow("pb", capacity))

	account, err := (&gormAccountStore{db: database}).UpdateCleanupCapacity(context.Background(), "pb", "", &capacity)
	if err != nil {
		t.Fatalf("UpdateCleanupCapacity error: %v", err)
	}
	if account.CleanupCapacityGB == nil || *account.CleanupCapacityGB != capacity {
		t.Fatalf("account = %+v", account)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
