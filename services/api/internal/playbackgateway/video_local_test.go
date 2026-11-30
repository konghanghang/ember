package playbackgateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/services/directplay"
)

const fixtureLocalVideoRequest = "/emby/Videos/item-1/stream.mkv?MediaSourceId=source-1&PlaySessionId=session-1&Static=true"

// localVideoFixture 组合 Emby 上游计数、本地根目录与测试 Gateway。
type localVideoFixture struct {
	gateway       *Gateway
	logs          *bytes.Buffer
	upstreamCalls *atomic.Int32
	root          string
	content       []byte
}

// newLocalVideoFixture 创建证明路径 /mnt/media/fixture.mkv 对应本地根目录的 Gateway。
func newLocalVideoFixture(t *testing.T, directPlay DirectPlayService, withFile bool) *localVideoFixture {
	t.Helper()
	fixture := &localVideoFixture{logs: &bytes.Buffer{}, upstreamCalls: &atomic.Int32{}, root: t.TempDir()}
	fixture.content = bytes.Repeat([]byte("0123456789abcdef"), 64)
	if withFile {
		if err := os.WriteFile(filepath.Join(fixture.root, "fixture.mkv"), fixture.content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		fixture.upstreamCalls.Add(1)
		writer.Header().Set("Content-Range", "bytes 2-5/10")
		writer.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(writer, "emby")
	}))
	t.Cleanup(upstream.Close)
	fixture.gateway = newVideoTestGateway(t, upstream.URL, &fakeTokenService{principal: fixturePrincipal()}, directPlay, nil, fixture.logs)
	source, err := openLocalMediaSource(localMediaConfig{prefix: "/mnt/media", root: fixture.root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	fixture.gateway.localMedia = source
	return fixture
}

func (fixture *localVideoFixture) recordProof(size int64) {
	proof := fixturePlaybackProof("mapping-1", "item-1", "source-1", "session-1")
	proof.Size = size
	fixture.gateway.proofs.Record([]PlaybackProof{proof})
}

func (fixture *localVideoFixture) serve(request *http.Request) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	fixture.gateway.ServeHTTP(response, request)
	return response
}

func fixtureFutureTime() time.Time { return time.Now().Add(time.Minute) }

func assertLogContains(t *testing.T, logs string, expected ...string) {
	t.Helper()
	for _, value := range expected {
		if !strings.Contains(logs, value) {
			t.Fatalf("logs = %q, want %s", logs, value)
		}
	}
}

func assertLogOmits(t *testing.T, logs string, unexpected ...string) {
	t.Helper()
	for _, value := range unexpected {
		if strings.Contains(logs, value) {
			t.Fatalf("logs = %q, unexpected %s", logs, value)
		}
	}
}

// TestGatewayLocalMediaServesRangeWhenPersonalAccountMissing 验证未绑定个人 115 时由本地文件按 Range 返回且不访问 Emby。
func TestGatewayLocalMediaServesRangeWhenPersonalAccountMissing(t *testing.T) {
	directPlay := &fakeDirectPlayService{err: directplay.ErrPersonalAccountMissing}
	fixture := newLocalVideoFixture(t, directPlay, true)
	fixture.recordProof(1024)
	request := newVideoRequest(http.MethodGet, fixtureLocalVideoRequest)
	request.Header.Set("Range", "bytes=2-5")
	response := fixture.serve(request)

	if response.Code != http.StatusPartialContent || response.Body.String() != string(fixture.content[2:6]) {
		t.Fatalf("response = %d body=%q", response.Code, response.Body.String())
	}
	for header, want := range map[string]string{
		"Content-Range": "bytes 2-5/1024", "Content-Type": "video/x-matroska",
		"Cache-Control": "no-store", "Accept-Ranges": "bytes",
	} {
		if got := response.Header().Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}
	if fixture.upstreamCalls.Load() != 0 || len(directPlay.snapshot()) != 1 {
		t.Fatalf("calls = Emby %d DirectPlay %d", fixture.upstreamCalls.Load(), len(directPlay.snapshot()))
	}
	logs := fixture.logs.String()
	assertSingleDecisionLog(t, logs, "local", "direct_play", "personal_account_missing")
	assertLogContains(t, logs, "level=info", "code=local_media_served", `message="本地硬盘播放"`, "result=success",
		"statusCode=206", "target=local", "sizeVerified=true", "localResult=completed", `mediaPath="/mnt/media/fixture.mkv"`)
	assertLogOmits(t, logs, "fallbackTarget=", "localReason=", fixture.root)
	assertSecretsAbsent(t, logs, fixtureAccessToken, "session-1")
}

