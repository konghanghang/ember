package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/services/permission"
)

func TestOperatorPermissionGate(t *testing.T) {
	for _, tt := range []struct {
		role     string
		operator bool
		key      string
		want     int
	}{
		{"user", false, "user.read", 403}, {"user", true, "user.read", 204}, {"user", true, "config.update", 403}, {"admin", false, "user.read", 204}, {"unknown", true, "user.read", 403},
	} {
		r := gin.New()
		r.GET("/", func(c *gin.Context) {
			c.Set("principal", AuthPrincipal{UserID: "A", Role: tt.role, IsActive: true, IsOperator: tt.operator})
		}, RequirePermission(tt.key), func(c *gin.Context) {
			id, _ := permission.Operator(c.Request.Context())
			if (id == "A") != tt.operator {
				t.Error("wrong operator")
			}
			c.Status(204)
		})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != tt.want {
			t.Fatalf("%+v status %d", tt, w.Code)
		}
	}
}

func TestSharedAdminKeyCannotManageOperatorIdentity(t *testing.T) {
	previous := validateAdminAPIKey
	t.Cleanup(func() { validateAdminAPIKey = previous })
	validateAdminAPIKey = func(string) (bool, error) { return true, nil }
	r := gin.New()
	r.GET("/", AdminCredentialAuth(), AdminOnly(), AdminSessionOnly, func(c *gin.Context) { c.Status(200) })
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer ember_sk_test_key_with_enough_entropy_for_auth")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("shared key status=%d", w.Code)
	}
}
