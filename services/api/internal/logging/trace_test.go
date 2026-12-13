package logging

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// captureLog 把标准日志重定向到缓冲区，并在测试结束后恢复输出与级别。
func captureLog(t *testing.T, level Level) *bytes.Buffer {
	t.Helper()
	originalOutput := log.Writer()
	originalFlags := log.Flags()
	originalLevel := currentLevel.Load()
	t.Cleanup(func() {
		log.SetOutput(originalOutput)
		log.SetFlags(originalFlags)
		currentLevel.Store(originalLevel)
	})
	var output bytes.Buffer
	log.SetOutput(&output)
	log.SetFlags(0)
	currentLevel.Store(uint32(level))
	return &output
}

func TestNewTraceIDIsSixteenLowerHexAndUnique(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-f]{16}$`)
	first, second := NewTraceID(), NewTraceID()
	if !pattern.MatchString(first) || !pattern.MatchString(second) {
		t.Fatalf("NewTraceID()=%q,%q, want 16 lower hex", first, second)
	}
	if first == second {
		t.Fatalf("NewTraceID() returned the same value twice: %q", first)
	}
}

func TestValidTraceID(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{value: "0123456789abcdef", want: true},
		{value: "Req_1.a-B", want: true},
		{value: strings.Repeat("a", 64), want: true},
		{value: "", want: false},
		{value: strings.Repeat("a", 65), want: false},
		{value: "has space", want: false},
		{value: "line\nbreak", want: false},
		{value: "traceId=x", want: false},
	}
	for _, test := range tests {
		if got := ValidTraceID(test.value); got != test.want {
			t.Errorf("ValidTraceID(%q)=%t, want %t", test.value, got, test.want)
		}
	}
}

func TestTraceIDRoundTripsThroughContext(t *testing.T) {
	if got := TraceID(context.Background()); got != "" {
		t.Fatalf("TraceID(empty ctx)=%q, want empty", got)
	}
	var nilCtx context.Context
	if got := TraceID(nilCtx); got != "" {
		t.Fatalf("TraceID(nil)=%q, want empty", got)
	}
	ctx := WithTraceID(context.Background(), "abc123")
	if got := TraceID(ctx); got != "abc123" {
		t.Fatalf("TraceID(ctx)=%q, want abc123", got)
	}
}

func TestEnsureTraceIDKeepsExistingAndGeneratesWhenMissing(t *testing.T) {
	ctx, id := EnsureTraceID(WithTraceID(context.Background(), "existing"))
	if id != "existing" || TraceID(ctx) != "existing" {
		t.Fatalf("EnsureTraceID(existing)=%q ctx=%q", id, TraceID(ctx))
	}
	ctx, id = EnsureTraceID(context.Background())
	if !ValidTraceID(id) || TraceID(ctx) != id {
		t.Fatalf("EnsureTraceID(empty)=%q ctx=%q", id, TraceID(ctx))
	}
}

func TestInfoCtxAppendsTraceIDOnlyWhenPresent(t *testing.T) {
	output := captureLog(t, LevelInfo)

	InfoCtx(WithTraceID(context.Background(), "abc123"), "[Tag] userId=%s", "u1")
	if got := output.String(); got != "[Tag] userId=u1 traceId=abc123\n" {
		t.Fatalf("with trace output=%q", got)
	}

	output.Reset()
	InfoCtx(context.Background(), "[Tag] userId=%s", "u1")
	if got := output.String(); got != "[Tag] userId=u1\n" {
		t.Fatalf("without trace output=%q", got)
	}
}

func TestInfoCtxAppendsTraceIDToFirstLineOfMultilineMessage(t *testing.T) {
	output := captureLog(t, LevelInfo)

	InfoCtx(WithTraceID(context.Background(), "abc123"), "panic name=%s\nstack=%s", "job", "line1\nline2")
	if got := output.String(); got != "panic name=job traceId=abc123\nstack=line1\nline2\n" {
		t.Fatalf("multiline output=%q", got)
	}
}

func TestDebugCtxHonorsGlobalLevel(t *testing.T) {
	output := captureLog(t, LevelInfo)
	ctx := WithTraceID(context.Background(), "abc123")

	DebugCtx(ctx, "code=debug_hidden")
	if output.Len() != 0 {
		t.Fatalf("info level output=%q, want empty", output.String())
	}

	currentLevel.Store(uint32(LevelDebug))
	DebugCtx(ctx, "code=debug_visible")
	if got := output.String(); got != "code=debug_visible traceId=abc123\n" {
		t.Fatalf("debug level output=%q", got)
	}
}

func TestGinAccessLoggerOutputsTraceIDForFailedSlowAndDebugRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	output := captureLog(t, LevelDebug)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(WithTraceID(c.Request.Context(), "abc123"))
		c.Next()
	})
	router.Use(GinAccessLogger())
	router.GET("/ok", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/fail", func(c *gin.Context) { c.Status(http.StatusBadRequest) })

	for _, path := range []string{"/ok", "/fail"} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("access log lines=%q, want 2", lines)
	}
	if !strings.Contains(lines[0], "code=request_completed") || !strings.HasSuffix(lines[0], " traceId=abc123") {
		t.Fatalf("debug access log=%q", lines[0])
	}
	if !strings.Contains(lines[1], "code=request_failed") || !strings.HasSuffix(lines[1], " traceId=abc123") {
		t.Fatalf("failed access log=%q", lines[1])
	}
}

func TestWithNewTraceIDAlwaysStartsIndependentRun(t *testing.T) {
	parent := WithTraceID(context.Background(), "request-trace")
	first, second := WithNewTraceID(parent), WithNewTraceID(parent)
	firstID, secondID := TraceID(first), TraceID(second)
	if !ValidTraceID(firstID) || len(firstID) != 16 || firstID == "request-trace" || firstID == secondID {
		t.Fatalf("WithNewTraceID ids=%q,%q, want two fresh 16 hex values", firstID, secondID)
	}
	if TraceID(parent) != "request-trace" {
		t.Fatalf("parent traceId changed to %q", TraceID(parent))
	}
}
