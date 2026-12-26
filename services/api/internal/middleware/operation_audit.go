package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/services/audit"
)

// OperationAudit 在权限判断之前建立记录，拒绝请求也能关联到已认证的操作者。
func OperationAudit(source string) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.FullPath()
		name := strings.TrimSuffix(c.HandlerName(), "-fm")
		action := name[strings.LastIndex(name, ".")+1:]
		target := c.Param("id")
		if target == "" {
			target = c.Param("key")
		}
		if target == "" {
			target = c.Param("libraryId")
		}
		if target == "" {
			target = c.Param("deviceId")
		}
		resource := strings.TrimPrefix(strings.TrimPrefix(path, "/api/v1/internal/"), "/api/v1/")
		resource = strings.Split(strings.TrimPrefix(resource, "admin/"), "/")[0]
		ctx := audit.Begin(c.Request.Context(), source, action, resource, target)
		c.Request = c.Request.WithContext(ctx)
		e := audit.Entry(ctx)
		if source == "web" {
			p, _ := GetValidatedPrincipal(c)
			e.OperatorID = p.UserID
			e.OperatorName = c.GetString("username")
			e.OperatorRole = p.Role
			if IsOperator(c) {
				e.OperatorRole = "operator"
			}
			if c.GetString("authType") == "api_key" {
				e.Source = "api_key"
			}
		}
		// 只有管理请求会提供 Bot 操作者，自动任务和个人自助不会入库。
		defer func() {
			status := c.Writer.Status()
			if recovered := recover(); recovered != nil {
				audit.Save(ctx, http.StatusInternalServerError)
				panic(recovered)
			}
			// POST 查询和个人自助不属于管理写入，越权拒绝仍需记录。
			if status != http.StatusForbidden && (c.Request.Method == http.MethodGet || readOnlyOperation(path) || c.GetBool("p115QRReadOnly")) {
				return
			}
			audit.Save(ctx, status)
		}()
		c.Next()
	}
}

func readOnlyOperation(path string) bool {
	if strings.Contains(path, "/reject-request/") && !strings.HasSuffix(path, "/complete") {
		return true
	}
	switch path {
	case "/api/v1/internal/admin/users/search", "/api/v1/internal/telegram/group-bans/lookup", "/api/v1/admin/subscriptions/:id/manual-search", "/api/v1/admin/media-gaps/:id/search", "/api/v1/admin/rankings/preview", "/api/v1/admin/current/emby-binding":
		return true
	}
	return false
}
