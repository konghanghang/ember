package config

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/konghang/ember/backend/internal/models"
)

func TestP115ProxyURLDefinitionAndValidation(t *testing.T) {
	def, ok := getConfigDefinitionMap()[P115ProxyURLKey]
	if !ok {
		t.Fatalf("missing config definition %s", P115ProxyURLKey)
	}
	if def.Group != ConfigGroupMedia || !def.Editable || !def.Sensitive || !def.AllowEmpty || !def.DisableEnvFallback || def.Type != ConfigValueSecret {
		t.Fatalf("unexpected %s definition: %+v", P115ProxyURLKey, def)
	}

	validCases := []struct {
		input string
		want  string
	}{
		{input: "", want: ""},
		{input: "   ", want: ""},
		{input: "HTTP://127.0.0.1:7890/", want: "http://127.0.0.1:7890"},
		{input: "https://proxy.example.com:8443", want: "https://proxy.example.com:8443"},
		{input: "socks5://user:pass@10.0.0.2:1080", want: "socks5://user:pass@10.0.0.2:1080"},
		{input: "socks5h://proxy.internal:1080", want: "socks5h://proxy.internal:1080"},
	}
	for _, tc := range validCases {
		got, err := normalizeP115ProxyURL(tc.input)
		if err != nil {
			t.Fatalf("normalizeP115ProxyURL(%q) error = %v", tc.input, err)
		}
		if got != tc.want {
			t.Fatalf("normalizeP115ProxyURL(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}

	invalidCases := []string{
		"ftp://127.0.0.1:21",
		"http://127.0.0.1",
		"http://127.0.0.1:70000",
		"http://127.0.0.1:7890/path",
		"http://user:super-secret@127.0.0.1:7890?token=secret",
		"127.0.0.1:7890",
		"http://127.0.0.1:7890\r\nX-Test: 1",
	}
	for _, raw := range invalidCases {
		_, err := normalizeP115ProxyURL(raw)
		if err == nil {
			t.Fatalf("normalizeP115ProxyURL(%q) unexpectedly succeeded", raw)
		}
		if strings.Contains(err.Error(), "super-secret") || strings.Contains(err.Error(), "token=secret") {
			t.Fatalf("validation error leaked secret: %v", err)
		}
	}
}

func TestP115ProxyURLRuntimeCacheDecryptsAndHandlesEmpty(t *testing.T) {
	resetSettingsCacheForTest()
	t.Cleanup(resetSettingsCacheForTest)

	const encryptionKey = "0123456789abcdef0123456789abcdef"
	service := &ConfigService{encryptionKey: encryptionKey}
	encryptedProxy, err := service.encrypt("socks5h://user:secret@127.0.0.1:1080")
	if err != nil {
		t.Fatalf("encrypt() error = %v", err)
	}
	encryptedEmpty, err := service.encrypt("")
	if err != nil {
		t.Fatalf("encrypt(empty) error = %v", err)
	}

	loads := 0
	var current map[string]models.Setting
	service.loadSettingRecords = func(keys []string) (map[string]models.Setting, error) {
		loads++
		if len(keys) != 1 || keys[0] != P115ProxyURLKey {
			t.Fatalf("unexpected keys: %v", keys)
		}
		return current, nil
	}

	// 未配置时默认直连。
	current = map[string]models.Setting{}
	got, err := service.P115ProxyURL(context.Background())
	if err != nil || got != "" {
		t.Fatalf("missing setting P115ProxyURL() = %q, %v; want empty", got, err)
	}

	// 失效缓存后读取加密配置并命中短缓存。
	InvalidateCachedSetting(P115ProxyURLKey)
	current = map[string]models.Setting{
		P115ProxyURLKey: {Key: P115ProxyURLKey, Value: encryptedProxy, IsEncrypted: true},
	}
	got, err = service.P115ProxyURL(context.Background())
	if err != nil || got != "socks5h://user:secret@127.0.0.1:1080" {
		t.Fatalf("encrypted P115ProxyURL() = %q, %v", got, err)
	}
	before := loads
	got, err = service.P115ProxyURL(context.Background())
	if err != nil || got != "socks5h://user:secret@127.0.0.1:1080" || loads != before {
		t.Fatalf("cached P115ProxyURL() = %q, %v, loads=%d (want %d)", got, err, loads, before)
	}

	// 清空保存为空串时返回直连。
	InvalidateCachedSetting(P115ProxyURLKey)
	current = map[string]models.Setting{
		P115ProxyURLKey: {Key: P115ProxyURLKey, Value: encryptedEmpty, IsEncrypted: true},
	}
	got, err = service.P115ProxyURL(context.Background())
	if err != nil || got != "" {
		t.Fatalf("cleared P115ProxyURL() = %q, %v; want empty", got, err)
	}

	// 取消上下文时不再加载。
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.P115ProxyURL(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled P115ProxyURL() error = %v, want context.Canceled", err)
	}
}
