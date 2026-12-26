package p115

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestCookieHTTPAdapterResolveDirectoryByPathTraversesUniqueDirectories(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		assertSourceListQuery(t, request, sourceResolvePageSize)
		switch request.URL.Query().Get("cid") {
		case "0":
			_, _ = w.Write([]byte(`{"state":true,"cid":0,"count":2,"offset":0,"data":[` +
				`{"fid":901,"cid":0,"n":"EmberPlayback","pc":"unrelated000001","sha":"` + fixtureSHA1 + `","s":1},` +
				`{"cid":200,"pid":0,"n":"EmberPlayback"}]}`))
		case "200":
			_, _ = w.Write([]byte(`{"state":true,"cid":200,"count":1,"offset":0,"data":[` +
				`{"cid":300,"pid":200,"n":"Cache"}]}`))
		default:
			t.Fatalf("unexpected cid=%s", request.URL.Query().Get("cid"))
		}
	}))
	defer server.Close()

	adapter := newTestCookieHTTPAdapter(t, server)
	directory, err := adapter.ResolveDirectoryByPath(context.Background(), fixtureCredential(), DirectoryPathQuery{
		RootID: "0", RelativePath: "/EmberPlayback/Cache",
	})
	if err != nil {
		t.Fatalf("ResolveDirectoryByPath() error = %v", err)
	}
	if directory == nil || directory.ID != "300" || directory.ParentID != "200" ||
		directory.Name != "Cache" || directory.Path != "/EmberPlayback/Cache" {
		t.Fatalf("ResolveDirectoryByPath() = %+v", directory)
	}
}

func TestCookieHTTPAdapterResolveDirectoryByPathPaginatesAndKeepsDirectoryType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		assertSourceListQuery(t, request, 1)
		switch request.URL.Query().Get("offset") {
		case "0":
			_, _ = w.Write([]byte(`{"state":true,"cid":0,"count":2,"offset":0,"data":[` +
				`{"fid":901,"cid":0,"n":"EmberPlayback","pc":"unrelated000001","sha":"` + fixtureSHA1 + `","s":1}]}`))
		case "1":
			_, _ = w.Write([]byte(`{"state":true,"cid":0,"count":2,"offset":1,"data":[` +
				`{"cid":200,"pid":0,"n":"EmberPlayback"}]}`))
		default:
			t.Fatalf("unexpected offset=%s", request.URL.Query().Get("offset"))
		}
	}))
	defer server.Close()

	adapter := newTestCookieHTTPAdapter(t, server)
	adapter.sourceResolvePageSize = 1
	directory, err := adapter.ResolveDirectoryByPath(context.Background(), fixtureCredential(), DirectoryPathQuery{
		RootID: "0", RelativePath: "EmberPlayback",
	})
	if err != nil || directory == nil || directory.ID != "200" {
		t.Fatalf("ResolveDirectoryByPath() directory=%+v error=%v", directory, err)
	}
}

func TestCookieHTTPAdapterResolveDirectoryByPathFailsClosed(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr error
	}{
		{name: "file only", body: `{"state":true,"cid":0,"count":1,"offset":0,"data":[` +
			`{"fid":901,"cid":0,"n":"EmberPlayback","pc":"unrelated000001","sha":"` + fixtureSHA1 + `","s":1}]}`, wantErr: ErrDirectoryNotFound},
		{name: "ambiguous directories", body: `{"state":true,"cid":0,"count":2,"offset":0,"data":[` +
			`{"cid":200,"pid":0,"n":"EmberPlayback"},{"cid":201,"pid":0,"n":"EmberPlayback"}]}`, wantErr: ErrDirectoryAmbiguous},
		{name: "cid fallback", body: `{"state":true,"cid":999,"count":0,"offset":0,"data":[]}`, wantErr: ErrProviderProtocol},
		{name: "provider rejected", body: `{"state":false,"error":"cookie-secret"}`, wantErr: ErrProviderRejected},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			adapter := newTestCookieHTTPAdapter(t, server)

			_, err := adapter.ResolveDirectoryByPath(context.Background(), fixtureCredential(), DirectoryPathQuery{
				RootID: "0", RelativePath: "/EmberPlayback",
			})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("ResolveDirectoryByPath() error=%v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestCookieHTTPAdapterResolveDirectoryByPathRejectsInvalidInputBeforeHTTP(t *testing.T) {
	var calls atomic.Int32
	adapter, err := newCookieHTTPAdapter(httpDoerFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("must not be called")
	}), "https://example.invalid/app/uploadinfo", "https://example.invalid/files/shasearch", "https://example.invalid/4.0/initupload.php")
	if err != nil {
		t.Fatalf("newCookieHTTPAdapter() error = %v", err)
	}

	queries := []DirectoryPathQuery{
		{RootID: "", RelativePath: "/EmberPlayback"},
		{RootID: "bad", RelativePath: "/EmberPlayback"},
		{RootID: "0", RelativePath: ""},
		{RootID: "0", RelativePath: "/"},
		{RootID: "0", RelativePath: "/EmberPlayback/"},
		{RootID: "0", RelativePath: "EmberPlayback//Cache"},
		{RootID: "0", RelativePath: "EmberPlayback/../Cache"},
		{RootID: "0", RelativePath: "EmberPlayback\\Cache"},
	}
	for _, query := range queries {
		if _, err := adapter.ResolveDirectoryByPath(context.Background(), fixtureCredential(), query); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("ResolveDirectoryByPath(%+v) error=%v, want ErrInvalidRequest", query, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid directory query reached HTTP: calls=%d", calls.Load())
	}
}

