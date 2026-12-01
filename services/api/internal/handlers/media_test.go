package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	mediapkg "github.com/konghang/ember/backend/internal/services/media"
)

// 关键约定：emby 未配置时三个 dashboard 接口必须返回 200 + configured:false，而不是 500。
// 这是首启场景下避免前端 toast 风暴的协议契约（参见 docs/reference/api-response-standard.md）。

func TestMediaHandlerGetEmbyConfigReturnsUnconfiguredStateWhenEmbyMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := &MediaHandler{
		isEmbyConfigured: func() bool { return false },
	}

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/emby/config", nil)
	handler.GetEmbyConfig(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}

	var resp struct {
		Success    bool   `json:"success"`
		Configured bool   `json:"configured"`
		URL        string `json:"url"`
		GatewayURL string `json:"gatewayUrl"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if !resp.Success || resp.Configured || resp.URL != "" || resp.GatewayURL != "" {
		t.Fatalf("expected unconfigured state, got %+v", resp)
	}
}

func TestMediaHandlerGetEmbyConfigReturnsURLAndGatewayURL(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := &MediaHandler{
		isEmbyConfigured: func() bool { return true },
		getEmbyConfig: func() (mediapkg.EmbyAccessConfig, error) {
			return mediapkg.EmbyAccessConfig{
				URL:        "https://emby.example.com",
				GatewayURL: "https://gateway.example.com",
			}, nil
		},
	}

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/emby/config", nil)
	handler.GetEmbyConfig(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}

	var resp struct {
		Success    bool   `json:"success"`
		Configured bool   `json:"configured"`
		URL        string `json:"url"`
		GatewayURL string `json:"gatewayUrl"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if !resp.Success || !resp.Configured || resp.URL != "https://emby.example.com" || resp.GatewayURL != "https://gateway.example.com" {
		t.Fatalf("unexpected configured response: %+v", resp)
	}
}

func TestMediaHandlerGetMediaStatsReturnsUnconfiguredStateWhenEmbyMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := &MediaHandler{
		isEmbyConfigured: func() bool { return false },
	}

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/media/stats", nil)
	handler.GetMediaStats(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}

	var resp struct {
		Success    bool        `json:"success"`
		Configured bool        `json:"configured"`
		Data       interface{} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if !resp.Success || resp.Configured || resp.Data != nil {
		t.Fatalf("expected unconfigured state with nil data, got %+v", resp)
	}
}

func TestMediaHandlerGetMediaStatsReturnsCamelCaseData(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := &MediaHandler{
		isEmbyConfigured: func() bool { return true },
		getMediaStats: func() (*embyint.MediaStats, error) {
			return &embyint.MediaStats{
				MovieCount:   12,
				SeriesCount:  3,
				EpisodeCount: 45,
			}, nil
		},
	}

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/media/stats", nil)
	handler.GetMediaStats(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}

	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	data, ok := body["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected object data, got %#v", body["data"])
	}
	for _, key := range []string{"MovieCount", "SeriesCount", "EpisodeCount"} {
		if _, exists := data[key]; exists {
			t.Fatalf("expected data not to expose PascalCase key %q: %s", key, recorder.Body.String())
		}
	}
	expected := map[string]float64{
		"movieCount":   12,
		"seriesCount":  3,
		"episodeCount": 45,
	}
	for key, want := range expected {
		if got := data[key]; got != want {
			t.Fatalf("expected data.%s=%v, got %#v in %s", key, want, got, recorder.Body.String())
		}
	}
}

func TestMediaHandlerGetLatestItemsReturnsUnconfiguredStateWhenEmbyMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// isEmbyConfigured 返回 false 时 handler 必须在触达 db 前提早返回，
	// 这样测试就不需要真实数据库；同时也确认了 dashboard 首屏调用不会因 db 缺失而走 5xx。
	handler := &MediaHandler{
		isEmbyConfigured: func() bool { return false },
	}

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/media/latest?type=Movie&limit=20", nil)
	handler.GetLatestItems(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}

	var resp struct {
		Success    bool              `json:"success"`
		Configured bool              `json:"configured"`
		Bound      bool              `json:"bound"`
		Data       []LatestMediaItem `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if !resp.Success || resp.Configured || resp.Bound {
		t.Fatalf("expected configured=false bound=false, got %+v", resp)
	}
	if resp.Data == nil {
		t.Fatalf("expected non-nil empty slice in data, got nil")
	}
	if len(resp.Data) != 0 {
		t.Fatalf("expected empty data, got %d items", len(resp.Data))
	}
}

func TestGetCurrentUserSoftRejectsNonStringUserID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/media/latest", nil)
	ctx.Set("userID", 123)

	user, ok := getCurrentUserSoft(ctx)
	if ok || user != nil {
		t.Fatalf("expected non-string userID to be rejected, got ok=%v user=%+v", ok, user)
	}
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", recorder.Code)
	}

	var resp struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Success || resp.Error != "未认证" {
		t.Fatalf("expected unauthenticated response, got %+v", resp)
	}
}
