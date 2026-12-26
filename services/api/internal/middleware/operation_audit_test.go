package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/services/audit"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestOperationAuditBoundaries(t *testing.T) {
	conn, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	previous := db.DB
	defer func() { db.DB = previous }()
	db.DB, err = gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		source, method, path, result string
		status                       int
		actor                        bool
	}{
		{"web", "GET", "admin/users", "", 200, true},
		{"web", "GET", "admin/configs", "denied", 403, true},
		{"api_key", "PUT", "admin/users/:id/extend", "failed", 400, true},
		{"bot", "POST", "internal/telegram/group-verify/resolve", "", 200, false},
		{"bot", "POST", "internal/telegram/group-verify/resolve", "success", 200, true},
	} {
		r := gin.New()
		source := "web"
		if tt.source == "bot" {
			source = "bot"
		}
		r.Use(func(c *gin.Context) {
			c.Set("authType", tt.source)
			c.Set("principal", AuthPrincipal{UserID: "actor", Role: "admin", IsActive: true})
		}, OperationAudit(source))
		path := "/api/v1/" + tt.path
		r.Handle(tt.method, path, func(c *gin.Context) {
			if source == "bot" && tt.actor {
				audit.Bot(c.Request.Context(), 100)
			}
			c.Status(tt.status)
		})
		if tt.source == "bot" && tt.actor {
			mock.ExpectQuery("SELECT .*users").WillReturnRows(sqlmock.NewRows([]string{"id", "role", "is_operator"}).AddRow("actor", "user", true))
		}
		if tt.result != "" {
			any := sqlmock.AnyArg()
			mock.ExpectBegin()
			mock.ExpectQuery("INSERT INTO .*admin_operation_logs").WithArgs("actor", any, any, tt.source, any, any, any, any, any, any, any, any, any, tt.result, any, any, any).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
			mock.ExpectCommit()
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tt.method, path, nil))
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(tt.path, err)
		}
	}
}
