package app

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestConfigureTrustedProxiesResolvesClientIP 覆盖直连伪造、容器内 nginx 与 CDN 转发链路的来源识别。
func TestConfigureTrustedProxiesResolvesClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name, raw, remote, forwarded, want string
	}{
		{"direct spoof ignored", "", "203.0.113.5:1000", "198.51.100.9", "203.0.113.5"},
		{"nginx appended client wins over spoof", "", "172.18.0.3:1000", "198.51.100.9, 203.0.113.5", "203.0.113.5"},
		{"tunnel through private hops", "", "172.18.0.3:1000", "203.0.113.5, 172.18.0.4", "203.0.113.5"},
		{"cdn edge not trusted by default", "", "172.18.0.3:1000", "203.0.113.5, 192.0.2.10", "192.0.2.10"},
		{"configured cdn range skipped", "172.16.0.0/12, 192.0.2.0/24", "172.18.0.3:1000", "198.51.100.9, 203.0.113.5, 192.0.2.10", "203.0.113.5"},
		{"configuration replaces defaults", "192.0.2.0/24", "172.18.0.3:1000", "203.0.113.5", "172.18.0.3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			if err := configureTrustedProxies(router, tc.raw); err != nil {
				t.Fatal(err)
			}
			var got string
			router.GET("/", func(c *gin.Context) { got = c.ClientIP() })
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remote
			req.Header.Set("X-Forwarded-For", tc.forwarded)
			router.ServeHTTP(httptest.NewRecorder(), req)
			if got != tc.want {
				t.Fatalf("ClientIP=%s, want %s", got, tc.want)
			}
		})
	}
}

// TestConfigureTrustedProxiesRejectsInvalid 保护错误配置不会静默放宽信任范围。
func TestConfigureTrustedProxiesRejectsInvalid(t *testing.T) {
	for _, raw := range []string{"not-an-ip", "10.0.0.0/99", "10.0.0.0/8,,127.0.0.1", ","} {
		if err := configureTrustedProxies(gin.New(), raw); err == nil {
			t.Fatalf("raw=%q must be rejected", raw)
		}
	}
}
