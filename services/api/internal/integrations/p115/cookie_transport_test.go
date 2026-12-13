package p115

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
)

// TestCookieHTTPClientsShareBoundedTransport keeps every Cookie client on one
// owned pool with more than the default two idle connections per 115 host,
// without changing timeout or the fail-closed redirect policy.
func TestCookieHTTPClientsShareBoundedTransport(t *testing.T) {
	first, second := newCookieHTTPClient(), newCookieHTTPClient()
	transport, ok := first.Transport.(*http.Transport)
	if !ok || transport == nil || second.Transport != first.Transport {
		t.Fatalf("cookie clients transport = %T / shared=%t", first.Transport, second.Transport == first.Transport)
	}
	if transport == http.DefaultTransport {
		t.Fatal("cookie clients must not mutate or reuse the global transport")
	}
	if transport.MaxIdleConnsPerHost != cookieTransportMaxIdleConnsPerHost || transport.DisableKeepAlives || transport.Proxy == nil {
		t.Fatalf("transport idlePerHost=%d keepAlivesDisabled=%t proxy=%t",
			transport.MaxIdleConnsPerHost, transport.DisableKeepAlives, transport.Proxy != nil)
	}
	if transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("cookie transport must verify TLS")
	}
	// 跨区部署下冷建连需多次远程往返，空闲连接需跨越数分钟的起播间隔。
	if transport.IdleConnTimeout != 5*time.Minute {
		t.Fatalf("transport idleConnTimeout=%s, want 5m", transport.IdleConnTimeout)
	}
	if first.Timeout != cookieHTTPClientTimeout || first.CheckRedirect == nil {
		t.Fatalf("client timeout=%s redirectPolicy=%t", first.Timeout, first.CheckRedirect != nil)
	}
}

func TestDynamicCookieProxySwitchesAndFailsClosed(t *testing.T) {
	proxyState := &dynamicCookieProxy{}
	transport := newCookieTransportWithProxy(proxyState)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://webapi.115.com/files/search", nil)
	if err != nil {
		t.Fatalf("http.NewRequestWithContext() error = %v", err)
	}

	current := "socks5h://user:top-secret@127.0.0.1:1080"
	var providerErr error
	proxyState.setProvider(func(context.Context) (string, error) {
		if providerErr != nil {
			return "", providerErr
		}
		return current, nil
	}, transport)

	got, err := transport.Proxy(req)
	if err != nil || got == nil || got.String() != current {
		t.Fatalf("Proxy(configured) = %v, %v; want %s", got, err, current)
	}

	// 清空配置后立即切换为直连。
	current = ""
	got, err = transport.Proxy(req)
	if err != nil || got != nil {
		t.Fatalf("Proxy(cleared) = %v, %v; want nil, nil", got, err)
	}

	// 配置读取失败时 fail-closed，不静默绕过代理且不泄露敏感信息。
	providerErr = errors.New("db unavailable: top-secret")
	got, err = transport.Proxy(req)
	if !errors.Is(err, ErrProxyConfigUnavailable) || !errors.Is(err, ErrProviderUnavailable) || got != nil {
		t.Fatalf("Proxy(error) = %v, %v; want ErrProxyConfigUnavailable", got, err)
	}
	if strings.Contains(err.Error(), "top-secret") {
		t.Fatalf("Proxy(error) leaked secret: %v", err)
	}

	// 脱敏输出只保留协议与主机端口。
	parsed, _ := url.Parse("http://user:top-secret@proxy.example.com:7890")
	if redacted := redactProxyURL(parsed); redacted != "http://proxy.example.com:7890" {
		t.Fatalf("redactProxyURL() = %q", redacted)
	}
}

// countingIdleCloser 记录代理切换时空闲连接清理次数。
type countingIdleCloser struct {
	mu    sync.Mutex
	count int
}

func (c *countingIdleCloser) CloseIdleConnections() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.count++
}

func (c *countingIdleCloser) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.count
}

