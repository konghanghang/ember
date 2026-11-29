package p115

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
)

const (
	cookieTransportMaxIdleConns        = 64
	cookieTransportMaxIdleConnsPerHost = 16
	cookieTransportIdleConnTimeout     = 90 * time.Second
	cookieTransportDialTimeout         = 5 * time.Second
	cookieTransportKeepAlive           = 30 * time.Second
	cookieTransportTLSHandshakeTimeout = 5 * time.Second
)

// ProxyURLProvider 读取当前 115 专用出口代理地址；返回空字符串表示直连。
type ProxyURLProvider func(ctx context.Context) (string, error)

// idleConnectionCloser 是代理切换时需要清理空闲连接的连接池最小能力。
type idleConnectionCloser interface {
	CloseIdleConnections()
}

var (
	cookieTransportOnce sync.Once
	cookieTransport     *http.Transport
	cookieProxyState    = &dynamicCookieProxy{}
)

// dynamicCookieProxy 为 115 专用连接池提供运行期代理热切换与空闲连接清理，
// 不修改全局 http.DefaultTransport 或 Emby 转发连接池。
type dynamicCookieProxy struct {
	mu          sync.Mutex
	provider    ProxyURLProvider
	initialized bool
	lastRaw     string
	transport   idleConnectionCloser
	logf        func(format string, args ...interface{})
}

// SetCookieProxyProvider 绑定或替换 115 专用连接池的运行期代理提供者，
// 并清理已有空闲连接以使新配置立即生效。未绑定或传入 nil 时 115 请求直连，
// 不读取 HTTP(S)_PROXY 等进程环境变量。
func SetCookieProxyProvider(provider ProxyURLProvider) {
	transport := sharedCookieTransport()
	cookieProxyState.setProvider(provider, transport)
}

func (p *dynamicCookieProxy) setProvider(provider ProxyURLProvider, transport idleConnectionCloser) {
	p.mu.Lock()
	p.provider = provider
	p.initialized = false
	p.lastRaw = ""
	if transport != nil {
		p.transport = transport
	}
	targetTransport := p.transport
	p.mu.Unlock()
	if targetTransport != nil {
		targetTransport.CloseIdleConnections()
	}
}

func (p *dynamicCookieProxy) bindTransport(transport idleConnectionCloser) {
	p.mu.Lock()
	p.transport = transport
	p.mu.Unlock()
}

// proxyForRequest 解析本次 115 请求应使用的代理地址；未绑定提供者时直连。
// 配置读取或解析失败返回 ErrProxyConfigUnavailable（同时满足 ErrProviderUnavailable），
// 不静默绕过代理；仅在配置变更时清理旧空闲连接并输出脱敏日志（不含账密）。
func (p *dynamicCookieProxy) proxyForRequest(req *http.Request) (*url.URL, error) {
	p.mu.Lock()
	provider := p.provider
	p.mu.Unlock()
	if provider == nil {
		return nil, nil
	}

	ctx := context.Background()
	if req != nil {
		ctx = req.Context()
	}
	raw, err := provider(ctx)
	if err != nil {
		return nil, proxyConfigError("read_failed")
	}
	raw = strings.TrimSpace(raw)
	var parsed *url.URL
	if raw != "" {
		parsed, err = url.Parse(raw)
		if err != nil || !parsed.IsAbs() || parsed.Host == "" {
			return nil, proxyConfigError("url_invalid")
		}
	}

	var toClose idleConnectionCloser
	changed := false
	p.mu.Lock()
	if !p.initialized {
		p.initialized = true
		p.lastRaw = raw
		if raw != "" {
			changed = true
		}
	} else if p.lastRaw != raw {
		p.lastRaw = raw
		toClose = p.transport
		changed = true
	}
	logf := p.logf
	p.mu.Unlock()

	if toClose != nil {
		toClose.CloseIdleConnections()
	}
	if changed {
		if logf == nil {
			logf = logging.Infof
		}
		logf("[P115] level=info code=proxy_config_updated enabled=%t target=%q", parsed != nil, redactProxyURL(parsed))
	}
	return parsed, nil
}

// proxyConfigError 返回仅含固定原因的代理配置错误，同时保留 ErrProviderUnavailable 的回退语义。
func proxyConfigError(reason string) error {
	return fmt.Errorf("%w: %s: %w", ErrProxyConfigUnavailable, reason, ErrProviderUnavailable)
}

// redactProxyURL 仅保留代理协议与主机端口，绝不暴露用户名、密码或查询参数。
func redactProxyURL(parsed *url.URL) string {
	if parsed == nil {
		return "direct"
	}
	return strings.ToLower(parsed.Scheme) + "://" + parsed.Host
}

// sharedCookieTransport returns one process-wide 115 connection pool. The
// Cookie provider, adapter and validator all talk to the same few 115 hosts;
// the default transport keeps only two idle connections per host, so
// concurrent playback starts would otherwise keep re-dialing TLS.
func sharedCookieTransport() *http.Transport {
	cookieTransportOnce.Do(func() {
		cookieTransport = newCookieTransportWithProxy(cookieProxyState)
	})
	return cookieTransport
}

// newCookieTransport clones the standard transport to keep HTTP/2 behavior,
// and bounds only connection setup, never a response body read.
func newCookieTransport() *http.Transport {
	return newCookieTransportWithProxy(&dynamicCookieProxy{})
}

// newCookieTransportWithProxy 构建 115 专用连接池，代理只由 proxyState 的后台配置决定。
func newCookieTransportWithProxy(proxyState *dynamicCookieProxy) *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{}
	}
	transport := base.Clone()
	transport.Proxy = proxyState.proxyForRequest
	transport.MaxIdleConns = cookieTransportMaxIdleConns
	transport.MaxIdleConnsPerHost = cookieTransportMaxIdleConnsPerHost
	transport.IdleConnTimeout = cookieTransportIdleConnTimeout
	transport.DialContext = (&net.Dialer{
		Timeout: cookieTransportDialTimeout, KeepAlive: cookieTransportKeepAlive,
	}).DialContext
	transport.TLSHandshakeTimeout = cookieTransportTLSHandshakeTimeout
	transport.ForceAttemptHTTP2 = true
	transport.DisableKeepAlives = false
	if transport.TLSClientConfig != nil {
		transport.TLSClientConfig.InsecureSkipVerify = false
	}
	proxyState.bindTransport(transport)
	return transport
}
