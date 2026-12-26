package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
	subscriptionpkg "github.com/konghang/ember/backend/internal/services/subscription"
	userpkg "github.com/konghang/ember/backend/internal/services/user"
)

func (s stubAdminConfig) ResolveString(key string) (string, string, error) { return s[key], "", nil }

func TestInternalOperatorRevocationAndIndependentApproval(t *testing.T) {
	actor := "user_1"
	cfg := stubAdminConfig{"TELEGRAM_ADMIN_CHAT_ID": "100"}
	h := &InternalAdminHandler{config: cfg, lookupOperator: func(ctx context.Context, id int64) (string, error) {
		if id == 22 {
			return actor, nil
		}
		return "", nil
	}, user: &stubAdminUser{listResp: &userpkg.GetUsersResponse{Data: []userpkg.UserView{{User: models.User{Email: "test@example.com", Role: "admin"}}}}}, policy: &stubAdminPolicy{}}
	r := gin.New()
	r.GET("/permissions", h.GetPermissions)
	r.POST("/search", h.SearchUsers)
	r.PUT("/access/:id", h.UpdateUserEmbyAccess)
	r.PUT("/approve", h.RequireApproval, func(c *gin.Context) { id, _ := permission.Operator(c.Request.Context()); c.String(200, id) })
	r.POST("/complete", h.RequireApproval, func(c *gin.Context) {
		var body pendingRejectCompleteRequest
		if c.ShouldBindBodyWithJSON(&body) != nil {
			c.Status(400)
			return
		}
		c.String(200, body.Reason)
	})
	check := func(method, path, body string, status int, part string) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != status || !strings.Contains(w.Body.String(), part) {
			t.Fatalf("%s %d %s", path, w.Code, w.Body.String())
		}
	}
	check(http.MethodGet, "/permissions?adminTelegramId=22", "", 200, "subscription.approve")
	check(http.MethodPost, "/search", `{"adminTelegramId":22,"keyword":"test"}`, 200, "t***@example.com")
	check(http.MethodPut, "/access/u_2", `{"adminTelegramId":22,"disabled":true}`, 400, "原因")
	check(http.MethodPut, "/approve?adminTelegramId=22", "", 200, "user_1")
	body := `{"pendingRequestId":"p","chatId":22,"adminUserId":"22","reason":"reason"}`
	check(http.MethodPost, "/complete", body, 200, "reason")
	actor = ""
	check(http.MethodPost, "/complete", body, 403, "")
	check(http.MethodPut, "/approve?adminTelegramId=22", "", 403, "")
	check(http.MethodPut, "/approve", "", 403, "")
	cfg["telegram_approval_admin_ids"] = "22"
	check(http.MethodPut, "/approve?adminTelegramId=22", "", 200, "")
	check(http.MethodPost, "/search", `{"adminTelegramId":22,"keyword":"test"}`, 403, "")
}

func TestOperatorSubscriptionResponseRedactsPrivateFields(t *testing.T) {
	h := SubscriptionHandler{service: &stubSubscriptionService{getAllFn: func(*models.SubscriptionStatus, int, int) (*subscriptionpkg.GetAllSubscriptionsResponse, error) {
		var item subscriptionpkg.SubscriptionWithUser
		item.User.Email = "test@example.com"
		item.UserID = "user_1"
		reason := "private"
		item.MpError = &reason
		return &subscriptionpkg.GetAllSubscriptionsResponse{Data: []subscriptionpkg.SubscriptionWithUser{item}, Total: 1}, nil
	}}}
	ctx, w := newTestSubscriptionContext("GET", "/admin/subscriptions", nil)
	ctx.Set("principal", middleware.AuthPrincipal{Role: "user", UserID: "operator", IsOperator: true, IsActive: true})
	h.GetAllSubscriptions(ctx)
	raw := w.Body.String()
	if w.Code != 200 || strings.Contains(raw, "private") || !strings.Contains(raw, "t***@example.com") || !strings.Contains(raw, "user_1") {
		t.Fatal(raw)
	}
}
