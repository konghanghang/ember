package redemption

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/db"
)

func TestOperatorRedemptionsExactUserAndMaskedCode(t *testing.T) {
	database, mock, cleanup := newRedemptionSQLMockDB(t)
	defer cleanup()
	db.DB = database
	service := &RedemptionService{}
	for _, req := range []GetAllRedemptionsRequest{{Operator: true, Username: " "}, {Operator: true, Code: "test", UserID: "u"}} {
		if _, err := service.GetAllRedemptions(&req); !errors.Is(err, ErrOperatorRedemptionScope) {
			t.Fatalf("scope: %v", err)
		}
	}
	mock.ExpectQuery("SELECT count.*LOWER\\(u.username\\) = LOWER").WithArgs("a_b").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT .*LOWER\\(u.username\\) = LOWER").WithArgs("a_b", 10).WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "code", "username"}).AddRow("id", "u", "fixture", "a_b"))
	result, err := service.GetAllRedemptions(&GetAllRedemptionsRequest{Operator: true, Username: "a_b"})
	if err != nil || len(result.Data) != 1 || result.Data[0].Code != "***" {
		t.Fatalf("masked result: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
