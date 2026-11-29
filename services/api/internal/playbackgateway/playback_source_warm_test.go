package playbackgateway

import (
	"context"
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
func (service *warmRecordingDirectPlay) WarmSource(request directplay.SourceWarmRequest) bool {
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
