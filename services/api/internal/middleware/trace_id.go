package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
	logpkg "github.com/konghang/ember/backend/internal/logging"
)

// TraceIDHeader 是 API 与 Bot 之间传递、并回写给调用方的 traceId 头。
const TraceIDHeader = "X-Request-Id"

// TraceID 为每个请求生成 traceId，写入请求上下文与响应头。
// 请求自带的头一律不采用，外部无法指定或伪造 traceId。
func TraceID() gin.HandlerFunc {
	return func(c *gin.Context) {
		setRequestTraceID(c, logpkg.NewTraceID())
		c.Next()
	}
}

// InternalTraceID 采用内部调用方传入的合法 traceId，必须挂在 InternalAuth 之后。
// 头缺失或不合法时沿用 TraceID 已生成的值。
func InternalTraceID() gin.HandlerFunc {
	return func(c *gin.Context) {
		if id := c.GetHeader(TraceIDHeader); logpkg.ValidTraceID(id) {
			setRequestTraceID(c, id)
		}
		c.Next()
	}
}

// Recovery 在 gin 原有 panic 记录之外补一行带 traceId 的日志，响应保持空 500。
// 这一行不重复 panic 值与堆栈，只用于从 traceId 定位到 gin 的 panic 记录。
func Recovery() gin.HandlerFunc {
	return gin.CustomRecovery(func(c *gin.Context, _ any) {
		path := c.FullPath()
		if path == "" {
			path = "unmatched"
		}
		logpkg.InfoCtx(c.Request.Context(), "[API] level=error code=request_panic method=%s path=%q",
			c.Request.Method, path)
		c.AbortWithStatus(http.StatusInternalServerError)
	})
}

func setRequestTraceID(c *gin.Context, id string) {
	c.Request = c.Request.WithContext(logpkg.WithTraceID(c.Request.Context(), id))
	c.Header(TraceIDHeader, id)
}
