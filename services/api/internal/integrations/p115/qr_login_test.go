package p115

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

func qrFixture(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestQRLoginWithExplicitDevice(t *testing.T) {
	for _, pair := range []struct{ device, kind, app, agent string }{
		{"web", "A1", "web", ""}, {"android", "F1", "android", ""},
		{"ios", "D1", "ios", "UPhone/1.0.0"}, {"ipad", "H1", "ios", "UPad/1.0.0"},
		{"os_windows", "P1", "os_windows", ""}, {"os_mac", "P2", "os_mac", ""},
		{"os_linux", "P3", "os_linux", ""}, {"tv", "I1", "tv", ""},
		{"apple_tv", "I2", "apple_tv", ""}, {"harmony", "S1", "harmony", ""},
	} {
		t.Run(pair.device, func(t *testing.T) {
			var picture bytes.Buffer
			if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 32, 32))); err != nil {
				t.Fatal(err)
			}
			calls := 0
			c := &QRLoginClient{client: httpDoerFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Scheme != "https" || r.URL.Host != "qrcodeapi.115.com" || r.Header.Get("Cookie") != "" || r.Header.Get("Cache-Control") != "no-store" {
					t.Fatal("unsafe auth request")
				}
				if r.Method == "GET" && r.UserAgent() != "" {
					t.Fatal("device identity used before consent")
				}
				q := r.URL.Query()
				switch r.Method + " " + r.URL.Path {
				case "GET /api/1.0/web/1.0/token/":
					return qrFixture(`{"state":1,"data":{"uid":"fixture-uid","time":12345,"sign":"fixture-sign","qrcode":"https://other.invalid"}}`), nil
				case "GET /api/1.0/web/1.0/qrcode":
					if q.Get("uid") != "fixture-uid" {
						t.Fatal("wrong image request")
					}
					return qrFixture(picture.String()), nil
				case "GET /get/status/":
					if q.Get("uid") != "fixture-uid" || q.Get("time") != "12345" || q.Get("sign") != "fixture-sign" {
						t.Fatal("wrong poll")
					}
					return qrFixture(`{"state":true,"data":{"status":2}}`), nil
				case "POST /app/1.0/" + pair.app + "/1.0/login/qrcode/":
					if r.UserAgent() != pair.agent {
						t.Fatal("wrong device identity")
					}
					if r.ParseForm() != nil || r.PostForm.Get("account") != "fixture-uid" || len(q) != 0 {
						t.Fatal("wrong finish request")
					}
					return qrFixture(fmt.Sprintf(`{"state":true,"data":{"cookie":{"UID":"123_%s","CID":"fixture","SEID":"fixture"}}}`, pair.kind)), nil
				default:
					t.Fatal("unexpected endpoint")
					return nil, nil
				}
			})}
			challenge, err := c.Start(t.Context(), pair.device)
			if err != nil || challenge.Device != pair.device || len(challenge.PNG) == 0 {
				t.Fatal("invalid challenge", err)
			}
			if _, err := png.Decode(bytes.NewReader(challenge.PNG)); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(challenge)
			if err != nil {
				t.Fatal(err)
			}
			var restored QRChallenge
			if err = json.Unmarshal(raw, &restored); err != nil || len(restored.PNG) != 0 {
				t.Fatal("bad challenge persistence")
			}
			if state, err := c.Poll(t.Context(), restored); err != nil || state != "confirmed" {
				t.Fatal("invalid poll status", state, err)
			}
			cookie, err := c.Finish(t.Context(), restored)
			device, known := DetectCookieAppType(cookie)
			if err != nil || !known || device != pair.device || calls != 4 {
				t.Fatal("invalid login result", err)
			}
		})
	}
}

func TestQRLoginPollStates(t *testing.T) {
	q := QRChallenge{Device: "web", UID: "fixture", Sign: "test", Time: 123}
	for code, want := range map[string]string{"0": "waiting", "1": "scanned", "2": "confirmed", "-1": "expired", "-2": "cancelled", "3": "", "null": "", "false": ""} {
		c := &QRLoginClient{client: httpDoerFunc(func(*http.Request) (*http.Response, error) {
			return qrFixture(`{"state":1,"data":{"status":` + code + `}}`), nil
		})}
		if got, err := c.Poll(t.Context(), q); got != want || (err != nil) != (want == "") {
			t.Errorf("code %s got %s err=%v", code, got, err)
		}
	}
}

func TestQRLoginRejectsUntrustedResponses(t *testing.T) {
	q := QRChallenge{Device: "web", UID: "fixture", Sign: "test", Time: 123}
	for _, body := range []string{
		`{"state":0,"data":{"cookie":{"UID":"123_A1","CID":"fixture","SEID":"fixture"}}}`,
		`{"state":true,"data":{"cookie":{"UID":"123_F1","CID":"fixture","SEID":"fixture"}}}`,
		`{"state":true,"data":{"cookie":{"UID":"123_A1","CID":"fixture"}}}`,
		`{"state":true,"data":{"cookie":{"UID":"123_A1","CID":"fixture; x=y","SEID":"fixture"}}}`,
		`{"state":true,"data":{"cookie":{"UID":"123_A1","CID":"fixture","SEID":"fixture"},"user_id":"198"}}`,
		`{"data":{"status":2}}`,
		"fixture-error",
	} {
		c := &QRLoginClient{client: httpDoerFunc(func(*http.Request) (*http.Response, error) { return qrFixture(body), nil })}
		if got, err := c.Finish(t.Context(), q); got != "" || err == nil || strings.Contains(err.Error(), "fixture") {
			t.Fatal("unsafe result")
		}
		if got, err := c.Poll(t.Context(), q); got != "" || err == nil {
			t.Fatal("invalid poll accepted")
		}
	}
}

func TestQRLoginClientBoundary(t *testing.T) {
	hc := NewQRLoginClient().client.(*http.Client)
	if hc.Transport != sharedCookieTransport() || hc.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("incorrect proxy/redirect handling")
	}
	calls := 0
	c := &QRLoginClient{client: httpDoerFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("sensitive " + r.URL.String())
	})}
	if _, err := c.Start(t.Context(), "../../other"); err == nil || calls != 0 {
		t.Fatal("invalid device")
	}
	if _, err := c.Finish(t.Context(), QRChallenge{Device: "web"}); err == nil || calls != 0 {
		t.Fatal("incomplete challenge")
	}
	q := QRChallenge{Device: "web", UID: "fixture", Sign: "test", Time: 123}
	if _, err := c.Poll(t.Context(), q); err == nil || strings.Contains(err.Error(), "sensitive") || strings.Contains(err.Error(), "fixture") || calls != 1 {
		t.Fatal("unsafe transport error")
	}
	c.client = httpDoerFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "token/") {
			return qrFixture(`{"state":true,"data":{"uid":"fixture","sign":"test","time":123}}`), nil
		}
		return qrFixture("<html>not an image</html>"), nil
	})
	if _, err := c.Start(t.Context(), "web"); err == nil {
		t.Fatal("unsafe QR image")
	}
}

func TestIPadRejectsIPhoneIdentity(t *testing.T) {
	c := &QRLoginClient{client: httpDoerFunc(func(*http.Request) (*http.Response, error) {
		return qrFixture(`{"state":true,"data":{"cookie":{"UID":"123_D1","CID":"fixture","SEID":"fixture"}}}`), nil
	})}
	if got, err := c.Finish(t.Context(), QRChallenge{Device: "ipad", UID: "fixture", Sign: "test", Time: 123}); got != "" || !errors.Is(err, ErrCredentialRejected) {
		t.Fatal("iPad accepted an iPhone session")
	}
}