// TestGatewayLocalMediaPreservesReaderFrom 验证完整请求链保留底层文件复制能力和 Range 响应。
func TestGatewayLocalMediaPreservesReaderFrom(t *testing.T) {
	fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrPersonalAccountMissing}, true)
	fixture.gateway.debugEnabled = func() bool { return true }
	fixture.recordProof(1024)
	request := newVideoRequest(http.MethodGet, fixtureLocalVideoRequest)
	request.Header.Set("Range", "bytes=128-895")
	writer := &readerFromResponseWriter{ResponseRecorder: httptest.NewRecorder()}

	fixture.gateway.ServeHTTP(writer, request)

	if writer.readFromCalls != 1 {
		t.Fatalf("underlying ReadFrom calls = %d, want 1", writer.readFromCalls)
	}
	if writer.Code != http.StatusPartialContent || !bytes.Equal(writer.Body.Bytes(), fixture.content[128:896]) {
		t.Fatalf("response = %d bytes=%d", writer.Code, writer.Body.Len())
	}
	if got := writer.Header().Get("Content-Range"); got != "bytes 128-895/1024" {
		t.Fatalf("Content-Range = %q", got)
	}
	if fixture.upstreamCalls.Load() != 0 {
		t.Fatalf("unexpected Emby requests: %d", fixture.upstreamCalls.Load())
	}
	assertSingleDecisionLog(t, fixture.logs.String(), "local", "direct_play", "personal_account_missing")
	assertLogContains(t, fixture.logs.String(), "code=request_completed", "statusCode=206", "localResult=completed")
}

// TestGatewayLocalMediaNotUsedWhenDirectPlayRedirects 确认 115 直链成功时保持 302，不读取本地文件。
func TestGatewayLocalMediaNotUsedWhenDirectPlayRedirects(t *testing.T) {
	directPlay := &fakeDirectPlayService{result: directplay.RedirectCandidate{
		URL: fixtureRedirectURL, ExpiresAt: fixtureFutureTime(), ConcurrentOpenLimit: 1,
	}}
	fixture := newLocalVideoFixture(t, directPlay, true)
	fixture.recordProof(1024)
	response := fixture.serve(newVideoRequest(http.MethodGet, fixtureLocalVideoRequest))

	if response.Code != http.StatusFound || response.Header().Get("Location") != fixtureRedirectURL || response.Body.Len() != 0 {
		t.Fatalf("response = %d headers=%v", response.Code, response.Header())
	}
	assertSingleDecisionLog(t, fixture.logs.String(), "redirect", "direct_play", "direct_play_ready")
	assertLogOmits(t, fixture.logs.String(), "target=local", "localReason=")
}

