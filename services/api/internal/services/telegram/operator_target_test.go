package telegram

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
)

func TestOperatorUnbanChecksActualRecordOwner(t *testing.T) {
	store, mock, cleanup := openModerationMockDB(t)
	defer cleanup()
	mock.ExpectQuery(`SELECT .*telegram_group_bans`).WithArgs("ban", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "telegram_user_id", "status"}).AddRow("ban", 42, models.TelegramGroupBanStatusActive))
	mock.ExpectQuery(`SELECT .*users.*telegram_id`).WithArgs(int64(42), 1).WillReturnRows(sqlmock.NewRows([]string{"id", "role"}).AddRow("owner", "admin"))
	svc := NewGroupModerationServiceWithDeps(store, &stubModerationConfig{}, nil, nil, nil)
	_, err := svc.AdminUnbanGroupMember(permission.WithOperator(context.Background(), "operator", ""), "ban", "operator")
	if !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
