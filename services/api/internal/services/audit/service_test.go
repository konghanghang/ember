package audit

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// 匿名群管的共享身份不能被映射为个人账号，普通 Bot 操作仍按绑定解析。
func TestResolveAnonymousGroupAdmin(t *testing.T) {
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	store, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT .* FROM .*users").WithArgs(int64(123456789), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "username", "role", "is_operator"}).AddRow("user1", "op", "user", true))
	ctx := Begin(context.Background(), "bot", "telegram.ban", "telegram", "")
	Bot(ctx, 1087968824)
	if e := Entry(ctx); !resolveActor(store, e) || e.OperatorName != "群匿名管理员" || e.OperatorRole != "telegram" || e.OperatorID != "tg:108***824" {
		t.Fatal("匿名群管审计身份不正确")
	}
	ctx = Begin(context.Background(), "bot", "telegram.ban", "telegram", "")
	Bot(ctx, 123456789)
	if e := Entry(ctx); !resolveActor(store, e) || e.OperatorName != "op" || e.OperatorRole != "operator" || e.OperatorID != "user1" {
		t.Fatal("运营审计身份不正确")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAuditFiltersAndChange(t *testing.T) {
	loc := time.FixedZone("test", 8*3600)
	f := Filter{From: "2026-12-26", To: "2026-12-26"}
	start, end, err := f.bounds(loc)
	if err != nil || start.Hour() != 0 || end.Sub(start) != 24*time.Hour || end.Day() != 27 {
		t.Fatal(start, end, err)
	}
	f.To = "bad"
	if _, _, err = f.bounds(loc); err == nil {
		t.Fatal("invalid date")
	}
	ctx := Begin(context.Background(), "web", "user.toggle", "user", "id")
	Change(ctx, "test", true, false)
	if e := Entry(ctx); e.Reason != "test" || e.BeforeData["value"] == e.AfterData["value"] {
		t.Fatal(e)
	}
}
