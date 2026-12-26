package user

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/permission"
)

func TestOperatorViewMasksWithoutMutatingUser(t *testing.T) {
	id := int64(12345678)
	u := UserView{User: models.User{ID: "member", Role: "admin", Email: "operator@example.org", TelegramID: &id, PasswordResetRequired: true, EmbyID: "external-id"}}
	b, err := json.Marshal(u.OperatorView())
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"operator@example.org", "12345678", "external-id", "passwordResetRequired"} {
		if strings.Contains(string(b), raw) {
			t.Fatal("operator response contains private fields")
		}
	}
	if !strings.Contains(string(b), "telegramIdMasked") || u.TelegramID == nil || u.Email != "operator@example.org" {
		t.Fatal("missing mask or modified source")
	}
}

func TestSetOperatorRejectsAdmin(t *testing.T) {
	database, mock, cleanup := newUserSQLMockDB(t)
	defer cleanup()
	db.DB = database
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT .*users.*FOR UPDATE`).WithArgs("owner", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "role"}).AddRow("owner", "admin"))
	mock.ExpectRollback()
	if err := (&UserService{}).SetOperator(context.Background(), "owner", true); !errors.Is(err, permission.ErrProtectedTarget) {
		t.Fatalf("unexpected error %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOperatorAppointmentCommitsWithAudit(t *testing.T) {
	for _, tc := range []struct {
		name                string
		before, after, fail bool
	}{
		{"appoint", false, true, false}, {"repeat", true, true, false}, {"revoke", true, false, false}, {"audit rollback", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, cleanup := newUserSQLMockDB(t)
			defer cleanup()
			db.DB = database
			mock.ExpectBegin()
			mock.ExpectQuery(`SELECT .*users.*FOR UPDATE`).WithArgs("member", 1).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "is_operator"}).AddRow("member", "user", tc.before))
			if tc.before != tc.after {
				mock.ExpectExec(`UPDATE "users" SET "is_operator"=\$1 WHERE "id" = \$2`).WithArgs(tc.after, "member").WillReturnResult(sqlmock.NewResult(0, 1))
			}
			insert := mock.ExpectQuery(`INSERT INTO "admin_operation_logs"`)
			if tc.fail {
				insert.WillReturnError(errors.New("audit unavailable"))
				mock.ExpectRollback()
			} else {
				insert.WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
				mock.ExpectCommit()
			}
			ctx := audit.Begin(context.Background(), "web", "user.operator", "users", "member")
			err := (&UserService{}).SetOperator(ctx, "member", tc.after)
			if (err != nil) != tc.fail {
				t.Fatalf("SetOperator: %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
			if e := audit.Entry(ctx); e.BeforeData["value"] != tc.before || e.AfterData["value"] != tc.after {
				t.Fatal("wrong audit state")
			}
		})
	}
}

func TestOperatorCannotToggleProtectedTarget(t *testing.T) {
	for _, target := range []models.User{{ID: "other", Role: "user", IsOperator: true}, {ID: "owner", Role: "admin"}, {ID: "actor", Role: "user"}} {
		database, mock, cleanup := newUserSQLMockDB(t)
		db.DB = database
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT .*users.*FOR UPDATE`).WithArgs(target.ID, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "role", "is_operator"}).AddRow(target.ID, target.Role, target.IsOperator))
		mock.ExpectRollback()
		ctx := permission.WithOperator(context.Background(), "actor", "reason")
		_, err := (&UserService{}).ToggleUserStatusWithContext(ctx, target.ID, "actor")
		if !errors.Is(err, permission.ErrProtectedTarget) {
			t.Fatalf("unexpected error %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
		cleanup()
	}
}
