package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/services/nowplaying"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
)

type stubPlaybackSourceStore struct {
	records map[playbacksource.Key]playbacksource.Record
	err     error
}

func (s stubPlaybackSourceStore) Record(context.Context, playbacksource.Key, playbacksource.Record) error {
	return nil
}

func (s stubPlaybackSourceStore) Refresh(context.Context, playbacksource.Key) error { return nil }
func (s stubPlaybackSourceStore) Delete(context.Context, playbacksource.Key) error  { return nil }
func (s stubPlaybackSourceStore) BatchGet(context.Context, []playbacksource.Key) (map[playbacksource.Key]playbacksource.Record, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.records, nil
}

func TestSessionHandlerGetActiveSessionsResolvesGatewayAndFallbackSources(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newSessionHandlerForTest(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{
			{
				ID:       "s1",
				UserID:   "emby-u1",
				UserName: "alice",
				DeviceID: "dev-1",
				NowPlayingItem: &embyint.EmbyNowPlayingItem{
					ID:   "item-1",
					Name: "Dune",
					Path: "/media/strm/Dune.strm",
				},
			},
			{
				ID:       "s2",
				UserID:   "emby-u2",
				UserName: "bob",
				DeviceID: "dev-2",
				NowPlayingItem: &embyint.EmbyNowPlayingItem{
					ID:   "item-2",
					Name: "Arrival",
					Path: "/media/strm/Arrival.strm",
				},
			},
			{
				ID:       "s3",
				UserID:   "emby-u3",
				UserName: "carol",
				DeviceID: "dev-3",
				NowPlayingItem: &embyint.EmbyNowPlayingItem{
					ID:   "item-3",
					Name: "Interstellar",
					Path: "/media/strm/Interstellar.strm",
				},
			},
			{
				ID:       "s4",
				UserID:   "emby-u4",
				UserName: "dave",
				DeviceID: "dev-4",
				NowPlayingItem: &embyint.EmbyNowPlayingItem{
					ID:   "item-4",
					Name: "Blade Runner",
					Path: "/media/local/BladeRunner.mkv",
				},
			},
		}, nil
	}, stubPlaybackSourceStore{
		records: map[playbacksource.Key]playbacksource.Record{
			{EmbyUserID: "emby-u1", DeviceID: "dev-1", ItemID: "item-1"}: {
				Source:       playbacksource.SourceP115Transfer,
				AccountOwner: "personal",
				CacheHit:     true,
			},
			{EmbyUserID: "emby-u2", DeviceID: "dev-2", ItemID: "item-2"}: {
				Source: playbacksource.SourceLocal,
			},
		},
	}, nil)

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/admin/sessions", nil)
	handler.GetActiveSessions(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", recorder.Code)
	}

	var body struct {
		Data []ActiveSession `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(body.Data) != 4 {
		t.Fatalf("expected 4 sessions, got %d", len(body.Data))
	}

	if body.Data[0].PlaybackSource == nil ||
		body.Data[0].PlaybackSource.Type != playbacksource.SourceP115Transfer ||
		body.Data[0].PlaybackSource.AccountOwner != "personal" ||
		!body.Data[0].PlaybackSource.CacheHit {
		t.Fatalf("unexpected s1 playbackSource: %+v", body.Data[0].PlaybackSource)
	}
	if body.Data[1].PlaybackSource == nil || body.Data[1].PlaybackSource.Type != playbacksource.SourceLocal {
		t.Fatalf("unexpected s2 playbackSource: %+v", body.Data[1].PlaybackSource)
	}
	if body.Data[2].PlaybackSource == nil || body.Data[2].PlaybackSource.Type != playbacksource.SourceEmbySTRM {
		t.Fatalf("unexpected s3 playbackSource: %+v", body.Data[2].PlaybackSource)
	}
	if body.Data[3].PlaybackSource == nil || body.Data[3].PlaybackSource.Type != playbacksource.SourceEmbyDirect {
		t.Fatalf("unexpected s4 playbackSource: %+v", body.Data[3].PlaybackSource)
	}
}

func TestSessionHandlerGetActiveSessionsDegradesGracefullyWhenSourceStoreFails(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := newSessionHandlerForTest(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{
			{
				ID:       "s1",
				UserID:   "emby-u1",
				DeviceID: "dev-1",
				NowPlayingItem: &embyint.EmbyNowPlayingItem{
					ID:   "item-1",
					Name: "Dune",
					Path: "/media/strm/Dune.strm",
				},
			},
		}, nil
	}, stubPlaybackSourceStore{
		err: errors.New("redis unavailable"),
	}, nil)

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/admin/sessions", nil)
	handler.GetActiveSessions(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status 200 on redis failure, got %d", recorder.Code)
	}
	var body struct {
		Data []ActiveSession `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(body.Data) != 1 || body.Data[0].PlaybackSource == nil || body.Data[0].PlaybackSource.Type != playbacksource.SourceEmbySTRM {
		t.Fatalf("expected graceful fallback to emby_strm, got %+v", body.Data)
	}
}

