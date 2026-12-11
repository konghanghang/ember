package emby

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetUserConfigurationRawReadsConfigurationFromUserDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/emby/Users/emby_1" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
		if r.URL.Query().Get("api_key") != "token_1" {
			t.Fatalf("expected api_key query, got %q", r.URL.Query().Get("api_key"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Id":"emby_1","Configuration":{"OrderedViews":["lib_b","lib_a"],"SubtitleLanguagePreference":"chi"}}`))
	}))
	defer server.Close()

	service := newConfigurationTestService(t, server)
	cfg, err := service.GetUserConfigurationRaw("emby_1")
	if err != nil {
		t.Fatalf("expected configuration read success, got %v", err)
	}
	if cfg["SubtitleLanguagePreference"] != "chi" {
		t.Fatalf("expected unrelated fields kept, got %+v", cfg)
	}
	views, ok := cfg["OrderedViews"].([]any)
	if !ok || len(views) != 2 || views[0] != "lib_b" {
		t.Fatalf("unexpected OrderedViews: %+v", cfg["OrderedViews"])
	}
}

func TestGetUserConfigurationRawRejectsMissingConfiguration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Id":"emby_1","Name":"alice"}`))
	}))
	defer server.Close()

	service := newConfigurationTestService(t, server)
	if _, err := service.GetUserConfigurationRaw("emby_1"); !errors.Is(err, ErrEmbyUserConfigurationMissing) {
		t.Fatalf("expected ErrEmbyUserConfigurationMissing, got %v", err)
	}
}

func TestSetUserConfigurationRawPostsFullConfiguration(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emby/Users/emby_1/Configuration" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.String())
		}
		if r.Header.Get("X-Emby-Token") != "token_1" {
			t.Fatalf("expected X-Emby-Token header")
		}
		if r.URL.Query().Get("api_key") != "" {
			t.Fatalf("api key must not be sent in query for writes")
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	service := newConfigurationTestService(t, server)
	err := service.SetUserConfigurationRaw("emby_1", map[string]any{
		"OrderedViews":               []string{"lib_a"},
		"SubtitleLanguagePreference": "chi",
	})
	if err != nil {
		t.Fatalf("expected write success, got %v", err)
	}
	if got["SubtitleLanguagePreference"] != "chi" {
		t.Fatalf("expected full configuration posted, got %+v", got)
	}
}

func TestSetUserConfigurationRawReportsUpstreamFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	service := newConfigurationTestService(t, server)
	if err := service.SetUserConfigurationRaw("emby_1", map[string]any{}); err == nil {
		t.Fatalf("expected upstream failure error")
	}
}

func newConfigurationTestService(t *testing.T, server *httptest.Server) *EmbyService {
	t.Helper()
	t.Setenv("EMBY_URL", server.URL)
	t.Setenv("EMBY_API_KEY", "token_1")
	return &EmbyService{baseURL: server.URL, apiKey: "token_1", client: server.Client()}
}
