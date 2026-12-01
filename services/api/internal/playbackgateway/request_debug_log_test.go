package playbackgateway

import (
	"bytes"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInspectPlaybackInfoPostRequestToleratesEmptyAndNonJSONContentType(t *testing.T) {
	principal := fixturePrincipal()

	t.Run("empty body with missing content-type and matching query UserId is eligible", func(t *testing.T) {
		var logs bytes.Buffer
		g := newVideoTestGateway(t, "http://emby.invalid", &fakeTokenService{principal: principal}, nil, nil, &logs)
		g.debugEnabled = func() bool { return true }

		req := withDiagnosticRequest(httptest.NewRequest(
			"POST",
			"/emby/Items/item-1/PlaybackInfo?UserId="+principal.User.EmbyID+"&IsPlayback=true&api_key=super-secret-key",
			nil,
		))
		req.Header.Set("User-Agent", "EmbyTheater/3.0")

		_, eligible, intent := g.preparePlaybackInfoRequest(req, principal)
		if !eligible {
			t.Fatalf("expected empty POST PlaybackInfo with matching UserId to be eligible, logs=%s", logs.String())
		}
		if intent.requested {
			t.Fatalf("expected query IsPlayback not to grant transfer intent, got %+v", intent)
		}
		out := logs.String()
		if !strings.Contains(out, "code=request_params_debug") || !strings.Contains(out, "IsPlayback=true") || !strings.Contains(out, "api_key=[REDACTED]") {
			t.Fatalf("expected redacted debug request params log, got: %s", out)
		}
		if strings.Contains(out, "super-secret-key") {
			t.Fatalf("secret api_key leaked into logs: %s", out)
		}
	})

	t.Run("empty body with mismatched query UserId is rejected", func(t *testing.T) {
		var logs bytes.Buffer
		g := newVideoTestGateway(t, "http://emby.invalid", &fakeTokenService{principal: principal}, nil, nil, &logs)

		req := withDiagnosticRequest(httptest.NewRequest(
			"POST",
			"/emby/Items/item-1/PlaybackInfo?UserId=other-emby-user",
			nil,
		))

		_, eligible, _ := g.preparePlaybackInfoRequest(req, principal)
		if eligible {
			t.Fatal("expected mismatched query UserId to be ineligible")
		}
	})

	t.Run("json body with text/plain content-type is eligible and preserves exact bytes", func(t *testing.T) {
		var logs bytes.Buffer
		g := newVideoTestGateway(t, "http://emby.invalid", &fakeTokenService{principal: principal}, nil, nil, &logs)
		g.debugEnabled = func() bool { return true }

		raw := `{"IsPlayback":true,"DeviceProfile":{"Token":"profile-secret"}}`
		req := withDiagnosticRequest(httptest.NewRequest(
			"POST",
			"/emby/Items/item-1/PlaybackInfo",
			strings.NewReader(raw),
		))
		req.Header.Set("Content-Type", "text/plain; charset=utf-8")

		_, eligible, intent := g.preparePlaybackInfoRequest(req, principal)
		if !eligible || !intent.requested {
			t.Fatalf("expected text/plain JSON body to be eligible with intent, eligible=%t intent=%+v", eligible, intent)
		}
		forwarded, err := io.ReadAll(req.Body)
		if err != nil || string(forwarded) != raw {
			t.Fatalf("forwarded body mutated: err=%v body=%q", err, string(forwarded))
		}
		out := logs.String()
		if !strings.Contains(out, `contentType="text/plain; charset=utf-8"`) || !strings.Contains(out, `bodyKeys="DeviceProfile,IsPlayback"`) {
			t.Fatalf("expected contentType and bodyKeys in debug log, got: %s", out)
		}
		if strings.Contains(out, "profile-secret") {
			t.Fatalf("body string secret leaked into debug log: %s", out)
		}
	})
}
