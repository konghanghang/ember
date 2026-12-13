package httpx

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	logpkg "github.com/konghang/ember/backend/internal/logging"
)

// InternalError 把内部 / 上游错误统一回写为对客户端不暴露细节的 500 响应。
// 完整 err 仅记录在服务端日志中，并带上请求上下文里的 traceId。
//
// 客户端响应固定为 {"error": "上游服务暂不可用"}，避免把 wrap 链中的 URL / api_key / 上游响应体外泄。
func InternalError(c *gin.Context, err error) {
	if err != nil {
		var requestCtx context.Context
		if c != nil && c.Request != nil {
			requestCtx = c.Request.Context()
		}
		logpkg.InfoCtx(requestCtx, "[Internal] err=%v", err)
	}

	if c != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "上游服务暂不可用"})
	}
}
