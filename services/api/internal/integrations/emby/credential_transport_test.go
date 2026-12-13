package emby

import (
	"context"

	"errors"
	"net/http"
	"strings"
	"testing"
)

type failingRoundTripper struct {
	requests []*http.Request
}

func (rt *failingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.requests = append(rt.requests, req)
	return nil, errors.New("dial tcp: connection refused")
}

// 管理 API Key 只能经 X-Emby-Token 传递：传输失败时 *url.Error 会带出完整 URL。
func TestAPIKeyNeverTravelsInURL(t *testing.T) {
	const apiKey = "fixture_api_key_value"
	t.Setenv("EMBY_URL", "http://emby.test")
	t.Setenv("EMBY_API_KEY", apiKey)

	cases := []struct {
		name string
		call func(s *EmbyService) error
	}{
		{"GetUserByID", func(s *EmbyService) error { _, err := s.GetUserByID("emby_1"); return err }},
		{"TestConnection", func(s *EmbyService) error { return s.TestConnection() }},
		{"createEmbyUserConfigured", func(s *EmbyService) error {
			_, err := s.createEmbyUserConfigured(context.Background(), "alice", "password", false)
			return err
		}},
		{"GetUsers", func(s *EmbyService) error { _, err := s.GetUsers(); return err }},
		{"GetMediaStats", func(s *EmbyService) error { _, err := s.GetMediaStats(); return err }},
		{"GetLatestItems", func(s *EmbyService) error { _, err := s.GetLatestItems("emby_1", "Movie", 5); return err }},
		{"fetchUserPolicyRawFromUserDetail", func(s *EmbyService) error {
			_, err := s.fetchUserPolicyRawFromUserDetail("emby_1")
			return err
		}},
		{"GetDevices", func(s *EmbyService) error { _, err := s.GetDevices(); return err }},
		{"LogoutDevice", func(s *EmbyService) error { return s.LogoutDevice("device_1") }},
		{"getWithAPIKey", func(s *EmbyService) error { _, err := s.getWithAPIKey("/emby/Items", nil); return err }},
		{"GetItemPrimaryImage", func(s *EmbyService) error { _, _, err := s.GetItemPrimaryImage("item_1", 0, 0); return err }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			transport := &failingRoundTripper{}
			service := &EmbyService{baseURL: "http://emby.test", apiKey: apiKey, client: &http.Client{Transport: transport}}

			err := tc.call(service)
			if err == nil {
				t.Fatalf("expected transport failure")
			}
			if strings.Contains(err.Error(), apiKey) {
				t.Fatalf("error text leaks api key: %v", err)
			}
			if len(transport.requests) == 0 {
				t.Fatalf("expected at least one request")
			}
			for _, req := range transport.requests {
				if strings.Contains(req.URL.String(), apiKey) {
					t.Fatalf("api key must not be sent in URL: %s", req.URL.Path)
				}
				if req.Header.Get("X-Emby-Token") != apiKey {
					t.Fatalf("expected X-Emby-Token header on %s %s", req.Method, req.URL.Path)
				}
			}
		})
	}
}
