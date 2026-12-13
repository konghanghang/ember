package app

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common"
	apihandlers "github.com/konghang/ember/backend/internal/handlers"
	logpkg "github.com/konghang/ember/backend/internal/logging"
)

func TestAPIRouterTrustsRequestIDOnlyOnAuthenticatedInternalRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const secret = "0123456789abcdef0123456789abcdef"
	t.Setenv("INTERNAL_API_SECRET", secret)
	t.Setenv("TMDB_API_KEY", "")
	if err := common.InitInternalAPISecret(); err != nil {
		t.Fatalf("InitInternalAPISecret() error = %v", err)
	}
	router := gin.New()
	useBaseMiddleware(router)
	registerRoutes(router, &appHandlers{tmdb: apihandlers.NewTMDBHandler()})

	const internalPath = "/api/v1/internal/tmdb/search?query=inception&type=movie"
	tests := []struct {
		name      string
		target    string
		secret    string
		wantAdopt bool
	}{
		{name: "公网路由忽略请求头", target: "/health"},
		{name: "需登录路由忽略请求头", target: "/api/v1/tmdb/search?query=inception&type=movie"},
		{name: "内部路由鉴权失败不采用", target: internalPath, secret: "wrong"},
		{name: "内部路由鉴权通过后采用", target: internalPath, secret: secret, wantAdopt: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.target, nil)
			request.Header.Set("X-Request-Id", "bot-trace_1")
			if test.secret != "" {
				request.Header.Set("X-Internal-Secret", test.secret)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			got := recorder.Header().Get("X-Request-Id")
			if test.wantAdopt {
				if got != "bot-trace_1" {
					t.Fatalf("response X-Request-Id=%q, want adopted bot-trace_1", got)
				}
				return
			}
			if got == "bot-trace_1" || len(got) != 16 || !logpkg.ValidTraceID(got) {
				t.Fatalf("response X-Request-Id=%q, want generated 16 hex", got)
			}
		})
	}
}

func TestNewCronRunContextStartsIndependentTraceID(t *testing.T) {
	firstID := logpkg.TraceID(newCronRunContext())
	secondID := logpkg.TraceID(newCronRunContext())
	for _, id := range []string{firstID, secondID} {
		if len(id) != 16 || !logpkg.ValidTraceID(id) {
			t.Fatalf("cron run traceId=%q, want 16 hex", id)
		}
	}
	if firstID == secondID {
		t.Fatalf("two cron runs shared traceId %q", firstID)
	}
}
