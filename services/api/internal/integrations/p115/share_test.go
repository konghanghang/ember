package p115

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestParseShare(t *testing.T) {
	for _, tc := range []struct{ text, pass, want string }{
		{"链接：https://115.com/s/FakeCode?password=demo#\n提取码：demo", "", "demo"},
		{"影片名\nhttps://115cdn.com/s/FakeCode\n访问码: a123", "", "a123"},
		{"https://115vod.com/s/FakeCode/", " EX01 ", "EX01"},
		{"https://115.com/s/FakeCode", "", ""},
		{"115.com/s/FakeCode 提取码 a123", "", "a123"},
		{"http://www.115.com/s/FakeCode?password=pass", "pass", "pass"},
	} {
		got, err := ParseShare(tc.text, tc.pass)
		if err != nil || got.Code != "FakeCode" || got.Password != tc.want {
			t.Errorf("parse fixture: %v", err)
		}
	}
	for _, text := range []string{
		"https://115.com.example.com/s/test", "https://115.com@evil.local/s/test",
		"http://evil.local@115.com/s/test", "https://115.com:81/s/test",
		"https://115.com/s/one https://115.com/s/two",
		"https://115.com/s/one/extra", "https://115.com/s/%2e%2e",
		"https://115.com/s/test?password=abc&password=def", "https://115.com/s/test?password=abc 提取码: xyz",
		"https://115.com/s/test?password=%0a", "https://example.com/?url=https://115.com/s/test",
	} {
		if _, err := ParseShare(text, ""); err == nil {
			t.Errorf("invalid share accepted: %s", text)
		}
	}
}

var fakeShare = Share{Code: "FakeCode", Password: "demo"}

func mockShareClient(t *testing.T, response func(*http.Request) string) *ShareClient {
	t.Helper()
	a, err := newCookieHTTPAdapter(httpDoerFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "webapi.115.com" || r.URL.Scheme != "https" {
			t.Fatal("unexpected endpoint")
		}
		body := response(r)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}), cookieUploadInfoURL, cookieSHASearchURL, cookieUploadInitURL)
	if err != nil {
		t.Fatal(err)
	}
	return &ShareClient{adapter: a}
}

func TestShareListOnlyRequestsAnonymousTopLevel(t *testing.T) {
	calls := 0
	c := mockShareClient(t, func(r *http.Request) string {
		calls++
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/share/snap" || r.Header.Get("Cookie") != "" || q.Get("share_code") != fakeShare.Code || q.Get("receive_code") != fakeShare.Password || q.Get("cid") != "0" || q.Get("limit") != "32" {
			t.Fatal("wrong anonymous request")
		}
		if q.Get("offset") == "0" {
			return `{"state":true,"data":{"count":"2","list":[{"cid":"1234567890123456789","n":"folder","s":"41"}]}}`
		}
		if q.Get("offset") != "1" {
			t.Fatal("invalid offset")
		}
		return `{"state":true,"data":{"count":2,"list":[{"fid":31,"cid":"0","n":"clip.mkv","s":"21"}]}}`
	})
	got, err := c.List(t.Context(), fakeShare)
	if err != nil || calls != 2 || len(got) != 2 || got[0].ID != "1234567890123456789" || !got[0].IsDir || got[1].ID != "31" || got[1].Size != 21 || got[1].IsDir {
		t.Fatalf("list: %v %v", got, err)
	}
}

func TestShareListRejectsUnusableResponses(t *testing.T) {
	for _, body := range []string{
		`{"state":false,"error":"private"}`, `{"state":true,"data":{"count":1,"list":[]}}`,
		`{"state":true,"data":{"count":3,"list":[{"cid":1,"n":"duplicate"}]}}`,
		`{"state":true,"data":{"count":100000,"list":[{"cid":1,"n":"large"}]}}`,
		`{"state":true,"data":{"count":1,"list":[{"cid":0,"n":"invalid"}]}}`,
		`{"state":true,"data":{"count":1,"list":[{"fid":"a,b","n":"invalid"}]}}`,
	} {
		calls := 0
		c := mockShareClient(t, func(*http.Request) string { calls++; return body })
		if got, err := c.List(t.Context(), fakeShare); err == nil || got != nil || calls > 2 || strings.Contains(err.Error(), "private") {
			t.Fatalf("invalid list or leaked response: %v", err)
		}
	}
}

