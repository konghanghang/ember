package app

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

// startTestServer 在随机回环端口运行 serveAPI，不装配业务依赖。
func startTestServer(t *testing.T, handler http.HandlerFunc, timeout time.Duration) (string, context.CancelFunc, <-chan error) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	result := make(chan error, 1)
	go func() { result <- serveAPI(ctx, newAPIServer(handler), listener, timeout) }()
	return "http://" + listener.Addr().String(), cancel, result
}

// TestServeAPIWaitsForInFlightRequest 保护停机信号到达后在途请求仍能正常完成。
func TestServeAPIWaitsForInFlightRequest(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	url, cancel, result := startTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}, 5*time.Second)

	status := make(chan int, 1)
	go func() {
		resp, err := http.Get(url)
		if err != nil {
			status <- 0
			return
		}
		_ = resp.Body.Close()
		status <- resp.StatusCode
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		t.Fatalf("returned before request finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if got := <-status; got != http.StatusNoContent {
		t.Fatalf("status=%d", got)
	}
	if err := <-result; err != nil {
		t.Fatalf("serveAPI()=%v", err)
	}
}

// TestServeAPIForcesCloseAfterTimeout 保护卡住的请求不会无限阻塞停机。
func TestServeAPIForcesCloseAfterTimeout(t *testing.T) {
	started := make(chan struct{})
	url, cancel, result := startTestServer(t, func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}, 30*time.Millisecond)
	go func() {
		if resp, err := http.Get(url); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("timeout must be reported")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown blocked")
	}
}

// TestWaitForCron 覆盖任务已结束与超时两种停机路径。
func TestWaitForCron(t *testing.T) {
	done := make(chan struct{})
	if waitForCron(done, 10*time.Millisecond) {
		t.Fatal("running job must time out")
	}
	close(done)
	if !waitForCron(done, time.Second) {
		t.Fatal("finished job must not time out")
	}
}
