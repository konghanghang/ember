package playbackgateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

const (
	maxDebugQueryLength       = 1024
	maxDebugHeaderValueLength = 160
	maxDebugBodyKeysCount     = 24
)

// isSensitiveDebugQueryKey 识别不得以明文写入日志的查询参数键名。
func isSensitiveDebugQueryKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "api_key", "x-emby-token", "token", "access_token", "password", "pw", "cookie", "authorization", "playsessionid":
		return true
	default:
		return false
	}
}

// sanitizeDebugQuery 输出按键排序且已脱敏的完整 query 参数，便于 debug 排查客户端入参。
func sanitizeDebugQuery(rawURL *url.URL) string {
	if rawURL == nil || rawURL.RawQuery == "" {
		return ""
	}
	values := rawURL.Query()
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if isSensitiveDebugQueryKey(k) {
			parts = append(parts, k+"=[REDACTED]")
			continue
		}
		for _, v := range values[k] {
			parts = append(parts, k+"="+v)
		}
	}
	joined, _ := boundedRequestLogValue(strings.Join(parts, "&"), maxDebugQueryLength)
	return joined
}

// inspectDebugBodySummary 仅提取请求体的形状与顶层 JSON 字段名列表，绝不输出任何原始字段值，防止凭据泄露。
func inspectDebugBodySummary(body []byte) (shape string, keys string) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return "empty", ""
	}
	if !bytes.HasPrefix(trimmed, []byte("{")) {
		if json.Valid(trimmed) {
			return "json_other", ""
		}
		return "non_json", ""
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return "invalid_json", ""
	}
	names := make([]string, 0, len(obj))
	for k := range obj {
		names = append(names, k)
	}
	sort.Strings(names)
	if len(names) > maxDebugBodyKeysCount {
		names = append(names[:maxDebugBodyKeysCount], "...")
	}
	return "json_object", strings.Join(names, ",")
}

// logRequestParamsDebug 仅在 LOG_LEVEL=debug 下输出脱敏后的请求参数、关键头与正文结构，
// 协助排查不同 Emby 客户端协议差异，不输出任何 Token、Cookie 或原始正文字符串值。
func (gateway *Gateway) logRequestParamsDebug(request *http.Request, route string, body []byte) {
	if gateway == nil || request == nil || !gateway.isDebugEnabled() {
		return
	}
	pathValue, _ := boundedRequestLogValue(request.URL.Path, maxDebugHeaderValueLength)
	contentType, _ := boundedRequestLogValue(request.Header.Get("Content-Type"), maxDebugHeaderValueLength)
	contentEncoding, _ := boundedRequestLogValue(request.Header.Get("Content-Encoding"), 64)
	rangeHeader, _ := boundedRequestLogValue(request.Header.Get("Range"), 64)
	userAgent, _ := boundedRequestLogValue(request.Header.Get("User-Agent"), maxDebugHeaderValueLength)
	bodyShape, bodyKeys := inspectDebugBodySummary(body)

	gateway.debugf(
		"[PlaybackGateway] level=debug code=request_params_debug requestId=%s route=%s method=%s path=%q query=%q contentType=%q contentEncoding=%q contentLength=%d range=%q userAgent=%q bodyLen=%d bodyShape=%s bodyKeys=%q",
		diagnosticRequestID(request.Context()),
		route,
		request.Method,
		pathValue,
		sanitizeDebugQuery(request.URL),
		contentType,
		contentEncoding,
		request.ContentLength,
		rangeHeader,
		userAgent,
		len(body),
		bodyShape,
		bodyKeys,
	)
}