func TestShareReceiveMapsFolderToDestinationOnce(t *testing.T) {
	folder := ShareItem{ID: "18", Name: "dir", IsDir: true}
	file := ShareItem{ID: "23", Name: "file.mkv"}
	for _, tc := range []struct {
		name, body string
		multi      bool
		want       error
	}{
		{"ok", `{"state":true}`, false, nil},
		{"denied", `{"state":false,"error":"private"}`, false, ErrProviderRejected},
		{"malformed", `{"state":`, false, ErrShareUncertain},
		{"unknown", `{"message":"private"}`, false, ErrShareUncertain},
		{"batch not confirmed", `{"state":true}`, true, ErrShareUncertain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			posts := 0
			items := []ShareItem{folder}
			ids := "18"
			if tc.multi {
				items = append(items, file)
				ids = "18,23"
			}
			c := mockShareClient(t, func(r *http.Request) string {
				if r.Header.Get("Cookie") != fixtureCookie || r.Header.Get("User-Agent") != fixtureUserAgent {
					t.Fatal("credential missing")
				}
				switch r.URL.Path {
				case "/files/get_path_id":
					q := r.URL.Query()
					if q.Get("parent_id") != "0" || q.Get("is_create") != "0" || q.Get("path") != "最近接收" {
						t.Fatal("invalid directory request")
					}
					return `{"state":true,"id":"61","data":{"file_id":61}}`
				case "/files":
					if r.URL.Query().Get("cid") != "61" {
						t.Fatal("wrong directory")
					}
					return `{"state":true,"cid":61,"count":0,"offset":0,"data":[]}`
				case "/share/receive":
					posts++
					if r.Method != "POST" || r.URL.RawQuery != "" || r.ParseForm() != nil || r.PostForm.Get("file_id") != ids || r.PostForm.Get("cid") != "61" || r.PostForm.Get("share_code") != fakeShare.Code || r.PostForm.Get("receive_code") != fakeShare.Password {
						t.Fatal("wrong receive form")
					}
					return tc.body
				default:
					t.Fatal("unexpected path")
					return ""
				}
			})
			err := c.Receive(t.Context(), fixtureCredential(), fakeShare, "/最近接收", items, func(context.Context) error { return nil })
			if posts != 1 || !errors.Is(err, tc.want) || strings.Contains(fmt.Sprint(err), "private") {
				t.Fatalf("posts=%d err=%v", posts, err)
			}
		})
	}
}

func TestShareReceivePreflight(t *testing.T) {
	item := ShareItem{ID: "18", Name: "dir", IsDir: true}
	c := mockShareClient(t, func(*http.Request) string { t.Fatal("invalid input reached provider"); return "" })
	for _, dir := range []string{"/", "//other", "/a/../b"} {
		if c.Receive(t.Context(), fixtureCredential(), fakeShare, dir, []ShareItem{item}, func(context.Context) error { return nil }) == nil {
			t.Fatal("invalid target accepted")
		}
	}
	for _, items := range [][]ShareItem{nil, {item, item}, {{ID: "7,8", Name: "file"}}} {
		if c.Receive(t.Context(), fixtureCredential(), fakeShare, "/test", items, func(context.Context) error { return nil }) == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.List(ctx, fakeShare); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled request ran")
	}
}

func TestShareDirectoryRules(t *testing.T) {
	if ValidateShareDirectory("/投稿/最近接收") != nil {
		t.Fatal("nested path rejected")
	}
	for _, bad := range []string{"", "/", "最近接收", "/a//b", "/a/b/", "/a/ b", "/a/..", "/a/.", "/a/b ", "/a\tb", "/" + strings.Repeat("a", 1025)} {
		if ValidateShareDirectory(bad) == nil {
			t.Errorf("invalid path accepted: %q", bad)
		}
	}
}

