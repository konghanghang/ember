package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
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

	handler := &SessionHandler{
		getSessions: func() ([]embyint.EmbySession, error) {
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
		},
		playbackSourceStore: stubPlaybackSourceStore{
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
		},
	}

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

	handler := &SessionHandler{
		getSessions: func() ([]embyint.EmbySession, error) {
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
		},
		playbackSourceStore: stubPlaybackSourceStore{
			err: errors.New("redis unavailable"),
		},
	}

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