// TestGatewayLocalMediaMissFallsBackToEmbyWithReason 确认本地未命中时回退 Emby 并记录原因码。
func TestGatewayLocalMediaMissFallsBackToEmbyWithReason(t *testing.T) {
	for _, tc := range []struct {
		name     string
		withFile bool
		size     int64
		reason   string
	}{
		{name: "missing", withFile: false, size: 1024, reason: "local_missing"},
		{name: "size mismatch", withFile: true, size: 2048, reason: "local_size_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrProviderUnavailable}, tc.withFile)
			fixture.recordProof(tc.size)
			request := newVideoRequest(http.MethodGet, fixtureLocalVideoRequest)
			request.Header.Set("Range", "bytes=2-5")
			response := fixture.serve(request)

			if response.Code != http.StatusPartialContent || response.Body.String() != "emby" || fixture.upstreamCalls.Load() != 1 {
				t.Fatalf("response = %d body=%q upstream=%d", response.Code, response.Body.String(), fixture.upstreamCalls.Load())
			}
			assertSingleDecisionLog(t, fixture.logs.String(), "fallback", "direct_play", "provider_unavailable")
			assertLogContains(t, fixture.logs.String(), "fallbackTarget=emby", "localReason="+tc.reason)
		})
	}
}

// TestGatewayLocalMediaDisabledKeepsFallbackUnchanged 确认未配置本地源时回退日志与现状一致。
func TestGatewayLocalMediaDisabledKeepsFallbackUnchanged(t *testing.T) {
	fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrPersonalAccountMissing}, true)
	_ = fixture.gateway.localMedia.Close()
	fixture.gateway.localMedia = nil
	fixture.recordProof(1024)
	response := fixture.serve(newVideoRequest(http.MethodGet, fixtureLocalVideoRequest))

	if response.Body.String() != "emby" || fixture.upstreamCalls.Load() != 1 {
		t.Fatalf("response = %d body=%q", response.Code, response.Body.String())
	}
	assertSingleDecisionLog(t, fixture.logs.String(), "fallback", "direct_play", "personal_account_missing")
	assertLogOmits(t, fixture.logs.String(), "localReason=", "target=local", "sizeVerified=")
}

// TestGatewayLocalMediaSkippedWithoutProofOrOnTermination 确认无合法证明、请求终止时不读本地文件。
func TestGatewayLocalMediaSkippedWithoutProofOrOnTermination(t *testing.T) {
	t.Run("missing proof", func(t *testing.T) {
		directPlay := &fakeDirectPlayService{err: directplay.ErrPersonalAccountMissing}
		fixture := newLocalVideoFixture(t, directPlay, true)
		response := fixture.serve(newVideoRequest(http.MethodGet, fixtureLocalVideoRequest))
		if response.Body.String() != "emby" || len(directPlay.snapshot()) != 0 {
			t.Fatalf("response = %d body=%q", response.Code, response.Body.String())
		}
		assertSingleDecisionLog(t, fixture.logs.String(), "fallback", "proof", "playback_proof_missing")
		assertLogOmits(t, fixture.logs.String(), "localReason=", "target=local")
	})
	t.Run("non static request", func(t *testing.T) {
		fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrPersonalAccountMissing}, true)
		fixture.recordProof(1024)
		response := fixture.serve(newVideoRequest(http.MethodGet, "/emby/Videos/item-1/stream.mkv?MediaSourceId=source-1&PlaySessionId=session-1"))
		if response.Body.String() != "emby" {
			t.Fatalf("response = %d body=%q", response.Code, response.Body.String())
		}
		assertLogOmits(t, fixture.logs.String(), "localReason=", "target=local")
	})
	t.Run("request canceled", func(t *testing.T) {
		fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: context.Canceled}, true)
		fixture.recordProof(1024)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		response := fixture.serve(newVideoRequest(http.MethodGet, fixtureLocalVideoRequest).WithContext(ctx))
		if response.Code != statusClientClosedRequest || response.Body.Len() != 0 || fixture.upstreamCalls.Load() != 0 {
			t.Fatalf("response = %d body=%q", response.Code, response.Body.String())
		}
		assertSingleDecisionLog(t, fixture.logs.String(), "reject", "direct_play", "request_canceled")
		assertLogOmits(t, fixture.logs.String(), "target=local")
	})
}