// TestDynamicCookieProxyClosesIdleConnectionsAndLogsRedactedOnChange 锁定配置变化时
// 才清理空闲连接并输出一次脱敏日志，配置不变时不重复清理或刷日志。
func TestDynamicCookieProxyClosesIdleConnectionsAndLogsRedactedOnChange(t *testing.T) {
	closer := &countingIdleCloser{}
	var logs []string
	proxyState := &dynamicCookieProxy{logf: func(ctx context.Context, format string, args ...interface{}) {
		if got := logging.TraceID(ctx); got != "proxy-test" {
			t.Errorf("proxy traceId=%q, want proxy-test", got)
		}
		logs = append(logs, fmt.Sprintf(format, args...))
	}}
	current := "http://user:top-secret@proxy.example.com:7890"
	proxyState.setProvider(func(context.Context) (string, error) { return current, nil }, closer)
	if closer.calls() != 1 {
		t.Fatalf("setProvider closeIdle calls = %d, want 1", closer.calls())
	}
	req, err := http.NewRequestWithContext(logging.WithTraceID(t.Context(), "proxy-test"), http.MethodGet, "https://webapi.115.com/files", nil)
	if err != nil {
		t.Fatalf("http.NewRequestWithContext() error = %v", err)
	}

	if _, err := proxyState.proxyForRequest(req); err != nil {
		t.Fatalf("first proxyForRequest() error = %v", err)
	}
	if _, err := proxyState.proxyForRequest(req); err != nil {
		t.Fatalf("repeat proxyForRequest() error = %v", err)
	}
	if closer.calls() != 1 || len(logs) != 1 {
		t.Fatalf("unchanged config closeIdle=%d logs=%d, want 1 and 1", closer.calls(), len(logs))
	}

	current = "socks5h://other:also-secret@10.0.0.2:1080"
	if _, err := proxyState.proxyForRequest(req); err != nil {
		t.Fatalf("switched proxyForRequest() error = %v", err)
	}
	current = ""
	if _, err := proxyState.proxyForRequest(req); err != nil {
		t.Fatalf("cleared proxyForRequest() error = %v", err)
	}
	if closer.calls() != 3 || len(logs) != 3 {
		t.Fatalf("switch/clear closeIdle=%d logs=%d, want 3 and 3", closer.calls(), len(logs))
	}
	wantTargets := []string{`"http://proxy.example.com:7890"`, `"socks5h://10.0.0.2:1080"`, `"direct"`}
	for i, line := range logs {
		if !strings.Contains(line, "code=proxy_config_updated") || !strings.Contains(line, "target="+wantTargets[i]) {
			t.Fatalf("log[%d] = %q, want target %s", i, line, wantTargets[i])
		}
		for _, secret := range []string{"top-secret", "also-secret", "user:", "other:"} {
			if strings.Contains(line, secret) {
				t.Fatalf("log[%d] leaked %q: %q", i, secret, line)
			}
		}
	}
}

// TestDynamicCookieProxyIgnoresEnvironmentProxy 锁定 115 连接池只认后台配置：
// 未绑定提供者或配置为空时直连，不读取 HTTP(S)_PROXY。
func TestDynamicCookieProxyIgnoresEnvironmentProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://env-proxy.invalid:3128")
	t.Setenv("HTTP_PROXY", "http://env-proxy.invalid:3128")
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://webapi.115.com/files", nil)
	if err != nil {
		t.Fatalf("http.NewRequestWithContext() error = %v", err)
	}

	unbound := newCookieTransportWithProxy(&dynamicCookieProxy{})
	if got, err := unbound.Proxy(req); err != nil || got != nil {
		t.Fatalf("unbound Proxy() = %v, %v; want direct", got, err)
	}

	proxyState := &dynamicCookieProxy{logf: func(context.Context, string, ...interface{}) {}}
	bound := newCookieTransportWithProxy(proxyState)
	proxyState.setProvider(func(context.Context) (string, error) { return "", nil }, bound)
	if got, err := bound.Proxy(req); err != nil || got != nil {
		t.Fatalf("empty config Proxy() = %v, %v; want direct", got, err)
	}
}

// TestCookieAdapterPreservesProxyConfigSentinel 证明代理配置故障穿过观测层后
// 仍可被识别为 ErrProxyConfigUnavailable，同时保留 ErrProviderUnavailable 回退语义。
func TestCookieAdapterPreservesProxyConfigSentinel(t *testing.T) {
	for _, test := range []struct {
		name     string
		provider ProxyURLProvider
	}{
		{"read failed", func(context.Context) (string, error) { return "", errors.New("decrypt failed: top-secret") }},
		{"invalid url", func(context.Context) (string, error) { return "not a proxy url", nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			proxyState := &dynamicCookieProxy{logf: func(context.Context, string, ...interface{}) {}}
			transport := newCookieTransportWithProxy(proxyState)
			proxyState.setProvider(test.provider, transport)
			client := &http.Client{Transport: transport, Timeout: cookieHTTPClientTimeout}
			adapter, err := newCookieHTTPAdapter(client, "https://provider.test/app/uploadinfo", "https://provider.test/files/shasearch", "https://provider.test/4.0/initupload.php")
			if err != nil {
				t.Fatalf("newCookieHTTPAdapter() error = %v", err)
			}

			_, err = adapter.GetUploadInfo(context.Background(), fixtureCredential())
			if !errors.Is(err, ErrProxyConfigUnavailable) || !errors.Is(err, ErrProviderUnavailable) {
				t.Fatalf("GetUploadInfo() error = %v, want proxy config sentinel and provider unavailable", err)
			}
			if strings.Contains(err.Error(), "top-secret") || strings.Contains(err.Error(), "not a proxy url") {
				t.Fatalf("proxy config error leaked raw value: %v", err)
			}
			if _, reason, _ := FailureDiagnostic(err); reason != "proxy_config_unavailable" {
				t.Fatalf("FailureDiagnostic reason = %q, want proxy_config_unavailable", reason)
			}
		})
	}
}
