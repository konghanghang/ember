package config

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

const (
	// P115ProxyURLKey 是仅作用于 115 专用连接池的数据库托管出口代理配置键。
	P115ProxyURLKey    = "P115_PROXY_URL"
	maxP115ProxyURLLen = 2048
)

// P115ProxyURL 通过短缓存读取 115 专用出口代理地址。
// 未配置或显式保存为空值时返回空字符串表示直连；数据库解密或校验失败时返回错误，不静默绕过代理。
func (s *ConfigService) P115ProxyURL(ctx context.Context) (string, error) {
	def, ok := getConfigDefinitionMap()[P115ProxyURLKey]
	if !ok {
		return "", ErrConfigNotFound
	}
	settingsMap, err := s.loadGatewayRuntimeSetting(ctx, P115ProxyURLKey)
	if err != nil {
		return "", err
	}
	setting, found := settingsMap[P115ProxyURLKey]
	if !found {
		return "", nil
	}
	raw, err := s.decodeStoredValue(def, setting)
	if err != nil {
		return "", err
	}
	normalized, err := normalizeP115ProxyURL(raw)
	if err != nil {
		return "", wrapConfigValidationError(err)
	}
	return normalized, nil
}

// normalizeP115ProxyURL 校验并规范化 115 出口代理地址，支持空值（恢复直连）以及
// http/https/socks5/socks5h 绝对代理地址；错误消息不包含原始 URL 或认证凭证。
func normalizeP115ProxyURL(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > maxP115ProxyURLLen || strings.ContainsAny(trimmed, " \t\r\n") {
		return "", errors.New("115 代理地址格式无效")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || !parsed.IsAbs() || parsed.Opaque != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("115 代理地址必须是完整的代理 URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", errors.New("115 代理协议仅支持 http、https、socks5 或 socks5h")
	}
	if strings.TrimSpace(parsed.Hostname()) == "" {
		return "", errors.New("115 代理地址缺少主机名")
	}
	portValue := parsed.Port()
	if portValue == "" {
		return "", errors.New("115 代理地址必须显式指定端口")
	}
	port, err := strconv.Atoi(portValue)
	if err != nil || port < 1 || port > 65535 {
		return "", errors.New("115 代理端口必须在 1-65535 之间")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", errors.New("115 代理地址不能包含路径")
	}
	parsed.Scheme = scheme
	parsed.Path = ""
	parsed.RawPath = ""
	return parsed.String(), nil
}
