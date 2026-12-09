package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	p115accountpkg "github.com/konghang/ember/backend/internal/services/p115account"
)

func TestDecodeCleanupCapacity(t *testing.T) {
	cases := []struct {
		body    string
		want    *int
		wantErr bool
	}{
		{`{"cleanupCapacityGb":300}`, intPtrForTest(300), false},
		{`{"cleanupCapacityGb":null}`, nil, false},
		{`{}`, nil, true},
		{`{"cleanupCapacityGb":"300"}`, nil, true},
		{`{"cleanupCapacityGb":300.5}`, nil, true},
		{`{"cleanupCapacityGb":300,"extra":1}`, nil, true},
		{`{"cleanupCapacityGb":300}{}`, nil, true},
	}
	for _, tc := range cases {
		got, err := decodeCleanupCapacity(strings.NewReader(tc.body))
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: want error", tc.body)
			}
			continue
		}
		if err != nil || (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("%s: got=%v err=%v", tc.body, got, err)
		}
	}
}

func TestP115AccountHandlerUpdateCleanupCapacity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var gotID string
	var gotCapacity *int
	handler := &P115AccountHandler{service: &stubP115AccountService{
		cleanupCapacityFn: func(_ context.Context, id string, capacity *int) (*p115accountpkg.AccountSummary, error) {
			gotID, gotCapacity = id, capacity
			if capacity != nil && *capacity < 200 {
				return nil, p115accountpkg.ErrCleanupCapacityInvalid
			}
			return &p115accountpkg.AccountSummary{ID: id, CleanupCapacityGB: capacity}, nil
		},
	}}

	ctx, recorder := newTestConfigContext(http.MethodPut, "/api/v1/admin/p115-accounts/pb/cleanup-capacity", []byte(`{"cleanupCapacityGb":300}`))
	ctx.Params = gin.Params{{Key: "id", Value: "pb"}}
	handler.UpdateCleanupCapacity(ctx)
	if recorder.Code != http.StatusOK || gotID != "pb" || gotCapacity == nil || *gotCapacity != 300 {
		t.Fatalf("status=%d id=%s capacity=%v body=%s", recorder.Code, gotID, gotCapacity, recorder.Body.String())
	}

	ctx, recorder = newTestConfigContext(http.MethodPut, "/api/v1/admin/p115-accounts/pb/cleanup-capacity", []byte(`{"cleanupCapacityGb":100}`))
	ctx.Params = gin.Params{{Key: "id", Value: "pb"}}
	handler.UpdateCleanupCapacity(ctx)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid capacity must map to 400, got %d", recorder.Code)
	}

	ctx, recorder = newTestConfigContext(http.MethodPut, "/api/v1/admin/p115-accounts/pb/cleanup-capacity", []byte(`{"cleanupCapacityGb":300}`))
	ctx.Set("authType", "api_key")
	handler.UpdateCleanupCapacity(ctx)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("API Key must be rejected, got %d", recorder.Code)
	}
}

func TestP115UserAccountHandlerUpdateCleanupCapacityUsesCurrentUser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var gotUser string
	handler := &P115UserAccountHandler{service: &stubP115UserAccountService{
		capacityFn: func(_ context.Context, userID string, capacity *int) (*p115accountpkg.PersonalAccountSummary, error) {
			gotUser = userID
			return &p115accountpkg.PersonalAccountSummary{ID: "personal", CleanupCapacityGB: capacity}, nil
		},
	}}
	ctx, recorder := newP115UserContext(http.MethodPut, "/api/v1/p115-account/cleanup-capacity", []byte(`{"cleanupCapacityGb":null}`))
	handler.UpdateCleanupCapacity(ctx)
	if recorder.Code != http.StatusOK || gotUser != "user-1" {
		t.Fatalf("status=%d user=%s body=%s", recorder.Code, gotUser, recorder.Body.String())
	}

	called := false
	handler = &P115UserAccountHandler{service: &stubP115UserAccountService{
		capacityFn: func(context.Context, string, *int) (*p115accountpkg.PersonalAccountSummary, error) {
			called = true
			return nil, nil
		},
	}}
	ctx, recorder = newP115UserContext(http.MethodPut, "/api/v1/p115-account/cleanup-capacity", []byte(`{}`))
	handler.UpdateCleanupCapacity(ctx)
	if recorder.Code != http.StatusBadRequest || called {
		t.Fatalf("missing field must be 400 without service call: status=%d called=%t", recorder.Code, called)
	}
}

func intPtrForTest(v int) *int { return &v }
