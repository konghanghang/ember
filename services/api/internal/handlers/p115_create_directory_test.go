package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/middleware"
)

type createDirectoryStub struct {
	p115UserAccountService
	p115AccountService
	owner string
	calls int
}

// 记录确认请求实际使用的身份和配置版本。
func (s *createDirectoryStub) CreatePlaybackDirectory(_ context.Context, owner, id string, version int64, path string) error {
	s.owner = owner
	s.calls++
	if id != "account" || version != 7 || path != "/Cache" {
		panic("unexpected directory input")
	}
	return nil
}

// 个人和公共入口均须明确确认，拒绝缺版本、跨账号和 API Key。
func TestP115CreateDirectory(t *testing.T) {
	const valid = `{"targetParentPath":"/Cache","accountId":"account","configVersion":7,"confirmed":true}`
	for _, tc := range []struct {
		name, body, id string
		want           int
	}{
		{"personal", valid, "", 200},
		{"admin", valid, "account", 200},
		{"api_key", valid, "account", 403},
		{"member", valid, "account", 403},
		{"other id", valid, "other", 400},
		{"unconfirmed", `{"targetParentPath":"/Cache","accountId":"account","configVersion":7,"confirmed":false}`, "", 400},
		{"no version", `{"targetParentPath":"/Cache","accountId":"account","confirmed":true}`, "account", 400},
		{"other owner", `{"targetParentPath":"/Cache","accountId":"account","configVersion":7,"confirmed":true,"ownerId":"other"}`, "", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, rec := newP115UserContext(http.MethodPost, "/", []byte(tc.body))
			stub := &createDirectoryStub{}
			if tc.id == "" {
				(&P115UserAccountHandler{service: stub}).CreateDirectory(ctx)
			} else {
				ctx.Params = gin.Params{{Key: "id", Value: tc.id}}
				ctx.Set("authType", "jwt")
				if tc.name != "member" {
					ctx.Set("principal", middleware.AuthPrincipal{UserID: "admin", Role: "admin", IsActive: true})
				}
				if tc.name == "api_key" {
					ctx.Set("authType", "api_key")
				}
				(&P115AccountHandler{service: stub}).CreateDirectory(ctx)
			}
			if rec.Code != tc.want {
				t.Fatalf("status=%d", rec.Code)
			}
			if tc.want == 200 {
				if stub.calls != 1 || (tc.id == "" && stub.owner != "user-1") || (tc.id != "" && stub.owner != "") || rec.Body.String() != `{"created":true}` {
					t.Fatal("wrong creation identity or response")
				}
			} else if stub.calls != 0 {
				t.Fatal("rejected request reached service")
			}
		})
	}
}