// TestGatewayLocalMediaServesForRecoverableDirectPlayFailures 确认 DirectPlay 内部预算超时等可回退失败仍尝试本地。
func TestGatewayLocalMediaServesForRecoverableDirectPlayFailures(t *testing.T) {
	for _, err := range []error{directplay.ErrPlaybackResolveTimeout, directplay.ErrSourceReadTimeout, directplay.ErrHeadLeaseMissing} {
		t.Run(err.Error(), func(t *testing.T) {
			fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: err}, true)
			fixture.recordProof(1024)
			response := fixture.serve(newVideoRequest(http.MethodGet, fixtureLocalVideoRequest))
			if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), fixture.content) || fixture.upstreamCalls.Load() != 0 {
				t.Fatalf("response = %d len=%d upstream=%d", response.Code, response.Body.Len(), fixture.upstreamCalls.Load())
			}
			assertLogContains(t, fixture.logs.String(), "decision=local", "statusCode=200")
		})
	}
}

// TestGatewayLocalMediaServesWithoutDirectPlayService 确认 115 直链未启用时本地源独立生效。
func TestGatewayLocalMediaServesWithoutDirectPlayService(t *testing.T) {
	fixture := newLocalVideoFixture(t, nil, true)
	fixture.recordProof(1024)
	response := fixture.serve(newVideoRequest(http.MethodGet, fixtureLocalVideoRequest))
	if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), fixture.content) {
		t.Fatalf("response = %d len=%d", response.Code, response.Body.Len())
	}
	assertSingleDecisionLog(t, fixture.logs.String(), "local", "eligibility", "direct_play_disabled")
}

// TestGatewayLocalMediaHeadWithUnknownSize 确认 HEAD 只返回响应头，Size 未知时记录未核验。
func TestGatewayLocalMediaHeadWithUnknownSize(t *testing.T) {
	fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrHeadLeaseMissing}, true)
	fixture.recordProof(0)
	response := fixture.serve(newVideoRequest(http.MethodHead, fixtureLocalVideoRequest))
	if response.Code != http.StatusOK || response.Body.Len() != 0 || response.Header().Get("Content-Length") != "1024" {
		t.Fatalf("response = %d headers=%v body=%d", response.Code, response.Header(), response.Body.Len())
	}
	assertLogContains(t, fixture.logs.String(), "decision=local", "sizeVerified=false", "localResult=completed", "method=HEAD")
}

// TestGatewayLocalMediaRangeEdges 确认越界 Range 返回 416，多段 Range 返回 multipart。
func TestGatewayLocalMediaRangeEdges(t *testing.T) {
	fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrPersonalAccountMissing}, true)
	fixture.recordProof(1024)
	request := newVideoRequest(http.MethodGet, fixtureLocalVideoRequest)
	request.Header.Set("Range", "bytes=5000-")
	response := fixture.serve(request)
	if response.Code != http.StatusRequestedRangeNotSatisfiable || fixture.upstreamCalls.Load() != 0 {
		t.Fatalf("unsatisfiable response = %d", response.Code)
	}
	assertLogContains(t, fixture.logs.String(), "decision=local", "level=warn", "statusCode=416", "result=failure")

	fixture.logs.Reset()
	request = newVideoRequest(http.MethodGet, fixtureLocalVideoRequest)
	request.Header.Set("Range", "bytes=0-1,4-5")
	response = fixture.serve(request)
	if response.Code != http.StatusPartialContent || !strings.HasPrefix(response.Header().Get("Content-Type"), "multipart/byteranges") {
		t.Fatalf("multipart response = %d headers=%v", response.Code, response.Header())
	}
	assertLogContains(t, fixture.logs.String(), "statusCode=206", "localResult=completed")
}