// 源根目录可以为空或超过遍历上限，回落到其他目录不能视作核实成功。
func TestCookieProviderCheckDirectoryByID(t *testing.T) {
	for _, tc := range []struct {
		id, body string
		want     error
	}{
		{"0", `{"state":true,"cid":"0","count":0,"offset":0,"data":[]}`, nil},
		{"12", `{"state":true,"cid":12,"count":50000,"offset":0,"data":[{"cid":23,"pid":12,"n":"x"}]}`, nil},
		{"12", `{"state":true,"cid":0,"count":0,"offset":0,"data":[]}`, ErrProviderProtocol},
		{"12", `{"state":true,"cid":12,"count":1,"offset":0,"data":[]}`, ErrProviderProtocol},
		{"12", `{"state":false,"errno":590075}`, ErrProviderRateLimited},
		{"bad", "", ErrInvalidRequest},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.body == "" || r.URL.Path != "/files" || r.URL.Query().Get("cid") != tc.id || r.URL.Query().Get("limit") != "1" {
				t.Error("unexpected directory check")
			}
			_, _ = w.Write([]byte(tc.body))
		}))
		provider := &CookieProvider{CookieHTTPAdapter: newTestCookieHTTPAdapter(t, server)}
		err := provider.CheckDirectoryByID(context.Background(), fixtureCredential(), tc.id)
		server.Close()
		if !errors.Is(err, tc.want) {
			t.Errorf("check %s: got %v, want %v", tc.id, err, tc.want)
		}
	}
}

// 只在最后一级确实缺失时写一次，成功后重新检查完整路径。
func TestCookieProviderCreateDirectoryByPath(t *testing.T) {
	const root = `{"state":true,"cid":0,"count":1,"offset":0,"data":[{"cid":12,"pid":0,"n":"A"}]}`
	const empty = `{"state":true,"cid":12,"count":0,"offset":0,"data":[]}`
	const found = `{"state":true,"cid":12,"count":1,"offset":0,"data":[{"cid":34,"pid":12,"n":"缓存 & B"}]}`
	const created = `{"state":true,"cid":34}`
	for _, tc := range []struct {
		name      string
		responses []string
		want      error
	}{
		{"create", []string{root, empty, created, root, found}, nil},
		{"exists", []string{root, found}, nil},
		{"missing parent", []string{`{"state":true,"cid":0,"count":0,"offset":0,"data":[]}`}, ErrDirectoryNotFound},
		{"cid fallback", []string{root, `{"state":true,"cid":0,"count":0,"offset":0,"data":[]}`}, ErrProviderProtocol},
		{"query rejected", []string{root, `{"state":false}`}, ErrProviderRejected},
		{"ambiguous", []string{root, `{"state":true,"cid":12,"count":2,"offset":0,"data":[{"cid":34,"pid":12,"n":"缓存 & B"},{"cid":35,"pid":12,"n":"缓存 & B"}]}`}, ErrDirectoryAmbiguous},
		{"wrong parent", []string{root, `{"state":true,"cid":12,"count":1,"offset":0,"data":[{"cid":34,"pid":99,"n":"缓存 & B"}]}`}, ErrProviderProtocol},
		{"write rejected", []string{root, empty, `{"state":false,"errno":911}`}, ErrProviderRiskControl},
		{"unconfirmed", []string{root, empty, created, root, empty}, ErrProviderProtocol},
		{"changed id", []string{root, empty, `{"state":true,"cid":35}`, root, found}, ErrProviderProtocol},
		{"moved parent", []string{root, empty, created, `{"state":true,"cid":0,"count":1,"offset":0,"data":[{"cid":16,"pid":0,"n":"A"}]}`, `{"state":true,"cid":16,"count":1,"offset":0,"data":[{"cid":34,"pid":16,"n":"缓存 & B"}]}`}, ErrProviderProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			cred := fixtureCredential()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := int(calls.Add(1)) - 1
				if i >= len(tc.responses) {
					t.Error("extra request")
					return
				}
				if i == 2 {
					if r.Method != "POST" || r.URL.Path != "/files/add" || r.URL.RawQuery != "" ||
						r.Header.Get("Cookie") != cred.Cookie || r.Header.Get("User-Agent") != cred.UserAgent ||
						r.PostFormValue("cname") != "缓存 & B" || r.PostFormValue("pid") != "12" || len(r.PostForm) != 2 {
						t.Error("unexpected create request")
					}
				} else if r.Method != "GET" || r.URL.Path != "/files" {
					t.Error("expected directory listing")
				}
				_, _ = w.Write([]byte(tc.responses[i]))
			}))
			defer server.Close()
			provider := &CookieProvider{CookieHTTPAdapter: newTestCookieHTTPAdapter(t, server)}
			dir, err := provider.CreateDirectoryByPath(context.Background(), cred, DirectoryPathQuery{RootID: "0", RelativePath: "/A/缓存 & B"})
			if !errors.Is(err, tc.want) || int(calls.Load()) != len(tc.responses) {
				t.Fatalf("calls=%d err=%v want=%v", calls.Load(), err, tc.want)
			}
			if err == nil && (dir == nil || dir.ID != "34" || dir.ParentID != "12" || dir.Path != "/A/缓存 & B") {
				t.Fatalf("directory=%+v", dir)
			}
		})
	}
}
