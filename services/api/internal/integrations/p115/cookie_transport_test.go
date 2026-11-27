package p115

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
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
	if !errors.Is(err, ErrProviderUnavailable) || got != nil {
		t.Fatalf("Proxy(error) = %v, %v; want ErrProviderUnavailable", got, err)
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
