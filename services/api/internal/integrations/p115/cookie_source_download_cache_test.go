package p115

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestCookieHTTPAdapterHashFileRangeReusesSignedURLWithinSafetyMargin(t *testing.T) {
	var downloadCalls, rangeCalls atomic.Int32
	now := time.Unix(fixtureUploadTimestamp, 0).UTC()
	directURL := fmt.Sprintf("https://range.test/fixture-video.mkv?t=%d&c=1&f=1", fixtureUploadTimestamp+120)

	adapter, err := newCookieHTTPAdapter(httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "range.test" {
			call := rangeCalls.Add(1)
			if call == 1 {
				return rangeHTTPResponse(http.StatusPartialContent, "bytes 0-9/1024", []byte("0123456789")), nil
			}
			return rangeHTTPResponse(http.StatusPartialContent, "bytes 10-19/1024", []byte("abcdefghij")), nil
		}
		if request.URL.Path != "/app/chrome/downurl" {
			t.Fatalf("unexpected adapter request: %s", request.URL.String())
		}
		downloadCalls.Add(1)
		return jsonHTTPResponse(http.StatusOK, `{"state":true,"data":"encrypted-response"}`), nil
	}), "https://provider.test/app/uploadinfo", "https://provider.test/files/shasearch", "https://provider.test/4.0/initupload.php")
	if err != nil {
		t.Fatalf("newCookieHTTPAdapter() error = %v", err)
	}
	adapter.now = func() time.Time { return now }
	adapter.downloadEncrypt = func([]byte) (string, error) { return "encrypted-request", nil }
	adapter.downloadDecrypt = func(string) ([]byte, error) {
		return downloadResponseJSON(fixtureDownloadPickCode, directURL), nil
	}
	adapter.downloadHostAllowed = func(host string) bool { return host == "range.test" }

	file := File{ID: "789", PickCode: fixtureDownloadPickCode, Size: 1024}
	first, err := adapter.HashFileRange(context.Background(), fixtureCredential(), FileRangeRequest{
		File:  file,
		Range: ByteRange{Start: 0, End: 9},
	})
	if err != nil {
		t.Fatalf("first HashFileRange() error = %v", err)
	}
	second, err := adapter.HashFileRange(context.Background(), fixtureCredential(), FileRangeRequest{
		File:  file,
		Range: ByteRange{Start: 10, End: 19},
	})
	if err != nil {
		t.Fatalf("second HashFileRange() error = %v", err)
	}
	wantFirst := fmt.Sprintf("%X", sha1.Sum([]byte("0123456789")))
	wantSecond := fmt.Sprintf("%X", sha1.Sum([]byte("abcdefghij")))
	if first.SHA1 != wantFirst || second.SHA1 != wantSecond {
		t.Fatalf("hashes = %s / %s, want %s / %s", first.SHA1, second.SHA1, wantFirst, wantSecond)
	}
	if downloadCalls.Load() != 1 || rangeCalls.Load() != 2 {
		t.Fatalf("calls download=%d range=%d, want 1 and 2", downloadCalls.Load(), rangeCalls.Load())
	}

	// 进入 30s 安全余量后必须重新签发。
	now = time.Unix(fixtureUploadTimestamp+95, 0).UTC()
	directURL = fmt.Sprintf("https://range.test/fixture-video.mkv?t=%d&c=1&f=1", fixtureUploadTimestamp+600)
	if _, err := adapter.HashFileRange(context.Background(), fixtureCredential(), FileRangeRequest{
		File:  file,
		Range: ByteRange{Start: 10, End: 19},
	}); err != nil {
		t.Fatalf("near-expiry HashFileRange() error = %v", err)
	}
	if downloadCalls.Load() != 2 {
		t.Fatalf("near-expiry downloadCalls = %d, want 2", downloadCalls.Load())
	}
}

