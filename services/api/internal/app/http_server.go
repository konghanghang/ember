package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

// 两段收尾时限之和须小于 Compose 的 30 秒 stop_grace_period。
const (
	apiReadHeaderTimeout   = 5 * time.Second
	apiIdleTimeout         = 60 * time.Second
	apiShutdownTimeout     = 10 * time.Second
	apiCronShutdownTimeout = 10 * time.Second
)

// newAPIServer 创建带请求头与空闲超时的 HTTP Server；不限制处理时长，保留长耗时后台操作。
func newAPIServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: apiReadHeaderTimeout,
		IdleTimeout:       apiIdleTimeout,
	}
}

// serveAPI 持续服务直到 ctx 结束，随后停止接收新请求并等待在途请求；超过时限时强制关闭连接。
func serveAPI(ctx context.Context, server *http.Server, listener net.Listener, shutdownTimeout time.Duration) error {
	serveResult := make(chan error, 1)
	go func() { serveResult <- server.Serve(listener) }()

	select {
	case err := <-serveResult:
		return err
	case <-ctx.Done():
	}

	log.Printf("[API] code=shutdown_started timeout=%s", shutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	shutdownErr := server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		_ = server.Close()
	}
	if err := <-serveResult; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if shutdownErr != nil {
		return fmt.Errorf("等待在途请求结束失败: %w", shutdownErr)
	}
	log.Printf("[API] code=shutdown_completed")
	return nil
}

// waitForCron 在时限内等待运行中的任务结束，超时后不再阻塞进程退出。
func waitForCron(done <-chan struct{}, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		log.Printf("[Cron] 停机等待超时，仍有任务未结束 timeout=%s", timeout)
		return false
	}
}