// newSessionHandlerForTest 用 fake 会话拉取、来源存储与用户映射构造处理器，不访问 Emby 与数据库。
func newSessionHandlerForTest(fetch func() ([]embyint.EmbySession, error), store playbacksource.Store, embyIDs map[string]string) *SessionHandler {
	return NewSessionHandlerWithService(nowplaying.NewServiceWithDeps(fetch, store, func(_ context.Context, userID string) (string, error) {
		return embyIDs[userID], nil
	}))
}

func TestSessionHandlerGetActiveSessionsReturns500WhenEmbyFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newSessionHandlerForTest(func() ([]embyint.EmbySession, error) {
		return nil, errors.New("connect refused")
	}, playbackSourceNoop(), nil)

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/admin/sessions", nil)
	handler.GetActiveSessions(ctx)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("admin keeps 500 on Emby failure, got %d", recorder.Code)
	}
}

func TestSessionHandlerGetCurrentUserNowPlayingReturnsOnlyOwnSessions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newSessionHandlerForTest(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{
			{ID: "s1", UserID: "emby-u1", DeviceID: "dev-1", DeviceName: "iPhone", RemoteEndPoint: "198.51.100.4",
				NowPlayingItem: &embyint.EmbyNowPlayingItem{ID: "item-1", Name: "Dune", Path: "/media/Dune.mkv"}},
			{ID: "s2", UserID: "emby-u2", DeviceID: "dev-2",
				NowPlayingItem: &embyint.EmbyNowPlayingItem{ID: "item-2", Name: "Arrival", Path: "/media/Arrival.mkv"}},
		}, nil
	}, playbackSourceNoop(), map[string]string{"u-1": "emby-u1"})

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/profile/now-playing?userId=u-2", nil)
	ctx.Set("userID", "u-1")
	handler.GetCurrentUserNowPlaying(ctx)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Data []nowplaying.UserSession `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Data) != 1 || body.Data[0].ItemName != "Dune" || body.Data[0].RemoteEndpoint != "198.51.100.4" || body.Data[0].SourceType != nowplaying.SourceTypeEmby {
		t.Fatalf("unexpected sessions: %+v", body.Data)
	}
}

func TestSessionHandlerGetCurrentUserNowPlayingReturns503WhenEmbyFails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newSessionHandlerForTest(func() ([]embyint.EmbySession, error) {
		return nil, errors.New("connect refused")
	}, playbackSourceNoop(), map[string]string{"u-1": "emby-u1"})

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/profile/now-playing", nil)
	ctx.Set("userID", "u-1")
	handler.GetCurrentUserNowPlaying(ctx)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", recorder.Code)
	}
}

func TestSessionHandlerGetCurrentUserNowPlayingRequiresLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newSessionHandlerForTest(func() ([]embyint.EmbySession, error) { return nil, nil }, playbackSourceNoop(), nil)

	ctx, recorder := newTestConfigContext(http.MethodGet, "/api/v1/profile/now-playing", nil)
	handler.GetCurrentUserNowPlaying(ctx)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", recorder.Code)
	}
}

func playbackSourceNoop() playbacksource.Store { return playbacksource.NoopStore{} }
