package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/services/permission"
)

func IsOperator(c *gin.Context) bool {
	p, ok := GetValidatedPrincipal(c)
	return ok && p.IsActive && p.Role == "user" && p.IsOperator
}

func RequirePermission(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, ok := GetValidatedPrincipal(c)
		if !ok || !p.IsActive || !permission.Allows(p.Role, p.IsOperator, action) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "无权执行此操作", "code": "permission_denied"})
			return
		}
		if IsOperator(c) {
			c.Request = c.Request.WithContext(permission.WithOperator(c.Request.Context(), p.UserID, ""))
		}
		c.Next()
	}
}

// AdminSessionOnly 在 AdminOnly 后限制任免及审计查询仅供管理员本人登录使用。
func AdminSessionOnly(c *gin.Context) {
	if c.GetString("authType") != "jwt" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "请使用管理员账号登录", "code": "permission_denied"})
		return
	}
	c.Next()
}
