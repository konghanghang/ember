package p115

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestCookieHTTPAdapterInitRapidUploadCachesUploadInfoAcrossCalls(t *testing.T) {
	var uploadInfoCalls, uploadInitCalls atomic.Int32
	now := time.Unix(fixtureUploadTimestamp, 0).UTC()
	adapter, err := newCookieHTTPAdapter(httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/app/uploadinfo":
			uploadInfoCalls.Add(1)
			return jsonHTTPResponse(http.StatusOK, `{"state":true,"user_id":12345,"userkey":"fixture-user-key"}`), nil
		case "/4.0/initupload.php":
			uploadInitCalls.Add(1)
			return binaryHTTPResponse(http.StatusOK, encryptedUploadResponse(t, `{"status":2,"statuscode":0}`)), nil
		default:
			t.Fatalf("unexpected request path: %s", request.URL.Path)
			return nil, nil
		}
	}), "https://provider.test/app/uploadinfo", "https://provider.test/files/shasearch", "https://provider.test/4.0/initupload.php")
	if err != nil {
		t.Fatalf("newCookieHTTPAdapter() error = %v", err)
	}
	adapter.now = func() time.Time { return now }

	if _, err := adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest()); err != nil {
		t.Fatalf("first InitRapidUpload() error = %v", err)
	}
	if _, err := adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest()); err != nil {
		t.Fatalf("second InitRapidUpload() error = %v", err)
	}
	if uploadInfoCalls.Load() != 1 || uploadInitCalls.Load() != 2 {
		t.Fatalf("calls uploadInfo=%d uploadInit=%d, want 1 and 2", uploadInfoCalls.Load(), uploadInitCalls.Load())
	}

	// Cookie 变更时自动隔离缓存键并重新拉取 UploadInfo。
	rotated := fixtureCredential()
	rotated.Cookie = "UID=0012345_A1; CID=rotated; SEID=rotated"
	if _, err := adapter.InitRapidUpload(context.Background(), rotated, fixtureRapidUploadRequest()); err != nil {
		t.Fatalf("rotated InitRapidUpload() error = %v", err)
	}
	if uploadInfoCalls.Load() != 2 {
		t.Fatalf("rotated cookie uploadInfoCalls = %d, want 2", uploadInfoCalls.Load())
	}

	// TTL 过期后重新拉取 UploadInfo。
	now = now.Add(uploadInfoCacheTTL + time.Second)
	if _, err := adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest()); err != nil {
		t.Fatalf("expired InitRapidUpload() error = %v", err)
	}
	if uploadInfoCalls.Load() != 3 {
		t.Fatalf("expired cache uploadInfoCalls = %d, want 3", uploadInfoCalls.Load())
	}
}

// TestCookieHTTPAdapterInitRapidUploadDoesNotResendAfterResponsePhaseError 锁定请求已发出后的
// 响应阶段协议错误只失效 UploadInfo 缓存、不重发秒传写入；下一次调用重新拉取 UploadInfo。
func TestCookieHTTPAdapterInitRapidUploadDoesNotResendAfterResponsePhaseError(t *testing.T) {
	var uploadInfoCalls, uploadInitCalls atomic.Int32
	adapter, err := newCookieHTTPAdapter(httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/app/uploadinfo":
			uploadInfoCalls.Add(1)
			return jsonHTTPResponse(http.StatusOK, `{"state":true,"user_id":12345,"userkey":"fixture-user-key"}`), nil
		case "/4.0/initupload.php":
			if uploadInitCalls.Add(1) == 2 {
				// 命中缓存的第二次调用遇到响应解密失败，此时 115 可能已经处理了写入。
				return binaryHTTPResponse(http.StatusOK, []byte("not-encrypted")), nil
			}
			return binaryHTTPResponse(http.StatusOK, encryptedUploadResponse(t, `{"status":2,"statuscode":0}`)), nil
		default:
			t.Fatalf("unexpected request path: %s", request.URL.Path)
			return nil, nil
		}
	}), "https://provider.test/app/uploadinfo", "https://provider.test/files/shasearch", "https://provider.test/4.0/initupload.php")
	if err != nil {
		t.Fatalf("newCookieHTTPAdapter() error = %v", err)
	}
	adapter.now = func() time.Time { return time.Unix(fixtureUploadTimestamp, 0).UTC() }

	if _, err := adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest()); err != nil {
		t.Fatalf("seed InitRapidUpload() error = %v", err)
	}
	_, err = adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest())
	var protocolErr *RapidUploadProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Phase != RapidUploadPhaseResponseDecrypt {
		t.Fatalf("response-phase InitRapidUpload() error = %v, want response_decrypt protocol error", err)
	}
	if uploadInfoCalls.Load() != 1 || uploadInitCalls.Load() != 2 {
		t.Fatalf("response-phase error must not resend: uploadInfo=%d uploadInit=%d, want 1 and 2", uploadInfoCalls.Load(), uploadInitCalls.Load())
	}

	result, err := adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest())
	if err != nil || result.Status != RapidUploadReused {
		t.Fatalf("after invalidation InitRapidUpload() = %+v, %v", result, err)
	}
	if uploadInfoCalls.Load() != 2 || uploadInitCalls.Load() != 3 {
		t.Fatalf("invalidated cache must refetch once: uploadInfo=%d uploadInit=%d, want 2 and 3", uploadInfoCalls.Load(), uploadInitCalls.Load())
	}
}

// TestShouldRetryRapidUploadWithRefresh 锁定只有请求未发出或鉴权拒绝时允许刷新重试。
func TestShouldRetryRapidUploadWithRefresh(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"credential rejected", fmt.Errorf("wrapped: %w", ErrCredentialRejected), true},
		{"payload build", rapidUploadProtocolError(RapidUploadPhasePayloadBuild, nil, nil), true},
		{"request build", rapidUploadProtocolError(RapidUploadPhaseRequestBuild, nil, nil), true},
		{"response read", rapidUploadProtocolError(RapidUploadPhaseResponseRead, nil, nil), false},
		{"response too large", rapidUploadProtocolError(RapidUploadPhaseResponseTooLarge, nil, nil), false},
		{"response decrypt", rapidUploadProtocolError(RapidUploadPhaseResponseDecrypt, nil, nil), false},
		{"response map", rapidUploadProtocolError(RapidUploadPhaseResponseMap, nil, nil), false},
		{"generic protocol", protocolError("upload status missing"), false},
		{"provider unavailable", ErrProviderUnavailable, false},
	} {
		if got := shouldRetryRapidUploadWithRefresh(test.err); got != test.want {
			t.Fatalf("%s: shouldRetryRapidUploadWithRefresh() = %t, want %t", test.name, got, test.want)
		}
	}
}

func binaryHTTPResponse(statusCode int, body []byte) *http.Response {
	return rangeHTTPResponse(statusCode, "", body)
}