func TestShareReceiveStopsAtAmbiguousDestination(t *testing.T) {
	for _, tc := range []struct{ lookup, listing string }{
		{`{"state":true,"id":0}`, ""},
		{`{"state":true,"id":"9","data":{"file_id":8}}`, ""},
		{`{"state":true,"id":"9"}`, `{"state":true,"cid":8,"count":0,"offset":0,"data":[]}`},
		{`{"state":true,"id":"9"}`, `{"state":true,"cid":9,"count":1,"offset":0,"data":[{"pid":9,"cid":"58","n":"exists"}]}`},
	} {
		c := mockShareClient(t, func(r *http.Request) string {
			if r.URL.Path == "/files/get_path_id" {
				return tc.lookup
			}
			if r.URL.Path == "/files" && tc.listing != "" {
				return tc.listing
			}
			t.Fatal("unsafe directory reached receive")
			return ""
		})
		err := c.Receive(t.Context(), fixtureCredential(), fakeShare, "/test", []ShareItem{{ID: "100", Name: "exists"}}, func(context.Context) error { return nil })
		if err == nil || errors.Is(err, ErrShareUncertain) {
			t.Fatal("preflight failure treated as write")
		}
	}
}

func TestShareRequestFailureDoesNotExposeURLOrReplay(t *testing.T) {
	c := NewShareClient()
	hc := c.adapter.client.(*http.Client)
	if hc.Transport != sharedCookieTransport() || hc.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("must use 115 proxy and block redirects")
	}
	calls := 0
	c.adapter.client = httpDoerFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method == "POST" && req.GetBody != nil {
			t.Fatal("write body is replayable")
		}
		return nil, errors.New("sensitive error " + req.URL.String())
	})
	_, err := c.List(t.Context(), fakeShare)
	if !errors.Is(err, ErrProviderUnavailable) || strings.Contains(err.Error(), "sensitive") || strings.Contains(err.Error(), fakeShare.Code) {
		t.Fatal("unsafe network error")
	}
	c.adapter.limiter = nil
	err = c.receiveOnce(t.Context(), fixtureCredential(), fakeShare, "4", []string{"9"}, func(context.Context) error { return nil })
	if !errors.Is(err, ErrShareUncertain) || calls != 2 {
		t.Fatal("post error must require manual review")
	}
}

func TestShareListBudgetAndSnapshotChange(t *testing.T) {
	for _, change := range []bool{false, true} {
		calls := 0
		c := mockShareClient(t, func(*http.Request) string {
			calls++
			total := sharePageLimit + 1
			if change && calls == 2 {
				total++
			}
			return fmt.Sprintf(`{"state":true,"data":{"count":%d,"list":[{"cid":%d,"n":"item"}]}}`, total, calls)
		})
		items, err := c.List(t.Context(), fakeShare)
		if err == nil || items != nil || change && calls != 2 || !change && calls != sharePageLimit {
			t.Fatalf("unstable list: change=%t calls=%d", change, calls)
		}
	}
}

// 解析目录后的撤权必须阻止真正的接收 POST。
func TestShareReceiveGuard(t *testing.T) {
	reads := 0
	c := mockShareClient(t, func(r *http.Request) string {
		if r.Method != "GET" {
			t.Fatal("POST after revocation")
		}
		reads++
		if r.URL.Path == "/files/get_path_id" {
			return `{"state":true,"id":"61"}`
		}
		return `{"state":true,"cid":61,"count":0,"offset":0,"data":[]}`
	})
	denied := errors.New("revoked")
	err := c.Receive(t.Context(), fixtureCredential(), fakeShare, "/test", []ShareItem{{ID: "1", Name: "movie"}}, func(context.Context) error {
		if reads != 2 {
			t.Fatal("guard ran before directory verification")
		}
		return denied
	})
	if !errors.Is(err, denied) {
		t.Fatalf("guard error %v", err)
	}
}