func TestCookieHTTPAdapterHashFileRangeRefreshesOnceOnCachedForbidden(t *testing.T) {
	var downloadCalls, rangeCalls atomic.Int32
	now := time.Unix(fixtureUploadTimestamp, 0).UTC()
	staleURL := fmt.Sprintf("https://range.test/stale.mkv?t=%d&c=1&f=1", fixtureUploadTimestamp+600)
	freshURL := fmt.Sprintf("https://range.test/fresh.mkv?t=%d&c=1&f=1", fixtureUploadTimestamp+600)

	adapter, err := newCookieHTTPAdapter(httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "range.test" {
			call := rangeCalls.Add(1)
			switch call {
			case 1:
				return rangeHTTPResponse(http.StatusPartialContent, "bytes 0-9/1024", []byte("0123456789")), nil
			case 2:
				if request.URL.Path != "/stale.mkv" {
					t.Fatalf("expected cached stale URL first, got %s", request.URL.Path)
				}
				return rangeHTTPResponse(http.StatusForbidden, "", []byte("expired")), nil
			case 3:
				if request.URL.Path != "/fresh.mkv" {
					t.Fatalf("expected refreshed URL on retry, got %s", request.URL.Path)
				}
				return rangeHTTPResponse(http.StatusPartialContent, "bytes 10-19/1024", []byte("abcdefghij")), nil
			default:
				return rangeHTTPResponse(http.StatusForbidden, "", []byte("still-forbidden")), nil
			}
		}
		downloadCalls.Add(1)
		return jsonHTTPResponse(http.StatusOK, `{"state":true,"data":"encrypted-response"}`), nil
	}), "https://provider.test/app/uploadinfo", "https://provider.test/files/shasearch", "https://provider.test/4.0/initupload.php")
	if err != nil {
		t.Fatalf("newCookieHTTPAdapter() error = %v", err)
	}
	adapter.now = func() time.Time { return now }
	adapter.downloadEncrypt = func([]byte) (string, error) { return "encrypted-request", nil }
	adapter.downloadDecrypt = func(string) ([]byte, error) {
		if downloadCalls.Load() == 1 {
			return downloadResponseJSON(fixtureDownloadPickCode, staleURL), nil
		}
		return downloadResponseJSON(fixtureDownloadPickCode, freshURL), nil
	}
	adapter.downloadHostAllowed = func(host string) bool { return host == "range.test" }

	file := File{ID: "789", PickCode: fixtureDownloadPickCode, Size: 1024}
	if _, err := adapter.HashFileRange(context.Background(), fixtureCredential(), FileRangeRequest{
		File:  file,
		Range: ByteRange{Start: 0, End: 9},
	}); err != nil {
		t.Fatalf("seed HashFileRange() error = %v", err)
	}

	// 命中缓存但 CDN 返回 403，应自动失效并重签 1 次后成功。
	got, err := adapter.HashFileRange(context.Background(), fixtureCredential(), FileRangeRequest{
		File:  file,
		Range: ByteRange{Start: 10, End: 19},
	})
	if err != nil {
		t.Fatalf("403 refresh HashFileRange() error = %v", err)
	}
	want := fmt.Sprintf("%X", sha1.Sum([]byte("abcdefghij")))
	if got.SHA1 != want {
		t.Fatalf("refreshed hash = %s, want %s", got.SHA1, want)
	}
	if downloadCalls.Load() != 2 || rangeCalls.Load() != 3 {
		t.Fatalf("after 403 refresh calls download=%d range=%d, want 2 and 3", downloadCalls.Load(), rangeCalls.Load())
	}

	// 持续 403 时最多重签 1 次后返回失败，避免死循环。
	_, err = adapter.HashFileRange(context.Background(), fixtureCredential(), FileRangeRequest{
		File:  file,
		Range: ByteRange{Start: 10, End: 19},
	})
	if !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("persistent 403 error = %v, want ErrProviderUnavailable", err)
	}
	if downloadCalls.Load() != 3 || rangeCalls.Load() != 5 {
		t.Fatalf("persistent 403 must stop after one refresh: download=%d range=%d, want 3 and 5", downloadCalls.Load(), rangeCalls.Load())
	}
}
