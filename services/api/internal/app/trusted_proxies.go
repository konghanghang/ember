package app

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/gin-gonic/gin"
)

const trustedProxiesEnv = "TRUSTED_PROXIES"

// defaultTrustedProxies 覆盖同机反代与容器私有网络。
var defaultTrustedProxies = []string{
	"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "::1/128", "fc00::/7",
}

// configureTrustedProxies 限定可采信 X-Forwarded-For 的来源；raw 非空时完整替换默认值，非法配置返回错误。
func configureTrustedProxies(router *gin.Engine, raw string) error {
	proxies, source := defaultTrustedProxies, "default"
	if strings.TrimSpace(raw) != "" {
		proxies, source = nil, trustedProxiesEnv
		for _, item := range strings.Split(raw, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				return fmt.Errorf("%s 配置无效: %w", trustedProxiesEnv, errors.New("存在空条目"))
			}
			proxies = append(proxies, item)
		}
	}
	if err := router.SetTrustedProxies(proxies); err != nil {
		return fmt.Errorf("%s 配置无效: %w", trustedProxiesEnv, err)
	}
	log.Printf("[API] 可信代理已加载 source=%s count=%d", source, len(proxies))
	return nil
}
