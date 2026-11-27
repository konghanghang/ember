package p115

import (
	"context"
	"errors"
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

func TestCookieHTTPAdapterInitRapidUploadInvalidatesAndRefreshesOnceOnCachedFailure(t *testing.T) {
	var uploadInfoCalls, uploadInitCalls atomic.Int32
	adapter, err := newCookieHTTPAdapter(httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/app/uploadinfo":
			call := uploadInfoCalls.Add(1)
			if call == 1 {
				return jsonHTTPResponse(http.StatusOK, `{"state":true,"user_id":12345,"userkey":"stale-user-key"}`), nil
			}
			return jsonHTTPResponse(http.StatusOK, `{"state":true,"user_id":12345,"userkey":"fresh-user-key"}`), nil
		case "/4.0/initupload.php":
			call := uploadInitCalls.Add(1)
			switch call {
			case 1:
				// 首次调用填充缓存。
				return binaryHTTPResponse(http.StatusOK, encryptedUploadResponse(t, `{"status":2,"statuscode":0}`)), nil
			case 2:
				// 第二次命中缓存但遇协议错误，应触发失效并单次刷新重试。
				return binaryHTTPResponse(http.StatusOK, []byte("not-encrypted")), nil
			case 3:
				return binaryHTTPResponse(http.StatusOK, encryptedUploadResponse(t, `{"status":2,"statuscode":0}`)), nil
			default:
				// 第三次对外调用：先命中缓存失败，刷新一次后依然失败，不再继续重试。
				return binaryHTTPResponse(http.StatusOK, []byte("still-invalid")), nil
			}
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
	result, err := adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest())
	if err != nil || result.Status != RapidUploadReused {
		t.Fatalf("refresh retry InitRapidUpload() = %+v, %v", result, err)
	}
	if uploadInfoCalls.Load() != 2 || uploadInitCalls.Load() != 3 {
		t.Fatalf("after single refresh calls uploadInfo=%d uploadInit=%d, want 2 and 3", uploadInfoCalls.Load(), uploadInitCalls.Load())
	}

	_, err = adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest())
	if !errors.Is(err, ErrProviderProtocol) {
		t.Fatalf("persistent failure error = %v, want ErrProviderProtocol", err)
	}
	if uploadInfoCalls.Load() != 3 || uploadInitCalls.Load() != 5 {
		t.Fatalf("persistent failure must stop after one refresh: uploadInfo=%d uploadInit=%d, want 3 and 5", uploadInfoCalls.Load(), uploadInitCalls.Load())
	}
}

func binaryHTTPResponse(statusCode int, body []byte) *http.Response {
	return rangeHTTPResponse(statusCode, "", body)
}
