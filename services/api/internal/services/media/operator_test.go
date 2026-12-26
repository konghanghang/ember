package media

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestOperatorQualityCacheOnly(t *testing.T) {
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	prev := db.DB
	defer func() { db.DB = prev }()
	db.DB, err = gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := permission.WithOperator(context.Background(), "u", "")
	svc := &MediaQualityService{}
	if _, err := svc.GetGroupLowQualityDetails(ctx, "lib", "item", true); !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatalf("force: %v", err)
	}
	mock.ExpectQuery("SELECT .*media_quality_caches").WillReturnRows(sqlmock.NewRows([]string{"statistics"}))
	if _, err := svc.GetLibraryQuality(ctx, "lib", false); !errors.Is(err, ErrMediaQualityUnavailable) {
		t.Fatalf("cache miss: %v", err)
	}
	mock.ExpectQuery("SELECT .*media_quality_caches").WillReturnRows(sqlmock.NewRows([]string{"statistics"}).AddRow(`{"lowQualityTotal":5,"failedLibraries":[{"error":"private"}]}`))
	report, err := svc.GetLibraryQuality(ctx, "lib", false)
	if err != nil || report.LowQualityTotal != 5 || report.FailedLibraries[0].Error == "private" {
		t.Fatalf("cache hit: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
