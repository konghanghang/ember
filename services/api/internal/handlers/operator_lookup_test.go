package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/middleware"
	playbackpkg "github.com/konghang/ember/backend/internal/services/playback"
)

func TestOperatorSessionRedactionDoesNotMutateSharedCache(t *testing.T) {
	const raw = "192.0.2.19:5000"
	h := newSessionHandlerForTest(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{{ID: "s1", UserID: "u1", DeviceID: "d1", RemoteEndPoint: raw, NowPlayingItem: &embyint.EmbyNowPlayingItem{ID: "item"}}}, nil
	}, playbackSourceNoop(), nil)
	for _, operator := range []bool{true, false} {
		ctx, rec := newTestConfigContext(http.MethodGet, "/admin/sessions", nil)
		p := middleware.AuthPrincipal{Role: "admin", UserID: "admin", IsActive: true}
		if operator {
			p.Role = "user"
			p.IsOperator = true
		}
		ctx.Set("principal", p)
		h.GetActiveSessions(ctx)
		body := rec.Body.String()
		if rec.Code != 200 || strings.Contains(body, raw) == operator || strings.Contains(body, "192.0.2.***") != operator {
			t.Fatalf("wrong endpoint operator=%t", operator)
		}
	}
}

func TestOperatorHistoryRequiresScopeDespiteInjectedFlag(t *testing.T) {
	for _, operator := range []bool{true, false} {
		ctx, rec := newTestConfigContext(http.MethodGet, "/admin/playback-history?Operator=false&keyword=test", nil)
		ctx.Set("principal", middleware.AuthPrincipal{UserID: "u", Role: "user", IsOperator: operator, IsActive: true})
		h := &PlaybackHistoryHandler{query: func(_ context.Context, req playbackpkg.PlaybackHistoryRequest) (*playbackpkg.PlaybackHistoryResponse, error) {
			if req.Operator != operator {
				t.Fatal("request flag not bound to principal")
			}
			if req.Operator {
				return nil, playbackpkg.ErrPlaybackHistoryInvalidUserID
			}
			return &playbackpkg.PlaybackHistoryResponse{}, nil
		}}
		h.GetPlaybackHistory(ctx)
		if operator && rec.Code != 400 || !operator && rec.Code != 200 {
			t.Fatalf("status %d", rec.Code)
		}
	}
}

func TestOperatorLookupRejectsUnscopedRecords(t *testing.T) {
	h := &UserHandler{}
	for path, handler := range map[string]gin.HandlerFunc{"/admin/payments?status=pending": (&PaymentHandler{}).GetAllPayments, "/admin/redemptions?code=fixture": h.GetAllRedemptions} {
		ctx, rec := newTestConfigContext(http.MethodGet, path, nil)
		ctx.Set("principal", middleware.AuthPrincipal{UserID: "u", Role: "user", IsOperator: true, IsActive: true})
		handler(ctx)
		if rec.Code != 400 {
			t.Fatalf("status %d", rec.Code)
		}
	}
}
