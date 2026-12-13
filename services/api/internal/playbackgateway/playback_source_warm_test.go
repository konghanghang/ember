package playbackgateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/konghang/ember/backend/internal/services/directplay"
)

// warmRecordingDirectPlay 记录 Gateway 投递的预热路径，不执行任何 115 操作。
type warmRecordingDirectPlay struct {
	mu     sync.Mutex
	paths  []string
	accept bool
}

func (service *warmRecordingDirectPlay) ResolveMediaPath(context.Context, directplay.MediaPathResolveRequest) (directplay.RedirectCandidate, error) {
	return directplay.RedirectCandidate{}, directplay.ErrPathNotMapped
}

// WarmSource 只记录请求路径并返回预设受理结果。
func (service *warmRecordingDirectPlay) WarmSource(_ context.Context, request directplay.SourceWarmRequest) bool {
	service.mu.Lock()
	defer service.mu.Unlock()
	service.paths = append(service.paths, request.Path)
	return service.accept
}

func (service *warmRecordingDirectPlay) snapshot() []string {
	service.mu.Lock()
	defer service.mu.Unlock()
	return append([]string(nil), service.paths...)
}

// TestPlaybackInfoProofDispatchesSourceWarm 锁定凭证写入后按已接受的 MediaSource 投递预热，且响应字节不变。
func TestPlaybackInfoProofDispatchesSourceWarm(t *testing.T) {
	service := &warmRecordingDirectPlay{accept: true}
	gateway := newTransferIntentGateway(t, service, http.StatusOK, transferIntentResponse)

	request := httptest.NewRequest(http.MethodPost, "/Items/item-1/PlaybackInfo", strings.NewReader(`{"IsPlayback":true}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(accessTokenHeader, fixtureAccessToken)
	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, request)

	if response.Code != http.StatusOK || response.Body.String() != transferIntentResponse {
		t.Fatalf("PlaybackInfo response changed: status=%d body=%q", response.Code, response.Body.String())
	}
	if paths := service.snapshot(); len(paths) != 1 || paths[0] != "/mnt/media/fixture.mkv" {
		t.Fatalf("warm paths = %q", paths)
	}
}

// TestPlaybackInfoSourceWarmIsBoundedAndDeduplicated 锁定单次响应最多投递两个不同路径。
func TestPlaybackInfoSourceWarmIsBoundedAndDeduplicated(t *testing.T) {
	body := `{"MediaSources":[` +
		`{"Id":"source-1","ItemId":"item-1","Path":"/mnt/media/a.mkv","Container":"mkv","SupportsDirectPlay":true},` +
		`{"Id":"source-2","ItemId":"item-1","Path":"/mnt/media/a.mkv","Container":"mkv","SupportsDirectPlay":true},` +
		`{"Id":"source-3","ItemId":"item-1","Path":"/mnt/media/b.mkv","Container":"mkv","SupportsDirectPlay":true},` +
		`{"Id":"source-4","ItemId":"item-1","Path":"/mnt/media/c.mkv","Container":"mkv","SupportsDirectPlay":true}` +
		`],"PlaySessionId":"session-1"}`
	service := &warmRecordingDirectPlay{}
	gateway := newTransferIntentGateway(t, service, http.StatusOK, body)

	sendTransferIntentPlaybackInfo(gateway, `{}`)

	if paths := service.snapshot(); len(paths) != 2 || paths[0] != "/mnt/media/a.mkv" || paths[1] != "/mnt/media/b.mkv" {
		t.Fatalf("warm paths = %q", paths)
	}
}

// TestPlaybackInfoWithoutAcceptedProofDoesNotWarm 锁定未写入凭证的响应不触发预热。
func TestPlaybackInfoWithoutAcceptedProofDoesNotWarm(t *testing.T) {
	for _, body := range []string{
		`{"MediaSources":[],"PlaySessionId":"session-1"}`,
		`{"MediaSources":[{"Id":"source-1","ItemId":"item-1","Path":"/mnt/media/fixture.iso","Container":"iso","SupportsDirectPlay":false}],"PlaySessionId":"session-1"}`,
	} {
		service := &warmRecordingDirectPlay{accept: true}
		gateway := newTransferIntentGateway(t, service, http.StatusOK, body)

		sendTransferIntentPlaybackInfo(gateway, `{"IsPlayback":true}`)

		if paths := service.snapshot(); len(paths) != 0 {
			t.Fatalf("body %s warmed %q", body, paths)
		}
	}
}

// 生产 DirectPlay 必须实现预热接口，否则可选断言会静默关闭预热。
var _ directPlaySourceWarmer = (*directplay.Service)(nil)

// TestPlaybackInfoRetainedIntentDispatchesSourceWarmWithoutProof 锁定显式起播但 SupportsDirectPlay=false 时
// 仍会投递只读预热，同时不写入普通播放凭证、不篡改上游响应字节。
func TestPlaybackInfoRetainedIntentDispatchesSourceWarmWithoutProof(t *testing.T) {
	unsupported := strings.Replace(transferIntentResponse, `"SupportsDirectPlay":true`, `"SupportsDirectPlay":false`, 1)
	service := &warmRecordingDirectPlay{accept: true}
	gateway := newTransferIntentGateway(t, service, http.StatusOK, unsupported)

	request := httptest.NewRequest(http.MethodPost, "/Items/item-1/PlaybackInfo", strings.NewReader(`{"IsPlayback":true,"MediaSourceId":"source-1"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(accessTokenHeader, fixtureAccessToken)
	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, request)

	if response.Code != http.StatusOK || response.Body.String() != unsupported {
		t.Fatalf("PlaybackInfo response changed: status=%d body=%q", response.Code, response.Body.String())
	}
	if gateway.proofs.Len() != 0 {
		t.Fatalf("unsupported direct play must not write normal proof, got len=%d", gateway.proofs.Len())
	}
	if paths := service.snapshot(); len(paths) != 1 || paths[0] != "/mnt/media/fixture.mkv" {
		t.Fatalf("warm paths = %q, want [/mnt/media/fixture.mkv]", paths)
	}
}

// TestPlaybackInfoRetainedIntentWarmBoundaries 锁定意图预热分支的负向边界：
// 无明确起播、字段非法/冲突、选源错配、远程/ISO/HLS 媒体或上游异常时均不得触发预热。
func TestPlaybackInfoRetainedIntentWarmBoundaries(t *testing.T) {
	unsupported := strings.Replace(transferIntentResponse, `"SupportsDirectPlay":true`, `"SupportsDirectPlay":false`, 1)
	for _, tc := range []struct {
		name         string
		url          string
		requestBody  string
		statusCode   int
		responseBody string
	}{
		{
			name:         "missing intent",
			requestBody:  `{}`,
			responseBody: unsupported,
		},
		{
			name:         "false intent",
			requestBody:  `{"IsPlayback":false}`,
			responseBody: unsupported,
		},
		{
			name:         "duplicate intent field",
			requestBody:  `{"IsPlayback":true,"isPlayback":true}`,
			responseBody: unsupported,
		},
		{
			name:         "query IsPlayback conflict",
			url:          "/Items/item-1/PlaybackInfo?IsPlayback=true",
			requestBody:  `{"IsPlayback":true}`,
			responseBody: unsupported,
		},
		{
			name:         "mismatched mediaSourceId",
			requestBody:  `{"IsPlayback":true,"MediaSourceId":"other"}`,
			responseBody: unsupported,
		},
		{
			name:        "ambiguous multi source without selection",
			requestBody: `{"IsPlayback":true}`,
			responseBody: `{"MediaSources":[` +
				`{"Id":"source-1","ItemId":"item-1","Path":"/mnt/media/a.mkv","Container":"mkv","SupportsDirectPlay":false},` +
				`{"Id":"source-2","ItemId":"item-1","Path":"/mnt/media/b.mkv","Container":"mkv","SupportsDirectPlay":false}` +
				`],"PlaySessionId":"session-1"}`,
		},
		{
			name:         "remote source",
			requestBody:  `{"IsPlayback":true}`,
			responseBody: strings.Replace(unsupported, `"Container"`, `"IsRemote":true,"Container"`, 1),
		},
		{
			name:         "iso container",
			requestBody:  `{"IsPlayback":true}`,
			responseBody: `{"MediaSources":[{"Id":"source-1","ItemId":"item-1","Path":"/mnt/media/fixture.iso","Container":"iso","SupportsDirectPlay":false}],"PlaySessionId":"session-1"}`,
		},
		{
			name:         "hls manifest container",
			requestBody:  `{"IsPlayback":true}`,
			responseBody: `{"MediaSources":[{"Id":"source-1","ItemId":"item-1","Path":"/mnt/media/fixture.m3u8","Container":"m3u8","SupportsDirectPlay":false}],"PlaySessionId":"session-1"}`,
		},
		{
			name:         "upstream error code",
			requestBody:  `{"IsPlayback":true}`,
			responseBody: strings.Replace(unsupported, `"PlaySessionId"`, `"ErrorCode":"NotAllowed","PlaySessionId"`, 1),
		},
		{
			name:         "upstream non-200 status",
			requestBody:  `{"IsPlayback":true}`,
			statusCode:   http.StatusInternalServerError,
			responseBody: unsupported,
		},
		{
			name:         "invalid response json",
			requestBody:  `{"IsPlayback":true}`,
			responseBody: `{not-json`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := tc.statusCode
			if status == 0 {
				status = http.StatusOK
			}
			service := &warmRecordingDirectPlay{accept: true}
			gateway := newTransferIntentGateway(t, service, status, tc.responseBody)
			targetURL := tc.url
			if targetURL == "" {
				targetURL = "/Items/item-1/PlaybackInfo"
			}
			request := httptest.NewRequest(http.MethodPost, targetURL, strings.NewReader(tc.requestBody))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(accessTokenHeader, fixtureAccessToken)
			gateway.ServeHTTP(httptest.NewRecorder(), request)

			if paths := service.snapshot(); len(paths) != 0 {
				t.Fatalf("expected no warm paths, got %q", paths)
			}
		})
	}
}

// TestPlaybackInfoWarmDeduplicatesAcrossProofsAndIntents 锁定普通 proof 与显式起播意图跨集合去重及总量上限。
func TestPlaybackInfoWarmDeduplicatesAcrossProofsAndIntents(t *testing.T) {
	t.Run("same path deduplicated", func(t *testing.T) {
		body := `{"MediaSources":[` +
			`{"Id":"source-1","ItemId":"item-1","Path":"/mnt/media/a.mkv","Container":"mkv","SupportsDirectPlay":true},` +
			`{"Id":"source-2","ItemId":"item-1","Path":"/mnt/media/a.mkv","Container":"mkv","SupportsDirectPlay":false}` +
			`],"PlaySessionId":"session-1"}`
		service := &warmRecordingDirectPlay{accept: true}
		gateway := newTransferIntentGateway(t, service, http.StatusOK, body)
		sendTransferIntentPlaybackInfo(gateway, `{"IsPlayback":true,"MediaSourceId":"source-2"}`)

		if paths := service.snapshot(); len(paths) != 1 || paths[0] != "/mnt/media/a.mkv" {
			t.Fatalf("warm paths = %q, want [/mnt/media/a.mkv]", paths)
		}
	})

	t.Run("distinct proof and intent both warmed", func(t *testing.T) {
		body := `{"MediaSources":[` +
			`{"Id":"source-1","ItemId":"item-1","Path":"/mnt/media/a.mkv","Container":"mkv","SupportsDirectPlay":true},` +
			`{"Id":"source-2","ItemId":"item-1","Path":"/mnt/media/b.mkv","Container":"mkv","SupportsDirectPlay":false}` +
			`],"PlaySessionId":"session-1"}`
		service := &warmRecordingDirectPlay{accept: true}
		gateway := newTransferIntentGateway(t, service, http.StatusOK, body)
		sendTransferIntentPlaybackInfo(gateway, `{"IsPlayback":true,"MediaSourceId":"source-2"}`)

		if paths := service.snapshot(); len(paths) != 2 || paths[0] != "/mnt/media/a.mkv" || paths[1] != "/mnt/media/b.mkv" {
			t.Fatalf("warm paths = %q, want [/mnt/media/a.mkv /mnt/media/b.mkv]", paths)
		}
	})

	t.Run("total cap enforced across proofs and intents", func(t *testing.T) {
		body := `{"MediaSources":[` +
			`{"Id":"source-1","ItemId":"item-1","Path":"/mnt/media/a.mkv","Container":"mkv","SupportsDirectPlay":true},` +
			`{"Id":"source-2","ItemId":"item-1","Path":"/mnt/media/b.mkv","Container":"mkv","SupportsDirectPlay":true},` +
			`{"Id":"source-3","ItemId":"item-1","Path":"/mnt/media/c.mkv","Container":"mkv","SupportsDirectPlay":false}` +
			`],"PlaySessionId":"session-1"}`
		service := &warmRecordingDirectPlay{accept: true}
		gateway := newTransferIntentGateway(t, service, http.StatusOK, body)
		sendTransferIntentPlaybackInfo(gateway, `{"IsPlayback":true,"MediaSourceId":"source-3"}`)

		if paths := service.snapshot(); len(paths) != 2 || paths[0] != "/mnt/media/a.mkv" || paths[1] != "/mnt/media/b.mkv" {
			t.Fatalf("warm paths = %q, want [/mnt/media/a.mkv /mnt/media/b.mkv]", paths)
		}
	})
}

// TestPlaybackInfoSupersededPublicationDoesNotWarmIntent 锁定被较新响应取代的旧观察不得触发意图预热。
func TestPlaybackInfoSupersededPublicationDoesNotWarmIntent(t *testing.T) {
	unsupported := strings.Replace(transferIntentResponse, `"SupportsDirectPlay":true`, `"SupportsDirectPlay":false`, 1)
	service := &warmRecordingDirectPlay{accept: true}
	gateway := newTransferIntentGateway(t, service, http.StatusOK, unsupported)

	principal := fixturePrincipal()
	routeContext := requestRouteContext{
		principal:            &principal,
		playbackInfoEligible: true,
		playbackInfoItemID:   "item-1",
		playbackInfoIntent:   playbackTransferIntent{requested: true, mediaSourceID: "source-1"},
	}

	// 在旧响应读取期间模拟较新的客户端观察抢先发布，使旧响应的 publishClientEvidence 返回 published=false。
	olderBody := &blockingReader{
		data: []byte(unsupported),
		onRead: func() {
			newerGuard := gateway.proofs.BeginClient(principal.MappingID, "item-1")
			defer gateway.proofs.ReleasePublication(newerGuard)
			gateway.proofs.PublishClient(newerGuard, nil)
		},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       olderBody,
	}
	if err := gateway.observePlaybackInfoResponse(resp, routeContext); err != nil {
		t.Fatalf("observePlaybackInfoResponse error = %v", err)
	}
	if paths := service.snapshot(); len(paths) != 0 {
		t.Fatalf("superseded observation must not warm, got %q", paths)
	}
}

type blockingReader struct {
	data   []byte
	offset int
	once   sync.Once
	onRead func()
}

func (r *blockingReader) Read(p []byte) (int, error) {
	r.once.Do(func() {
		if r.onRead != nil {
			r.onRead()
		}
	})
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.offset:])
	r.offset += n
	return n, nil
}

func (r *blockingReader) Close() error { return nil }
