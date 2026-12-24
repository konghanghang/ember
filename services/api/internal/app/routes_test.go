package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/apiroutes"
	"github.com/konghang/ember/backend/internal/common"
	apihandlers "github.com/konghang/ember/backend/internal/handlers"
	logpkg "github.com/konghang/ember/backend/internal/logging"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
)

func TestPasswordResetClosedLoopRoutesAreRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	registerRoutes(router, &appHandlers{})

	registered := make(map[string]struct{})
	for _, route := range router.Routes() {
		registered[route.Method+" "+route.Path] = struct{}{}
	}

	expected := map[string]string{
		apiroutes.FullProfilePath:      http.MethodGet,
		apiroutes.FullPasswordPath:     http.MethodPut,
		apiroutes.FullAccountLinksPath: http.MethodGet,
		apiroutes.FullAdminCurrentPath: http.MethodGet,
		apiroutes.FullUserProfilePath:  http.MethodGet,
		apiroutes.FullUserPasswordPath: http.MethodPut,
	}

	for _, path := range apiroutes.PasswordResetClosedLoopPaths() {
		method, ok := expected[path]
		if !ok {
			t.Fatalf("closed loop path %s is missing expected method coverage", path)
		}
		if _, ok := registered[method+" "+path]; !ok {
			t.Fatalf("closed loop route is not registered: %s %s", method, path)
		}
	}
}

func TestTMDBProxyRoutesRemainSeparatedByAuthBoundary(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("INTERNAL_API_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("TMDB_API_KEY", "")
	if err := common.InitInternalAPISecret(); err != nil {
		t.Fatalf("InitInternalAPISecret() error = %v", err)
	}

	router := gin.New()
	registerRoutes(router, &appHandlers{
		tmdb: apihandlers.NewTMDBHandler(),
	})

	authenticatedRoutes := []string{
		"/api/v1/tmdb/search?query=inception&type=movie",
		"/api/v1/tmdb/tv/1399/seasons",
	}
	internalRoutes := []string{
		"/api/v1/internal/tmdb/search?query=inception&type=movie",
		"/api/v1/internal/tmdb/tv/1399/seasons",
	}

	for _, target := range authenticatedRoutes {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("expected authenticated TMDB proxy to reject missing bearer token: target=%s status=%d body=%s", target, recorder.Code, recorder.Body.String())
		}
	}

	for _, target := range internalRoutes {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("expected internal TMDB proxy to reject missing internal secret: target=%s status=%d body=%s", target, recorder.Code, recorder.Body.String())
		}

		reqWithSecret := httptest.NewRequest(http.MethodGet, target, nil)
		reqWithSecret.Header.Set("X-Internal-Secret", "0123456789abcdef0123456789abcdef")
		recorderWithSecret := httptest.NewRecorder()
		router.ServeHTTP(recorderWithSecret, reqWithSecret)
		if recorderWithSecret.Code == http.StatusUnauthorized {
			t.Fatalf("expected internal TMDB proxy with secret to bypass JWT auth: target=%s status=%d body=%s", target, recorderWithSecret.Code, recorderWithSecret.Body.String())
		}
	}
}

func TestP115AccountAdminRoutesAreRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerRoutes(router, &appHandlers{})

	registered := make(map[string]struct{})
	for _, route := range router.Routes() {
		registered[route.Method+" "+route.Path] = struct{}{}
	}

	expected := map[string]string{
		"/api/v1/admin/p115-accounts":                     http.MethodGet,
		"/api/v1/admin/p115-accounts/:id":                 http.MethodGet,
		"/api/v1/admin/p115-accounts/:id/cookie":          http.MethodPut,
		"/api/v1/admin/p115-accounts/:id/validate":        http.MethodPost,
		"/api/v1/admin/p115-accounts/:id/enabled":         http.MethodPut,
		"/api/v1/admin/p115-accounts/:id/source-location": http.MethodPut,
		"/api/v1/admin/p115-accounts/:id/playback-config": http.MethodPut,
	}
	for path, method := range expected {
		if _, ok := registered[method+" "+path]; !ok {
			t.Fatalf("p115 account route is not registered: %s %s", method, path)
		}
	}
	if _, ok := registered[http.MethodPost+" /api/v1/admin/p115-accounts"]; !ok {
		t.Fatal("p115 account create route is not registered")
	}
}

func TestP115PersonalAccountRoutesAreRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerRoutes(router, &appHandlers{})

	registered := make(map[string]struct{})
	for _, route := range router.Routes() {
		registered[route.Method+" "+route.Path] = struct{}{}
	}
	expected := map[string]string{
		"/api/v1/user/p115-account":             http.MethodGet,
		"/api/v1/user/p115-account/cookie":      http.MethodPut,
		"/api/v1/user/p115-account/directory":   http.MethodPut,
		"/api/v1/user/p115-account/concurrency": http.MethodPut,
		"/api/v1/user/p115-account/validate":    http.MethodPost,
		"/api/v1/user/p115-account/enabled":     http.MethodPut,
		"/api/v1/user/p115-usage":               http.MethodGet,
	}
	for path, method := range expected {
		if _, ok := registered[method+" "+path]; !ok {
			t.Fatalf("personal p115 route is not registered: %s %s", method, path)
		}
	}
	if _, ok := registered[http.MethodPost+" /api/v1/user/p115-account"]; !ok {
		t.Fatal("personal p115 create route is not registered")
	}
	if _, ok := registered[http.MethodDelete+" /api/v1/user/p115-account"]; !ok {
		t.Fatal("personal p115 revoke route is not registered")
	}
}

func TestTelegramPendingRejectRoutesAreRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerRoutes(router, &appHandlers{})

	registered := make(map[string]struct{})
	for _, route := range router.Routes() {
		registered[route.Method+" "+route.Path] = struct{}{}
	}

	expected := []string{
		"POST /api/v1/internal/telegram/reject-request/enqueue",
		"POST /api/v1/internal/telegram/reject-request/peek",
		"POST /api/v1/internal/telegram/reject-request/pop",
		"POST /api/v1/internal/telegram/reject-request/complete",
	}
	for _, route := range expected {
		if _, ok := registered[route]; !ok {
			t.Fatalf("telegram pending reject route is not registered: %s", route)
		}
	}
}

// TestMediaGapDeleteRoutesRequireAdminCredentials 删除和复核入口必须注册在管理员认证边界内。
func TestMediaGapDeleteRoutesRequireAdminCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerRoutes(router, &appHandlers{})
	for _, route := range []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/admin/media-gaps/gap"},
		{http.MethodPost, "/api/v1/admin/media-gaps/batch-delete"},
		{http.MethodPost, "/api/v1/admin/media-gaps/gap/review"},
	} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(route.method, route.path, nil))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s returned %d", route.method, route.path, recorder.Code)
		}
	}
}

func TestUserPlaybackRecordRoutesRequireLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerRoutes(router, &appHandlers{
		session:         apihandlers.NewSessionHandler(),
		playbackHistory: apihandlers.NewPlaybackHistoryHandler(),
	})

	for _, target := range []string{"/api/v1/profile/now-playing", "/api/v1/profile/playback-history"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("expected user playback route to require login: target=%s status=%d body=%s", target, recorder.Code, recorder.Body.String())
		}
	}
}

func TestP115TransferTaskRoutesRequireAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerRoutes(router, &appHandlers{p115TransferTask: apihandlers.NewP115TransferTaskHandler(nil)})

	for _, target := range []string{"/api/v1/admin/p115/transfer-tasks", "/api/v1/admin/p115/transfer-tasks/failure-summary"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("expected transfer task route to require admin login: target=%s status=%d", target, recorder.Code)
		}
	}
}

func TestP115CleanupCapacityRoutesRequireLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerRoutes(router, &appHandlers{
		p115Account:     apihandlers.NewP115AccountHandler(nil),
		p115UserAccount: apihandlers.NewP115UserAccountHandler(nil),
	})
	for _, target := range []string{"/api/v1/admin/p115-accounts/pb/cleanup-capacity", "/api/v1/user/p115-account/cleanup-capacity"} {
		req := httptest.NewRequest(http.MethodPut, target, strings.NewReader(`{"cleanupCapacityGb":300}`))
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("expected cleanup capacity route to require login: target=%s status=%d", target, recorder.Code)
		}
	}
}

type routeTestTelegramViewOrder struct {
	calls   int
	traceID string
}

func (f *routeTestTelegramViewOrder) GetTelegramUserViewOrder(ctx context.Context, _ int64) (*policypkg.UserViewOrder, error) {
	f.calls++
	f.traceID = logpkg.TraceID(ctx)
	return &policypkg.UserViewOrder{Libraries: []policypkg.UserViewOrderItem{}}, nil
}

func (f *routeTestTelegramViewOrder) SaveTelegramUserViewOrder(ctx context.Context, _ int64, _ []string) (*policypkg.UserViewOrder, error) {
	f.calls++
	f.traceID = logpkg.TraceID(ctx)
	return &policypkg.UserViewOrder{Libraries: []policypkg.UserViewOrderItem{}}, nil
}

func TestMediaLibraryOrderRoutesAreRegisteredAndDispatched(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("INTERNAL_API_SECRET", "0123456789abcdef0123456789abcdef")
	if err := common.InitInternalAPISecret(); err != nil {
		t.Fatalf("InitInternalAPISecret() error = %v", err)
	}

	telegramOrder := &routeTestTelegramViewOrder{}
	router := gin.New()
	useBaseMiddleware(router)
	registerRoutes(router, &appHandlers{
		mediaLibraryOrder: apihandlers.NewMediaLibraryOrderHandlerWithDeps(policypkg.NewDefaultViewOrderService(policypkg.DefaultViewOrderDeps{}), telegramOrder),
	})

	registered := make(map[string]struct{})
	for _, route := range router.Routes() {
		registered[route.Method+" "+route.Path] = struct{}{}
	}
	expected := []string{
		"GET /api/v1/admin/media-libraries/default-order",
		"PUT /api/v1/admin/media-libraries/default-order",
		"GET /api/v1/admin/media-libraries/default-order/apply-preview",
		"POST /api/v1/admin/media-libraries/default-order/apply",
		"GET /api/v1/admin/media-libraries/default-order/apply-status",
		"POST /api/v1/admin/media-libraries/default-order/apply-retry-failed",
		"POST /api/v1/internal/telegram/media-libraries/order",
		"PUT /api/v1/internal/telegram/media-libraries/order",
		"PUT /api/v1/internal/telegram/media-libraries/:libraryId/toggle",
	}
	for _, route := range expected {
		if _, ok := registered[route]; !ok {
			t.Fatalf("route is not registered: %s", route)
		}
	}

	for _, method := range []string{http.MethodPost, http.MethodPut} {
		req := httptest.NewRequest(method, "/api/v1/internal/telegram/media-libraries/order", strings.NewReader(`{"telegramId":1,"libraryIds":[]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Internal-Secret", "0123456789abcdef0123456789abcdef")
		traceID := "libraries-" + method
		req.Header.Set("X-Request-Id", traceID)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if telegramOrder.traceID != traceID || recorder.Header().Get("X-Request-Id") != traceID {
			t.Fatalf("%s order route lost traceId: service=%q header=%q", method, telegramOrder.traceID, recorder.Header().Get("X-Request-Id"))
		}
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s order route must reach order handler: status=%d body=%s", method, recorder.Code, recorder.Body.String())
		}
	}
	if telegramOrder.calls != 2 {
		t.Fatalf("expected order handler to be called twice, got %d", telegramOrder.calls)
	}
}