// TestGatewayLocalMediaLogsInterruptedStream 确认响应头发出后写入失败时记录中断，不再回退 Emby。
func TestGatewayLocalMediaLogsInterruptedStream(t *testing.T) {
	fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrPersonalAccountMissing}, true)
	fixture.recordProof(1024)
	writer := &failingVideoWriter{header: http.Header{}}
	fixture.gateway.ServeHTTP(writer, newVideoRequest(http.MethodGet, fixtureLocalVideoRequest))
	if writer.status != http.StatusOK || fixture.upstreamCalls.Load() != 0 {
		t.Fatalf("status = %d upstream = %d", writer.status, fixture.upstreamCalls.Load())
	}
	assertLogContains(t, fixture.logs.String(), "decision=local", "level=warn", "result=failure", "localResult=interrupted")
}

// TestGatewayLocalMediaLogsReaderFromInterruption 确认底层快速复制中断仍记录失败且不重试上游。
func TestGatewayLocalMediaLogsReaderFromInterruption(t *testing.T) {
	fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrPersonalAccountMissing}, true)
	fixture.recordProof(1024)
	request := newVideoRequest(http.MethodGet, fixtureLocalVideoRequest)
	request.Header.Set("Range", "bytes=128-895")
	writer := &readerFromResponseWriter{
		ResponseRecorder: httptest.NewRecorder(),
		readFromErr:      errors.New("fixture stream interrupted"),
	}

	fixture.gateway.ServeHTTP(writer, request)

	if writer.readFromCalls != 1 || writer.Code != http.StatusPartialContent || !bytes.Equal(writer.Body.Bytes(), fixture.content[128:144]) {
		t.Fatalf("ReadFrom calls=%d response=%d bytes=%d", writer.readFromCalls, writer.Code, writer.Body.Len())
	}
	if fixture.upstreamCalls.Load() != 0 {
		t.Fatalf("unexpected Emby requests: %d", fixture.upstreamCalls.Load())
	}
	assertLogContains(t, fixture.logs.String(), "decision=local", "level=warn", "result=failure", "statusCode=206", "localResult=interrupted")
}

// TestGatewayLocalMediaKeepsSessionEventsDelegatedToLeases 锁定现有行为：本地播放后的事件仍按会话交给租约服务。
func TestGatewayLocalMediaKeepsSessionEventsDelegatedToLeases(t *testing.T) {
	fixture := newLocalVideoFixture(t, &fakeDirectPlayService{err: directplay.ErrProviderUnavailable}, true)
	fixture.recordProof(1024)
	if response := fixture.serve(newVideoRequest(http.MethodGet, fixtureLocalVideoRequest)); response.Code != http.StatusOK {
		t.Fatalf("video response = %d", response.Code)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	eventGateway := newVideoTestGateway(t, upstream.URL, &fakeTokenService{principal: fixturePrincipal()}, nil, nil, &bytes.Buffer{})
	eventGateway.proofs = fixture.gateway.proofs
	leases := &fakePlaybackSessionService{result: directplay.PlaybackSessionEventResult{Found: true}}
	eventGateway.playbackSessionService = leases
	request := httptest.NewRequest(http.MethodPost, "/Sessions/Playing/Progress", bytes.NewBufferString(
		`{"ItemId":"item-1","MediaSourceId":"source-1","PlaySessionId":"session-1","PositionTicks":42}`,
	))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(accessTokenHeader, fixtureAccessToken)
	response := httptest.NewRecorder()
	eventGateway.ServeHTTP(response, request)

	events := leases.snapshot()
	if response.Code != http.StatusNoContent || len(events) != 1 || events[0].PlaySessionID != "session-1" || !events[0].IsProgress {
		t.Fatalf("response = %d events = %+v", response.Code, events)
	}
}

// failingVideoWriter 在写入正文时失败，用于模拟响应头发出后的连接中断。
type failingVideoWriter struct {
	header http.Header
	status int
}

func (writer *failingVideoWriter) Header() http.Header { return writer.header }

func (writer *failingVideoWriter) WriteHeader(status int) {
	if writer.status == 0 {
		writer.status = status
	}
}

func (writer *failingVideoWriter) Write([]byte) (int, error) {
	writer.WriteHeader(http.StatusOK)
	return 0, errors.New("connection reset")
}
