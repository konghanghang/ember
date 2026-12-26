package device

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestOperatorDeviceLogoutProtectsMixedOrPromotedOwner(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	prev := db.DB
	defer func() { db.DB = prev }()
	db.DB, err = gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	svc := &DeviceService{
		getEmbyDevicesFn: func() ([]embyint.EmbyDevice, error) {
			return []embyint.EmbyDevice{{ID: "shared", LastUserID: "owner"}}, nil
		},
		getEmbySessionsFn: func() ([]embyint.EmbySession, error) {
			return []embyint.EmbySession{{DeviceID: "shared", UserID: "member"}, {DeviceID: "personal", UserID: "member"}}, nil
		},
		listClientBlacklists: func() ([]models.ClientBlacklist, error) { return nil, nil },
		listUsersByEmbyIDs: func([]string) ([]models.User, error) {
			return []models.User{{ID: "local", Role: "user", EmbyID: "member"}}, nil
		},
		logoutDeviceFn: func(string) error { t.Fatal("unexpected device logout"); return nil },
	}
	ctx := permission.WithOperator(context.Background(), "op", "")
	if err := svc.LogoutDeviceWithContext(ctx, "shared", "op"); !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatalf("ambiguous owner: %v", err)
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*users.*FOR UPDATE`).WithArgs("local", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "is_operator"}).AddRow("local", "user", true))
	mock.ExpectRollback()
	if err := svc.LogoutDeviceWithContext(ctx, "personal", "op"); !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatalf("promoted owner: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
