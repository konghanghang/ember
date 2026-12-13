package app

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/gin-gonic/gin"
	logpkg "github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/middleware"
)

// useBaseMiddleware 注册全局中间件。traceId 必须最先生成，访问日志与 panic 记录才能带上它。
func useBaseMiddleware(r *gin.Engine) {
	r.Use(middleware.TraceID())
	r.Use(logpkg.GinAccessLogger())
	r.Use(middleware.Recovery())
}

// Start 装配并运行 API，收到终止信号后依次收尾 HTTP 请求、定时任务与外部连接。
func Start() error {
	r := gin.New()
	if err := configureTrustedProxies(r, os.Getenv(trustedProxiesEnv)); err != nil {
		log.Printf("[API] 启动失败：%v", err)
		return err
	}
	useBaseMiddleware(r)

	handlers, err := newAppHandlers()
	if err != nil {
		return err
	}
	if handlers.closer != nil {
		defer func() { _ = handlers.closer.Close() }()
	}
	registerRoutes(r, handlers)
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	listener, err := net.Listen("tcp", ":"+port)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// 首个信号后恢复默认处理，再次收到信号时立即退出
	context.AfterFunc(ctx, stop)
	defer initCronJobs()()

	log.Printf("🚀 Ember Go API 服务启动")
	log.Printf("📍 端口: %s", port)
	log.Printf("📚 API 文档: http://localhost:%s/health", port)
	log.Printf("✅ JWT 认证已启用")

	return serveAPI(ctx, newAPIServer(r), listener, apiShutdownTimeout)
}
