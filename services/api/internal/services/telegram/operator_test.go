package telegram

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/services/permission"
)

type approvalConfig map[string]string

func (c approvalConfig) ResolveString(key string) (string, string, error) { return c[key], "", nil }

func TestApprovalRecipientsAndOperatorRevocation(t *testing.T) {
	conn, mock, closeDB := openModerationMockDB(t)
	defer closeDB()
	old := db.DB
	db.DB = conn
	defer func() { db.DB = old }()
	cfg := approvalConfig{"TELEGRAM_ADMIN_CHAT_ID": "56"}
	if got := ConfiguredApprovers(cfg); !slices.Equal(got, []int64{56}) {
		t.Fatal(got)
	}
	cfg["telegram_approval_admin_ids"] = " 11,12,11,invalid,-1"
	mock.ExpectQuery(`SELECT .*telegram_id.* FROM "users".*is_operator.*is_active.*telegram_id`).WillReturnRows(sqlmock.NewRows([]string{"telegram_id"}).AddRow(11).AddRow(22))
	ids, err := ApprovalRecipients(context.Background(), cfg)
	if err != nil || !slices.Equal(ids, []int64{11, 12, 22}) {
		t.Fatal(ids, err)
	}
	for _, want := range []string{"operator", ""} {
		rows := sqlmock.NewRows([]string{"id"})
		if want != "" {
			rows.AddRow(want)
		}
		mock.ExpectQuery(`SELECT .*id.* FROM "users".*is_operator.*is_active.*telegram_id`).WillReturnRows(rows)
		if got, err := LookupOperator(context.Background(), 22); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOperatorRejectCannotEnqueueOwnSubscription(t *testing.T) {
	conn, mock, closeDB := openModerationMockDB(t)
	defer closeDB()
	old := db.DB
	db.DB = conn
	defer func() { db.DB = old }()
	ctx := permission.WithOperator(context.Background(), "u1", "")
	mock.ExpectQuery(`SELECT .*user_id.* FROM "subscriptions"`).WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow("u1"))
	if err := EnqueuePendingReject(ctx, 22, "22", "s1", nil, false, ""); !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type brokenConfig struct{ approvalConfig }

func (b brokenConfig) ResolveString(string) (string, string, error) {
	return "", "", errors.New("settings unavailable")
}

func TestConfigFailureDoesNotGrantFallbackApproval(t *testing.T) {
	cfg := brokenConfig{approvalConfig{"TELEGRAM_ADMIN_CHAT_ID": "56"}}
	if ids := ConfiguredApprovers(cfg); len(ids) != 0 {
		t.Fatalf("granted fallback approval on settings failure: %v", ids)
	}
}
