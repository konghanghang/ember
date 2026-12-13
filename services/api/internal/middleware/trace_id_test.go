package middleware

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	logpkg "github.com/konghang/ember/backend/internal/logging"
)

// newTraceRouter 按生产顺序装配 traceId、访问日志与 recovery，并回显处理函数看到的 traceId。
func newTraceRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(TraceID(), logpkg.GinAccessLogger(), Recovery())
	echo := func(c *gin.Context) { c.String(http.StatusOK, logpkg.TraceID(c.Request.Context())) }
	router.GET("/public", echo)
	internal := router.Group("/internal")
	internal.Use(func(c *gin.Context) {
		if c.GetHeader("X-Internal-Secret") != "secret" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	}, InternalTraceID())
	internal.GET("/echo", echo)
	router.GET("/panic", func(c *gin.Context) { panic("boom") })
	return router
}

func serve(router *gin.Engine, path string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestTraceIDGeneratesAndIgnoresPublicRequestHeader(t *testing.T) {
	router := newTraceRouter(t)

	response := serve(router, "/public", map[string]string{TraceIDHeader: "client-supplied"})
	header := response.Header().Get(TraceIDHeader)
	if header == "client-supplied" || len(header) != 16 || !logpkg.ValidTraceID(header) {
		t.Fatalf("response header=%q, want generated 16 hex", header)
	}
	if body := response.Body.String(); body != header {
		t.Fatalf("handler traceId=%q, response header=%q", body, header)
	}

	if second := serve(router, "/public", nil).Header().Get(TraceIDHeader); second == header {
		t.Fatalf("two requests shared traceId %q", header)
	}
}

func TestInternalTraceIDAdoptsValidHeaderOnlyAfterAuth(t *testing.T) {
	router := newTraceRouter(t)
	tests := []struct {
		name      string
		headers   map[string]string
		wantCode  int
		wantAdopt bool
	}{
		{name: "合法内部头被采用", headers: map[string]string{"X-Internal-Secret": "secret", TraceIDHeader: "bot-trace_1"}, wantCode: http.StatusOK, wantAdopt: true},
		{name: "非法内部头被丢弃", headers: map[string]string{"X-Internal-Secret": "secret", TraceIDHeader: "bad value\ttab"}, wantCode: http.StatusOK},
		{name: "缺失内部头时生成", headers: map[string]string{"X-Internal-Secret": "secret"}, wantCode: http.StatusOK},
		{name: "鉴权失败不采用", headers: map[string]string{TraceIDHeader: "bot-trace_1"}, wantCode: http.StatusUnauthorized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := serve(router, "/internal/echo", test.headers)
			header := response.Header().Get(TraceIDHeader)
			if response.Code != test.wantCode {
				t.Fatalf("status=%d, want %d", response.Code, test.wantCode)
			}
			if test.wantAdopt {
				if header != "bot-trace_1" || response.Body.String() != "bot-trace_1" {
					t.Fatalf("header=%q body=%q, want adopted bot-trace_1", header, response.Body.String())
				}
				return
			}
			if len(header) != 16 || !logpkg.ValidTraceID(header) {
				t.Fatalf("header=%q, want generated 16 hex", header)
			}
			if test.wantCode == http.StatusOK && response.Body.String() != header {
				t.Fatalf("handler traceId=%q, response header=%q", response.Body.String(), header)
			}
		})
	}
}

func TestRecoveryKeepsResponseHeaderAndLogsTraceID(t *testing.T) {
	originalOutput, originalFlags := log.Writer(), log.Flags()
	originalErrorWriter := gin.DefaultErrorWriter
	t.Cleanup(func() {
		log.SetOutput(originalOutput)
		log.SetFlags(originalFlags)
		gin.DefaultErrorWriter = originalErrorWriter
	})
	var output, ginOutput bytes.Buffer
	log.SetOutput(&output)
	log.SetFlags(0)
	gin.DefaultErrorWriter = &ginOutput
	router := newTraceRouter(t)

	response := serve(router, "/panic", nil)
	header := response.Header().Get(TraceIDHeader)
	if response.Code != http.StatusInternalServerError || response.Body.Len() != 0 {
		t.Fatalf("status=%d body=%q, want empty 500", response.Code, response.Body.String())
	}
	if !logpkg.ValidTraceID(header) {
		t.Fatalf("panic response header=%q, want traceId", header)
	}
	if !strings.Contains(ginOutput.String(), "boom") {
		t.Fatalf("gin panic output=%q, want original panic record", ginOutput.String())
	}
	var panicLine, accessLine string
	for _, line := range strings.Split(output.String(), "\n") {
		switch {
		case strings.Contains(line, "code=request_panic"):
			panicLine = line
		case strings.Contains(line, "code=request_failed"):
			accessLine = line
		}
	}
	if !strings.Contains(panicLine, `path="/panic"`) || !strings.HasSuffix(panicLine, " traceId="+header) {
		t.Fatalf("panic log=%q, want path and traceId=%s", panicLine, header)
	}
	if strings.Contains(panicLine, "boom") {
		t.Fatalf("panic log=%q must not repeat the panic value", panicLine)
	}
	if !strings.HasSuffix(accessLine, " traceId="+header) {
		t.Fatalf("access log=%q, want traceId=%s", accessLine, header)
	}
}
