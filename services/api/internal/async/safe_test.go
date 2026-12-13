package async

import (
	"bytes"
	"context"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
)

func TestSafeGoRunsFunction(t *testing.T) {
	done := make(chan struct{})

	SafeGo("test.run", func() {
		close(done)
	})

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("SafeGo did not run function before timeout")
	}
}

func TestSafeGoRecoversPanic(t *testing.T) {
	originalOutput, originalFlags := log.Writer(), log.Flags()
	t.Cleanup(func() {
		log.SetOutput(originalOutput)
		log.SetFlags(originalFlags)
	})
	output := &lockedBuffer{}
	log.SetOutput(output)
	log.SetFlags(0)

	SafeGo("test.panic", func() { panic("boom") })

	waitForLog(t, output, "name=test.panic")
}

func TestSafeGoCtxInheritsTraceIDWithoutCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(logging.WithTraceID(context.Background(), "abc123"))
	cancel()

	type observed struct {
		traceID string
		err     error
	}
	done := make(chan observed, 1)
	SafeGoCtx(ctx, "test.ctx", func(ctx context.Context) {
		done <- observed{traceID: logging.TraceID(ctx), err: ctx.Err()}
	})

	select {
	case got := <-done:
		if got.traceID != "abc123" || got.err != nil {
			t.Fatalf("goroutine ctx traceId=%q err=%v, want abc123 and no cancellation", got.traceID, got.err)
		}
	case <-time.After(time.Second):
		t.Fatalf("SafeGoCtx did not run function before timeout")
	}
}

func TestSafeGoCtxRecoversPanicAndLogsTraceIDOnFirstLine(t *testing.T) {
	originalOutput, originalFlags := log.Writer(), log.Flags()
	t.Cleanup(func() {
		log.SetOutput(originalOutput)
		log.SetFlags(originalFlags)
	})
	output := &lockedBuffer{}
	log.SetOutput(output)
	log.SetFlags(0)

	SafeGoCtx(logging.WithTraceID(context.Background(), "abc123"), "test.ctxPanic", func(context.Context) {
		panic("boom")
	})

	waitForLog(t, output, "name=test.ctxPanic")
	firstLine, _, _ := strings.Cut(output.String(), "\n")
	if !strings.HasPrefix(firstLine, "[async.SafeGoCtx] panic name=test.ctxPanic ") ||
		!strings.Contains(firstLine, "recovered=boom") || !strings.HasSuffix(firstLine, " traceId=abc123") {
		t.Fatalf("panic first line=%q", firstLine)
	}
}

func TestSafeGoCtxIgnoresNilFunction(t *testing.T) {
	SafeGoCtx(context.Background(), "test.nil", nil)
}

// waitForLog 等待后台 goroutine 把指定内容写进日志缓冲区。
func waitForLog(t *testing.T, output *lockedBuffer, marker string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !strings.Contains(output.String(), marker) {
		if time.Now().After(deadline) {
			t.Fatalf("log %q not written, output=%q", marker, output.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// lockedBuffer 让后台 goroutine 写日志与测试读取互不竞争。
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}
