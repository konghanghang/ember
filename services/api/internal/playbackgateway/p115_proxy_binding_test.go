package playbackgateway

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/config"
	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"gorm.io/gorm"
)

// TestRuntimeBindsP115ProxyProviderDuringAssembly 锁定生产装配在组装 DirectPlay 前
// 把运行期 P115_PROXY_URL 读取方法绑定到 115 专用连接池。
func TestRuntimeBindsP115ProxyProviderDuringAssembly(t *testing.T) {
	var bound p115integration.ProxyURLProvider
	bindCalls := 0
	previousBind, previousBuild := bindCookieProxyProvider, buildProductionDirectPlayService
	t.Cleanup(func() { bindCookieProxyProvider, buildProductionDirectPlayService = previousBind, previousBuild })
	bindCookieProxyProvider = func(provider p115integration.ProxyURLProvider) {
		bindCalls++
		bound = provider
	}
	buildProductionDirectPlayService = func(*gorm.DB, string, string, string, *time.Location) (DirectPlayService, PlaybackSessionService, io.Closer, error) {
		if bindCalls != 1 {
			t.Fatalf("DirectPlay assembled before proxy binding: bindCalls=%d", bindCalls)
		}
		return &fakeDirectPlayService{}, nil, nil, nil
	}

	settings := validRuntimeSettings()
	settings[config.P115ProxyURLKey] = "socks5h://127.0.0.1:1080"
	if _, err := NewProductionRuntime(context.Background(), runtimeEnvironment(nil), ProductionDependencies{
		Database: &gorm.DB{}, Settings: settings, Logger: log.New(&bytes.Buffer{}, "", 0),
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return transferIntentHTTPResponse(request, http.StatusOK, `{"Id":"server-1","Version":"4.9.3.0","ServerName":"Fixture"}`), nil
		}),
	}); err != nil {
		t.Fatalf("NewProductionRuntime() error = %v", err)
	}
	if bindCalls != 1 || bound == nil {
		t.Fatalf("proxy provider bindCalls=%d bound=%t, want exactly one binding", bindCalls, bound != nil)
	}
	got, err := bound(context.Background())
	if err != nil || got != "socks5h://127.0.0.1:1080" {
		t.Fatalf("bound provider = %q, %v; want runtime settings value", got, err)
	}
}

// TestEmbyTransportIgnoresP115ProxyConfig 锁定 115 专用代理只作用于 p115 连接池，
// Emby 转发连接池与全局默认连接池在 P115_PROXY_URL 生效时仍保持直连。
func TestEmbyTransportIgnoresP115ProxyConfig(t *testing.T) {
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(key, "")
	}
	providerCalls := 0
	p115integration.SetCookieProxyProvider(func(context.Context) (string, error) {
		providerCalls++
		return "http://p115-proxy.invalid:7890", nil
	})
	t.Cleanup(func() { p115integration.SetCookieProxyProvider(nil) })

	emby := newEmbyTransport()
	t.Cleanup(emby.CloseIdleConnections)
	for _, target := range []string{"http://emby.invalid:8096/Items", "https://emby.invalid/Videos/1/stream"} {
		request, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("http.NewRequest() error = %v", err)
		}
		if proxy, err := emby.Proxy(request); err != nil || proxy != nil {
			t.Fatalf("Emby transport proxy for %s = %v, %v; want direct", target, proxy, err)
		}
		if base, ok := http.DefaultTransport.(*http.Transport); ok && base.Proxy != nil {
			if proxy, err := base.Proxy(request); err != nil || proxy != nil {
				t.Fatalf("default transport proxy for %s = %v, %v; want direct", target, proxy, err)
			}
		}
	}
	if providerCalls != 0 {
		t.Fatalf("Emby transport consulted P115 proxy provider %d times", providerCalls)
	}
}
