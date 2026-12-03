package app

import (
	"log"
	"os"

	"github.com/gin-gonic/gin"
	logpkg "github.com/konghang/ember/backend/internal/logging"
)

func Start() error {
	r := gin.New()
	if err := configureTrustedProxies(r, os.Getenv(trustedProxiesEnv)); err != nil {
		log.Printf("[API] 启动失败：%v", err)
		return err
	}
	r.Use(logpkg.GinAccessLogger())
	r.Use(gin.Recovery())

	handlers, err := newAppHandlers()
	if err != nil {
		return err
	}
	if handlers.closer != nil {
		defer func() { _ = handlers.closer.Close() }()
	}
	registerRoutes(r, handlers)
	defer initCronJobs()()

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("🚀 Ember Go API 服务启动")
	log.Printf("📍 端口: %s", port)
	log.Printf("📚 API 文档: http://localhost:%s/health", port)
	log.Printf("✅ JWT 认证已启用")

	return r.Run(":" + port)
}
