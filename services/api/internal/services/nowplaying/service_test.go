package nowplaying

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
)

type fakeSourceStore struct {
	records map[playbacksource.Key]playbacksource.Record
	err     error
}

func (f fakeSourceStore) Record(context.Context, playbacksource.Key, playbacksource.Record) error {
	return nil
}
func (f fakeSourceStore) Refresh(context.Context, playbacksource.Key) error { return nil }
func (f fakeSourceStore) Delete(context.Context, playbacksource.Key) error  { return nil }
func (f fakeSourceStore) BatchGet(context.Context, []playbacksource.Key) (map[playbacksource.Key]playbacksource.Record, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.records, nil
}

func playingSession(id, userID, deviceID, itemID, path, lastActivity string) embyint.EmbySession {
	return embyint.EmbySession{
		ID:               id,
		UserID:           userID,
		UserName:         "name-" + userID,
		Client:           "Infuse",
		DeviceName:       "device-" + deviceID,
		DeviceID:         deviceID,
		RemoteEndPoint:   "203.0.113.7",
		LastActivityDate: lastActivity,
		NowPlayingItem: &embyint.EmbyNowPlayingItem{
			ID:           itemID,
			Name:         "item-" + itemID,
			Type:         "Movie",
			RunTimeTicks: 72_000_000_000,
			Path:         path,
		},
		PlayState: &embyint.EmbyPlayState{PositionTicks: 36_000_000_000, PlayMethod: "DirectPlay"},
	}
}

func newTestService(fetch func() ([]embyint.EmbySession, error), store playbacksource.Store, embyIDs map[string]string) *Service {
	svc := NewServiceWithDeps(fetch, store, func(_ context.Context, userID string) (string, error) {
		return embyIDs[userID], nil
	})
	return svc
}

func TestUserSessionsReturnsOnlyCurrentUserSortedByActivity(t *testing.T) {
	fetch := func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{
			playingSession("s1", "emby-a", "dev-1", "item-1", "/m/a.mkv", "2026-12-09T05:00:00.0000000Z"),
			playingSession("s2", "emby-b", "dev-2", "item-2", "/m/b.mkv", "2026-12-09T06:00:00.0000000Z"),
			playingSession("s3", "emby-a", "dev-3", "item-3", "/m/c.mkv", "2026-12-09T07:00:00.0000000Z"),
			{ID: "idle", UserID: "emby-a", DeviceID: "dev-4"},
		}, nil
	}
	svc := newTestService(fetch, playbacksource.NoopStore{}, map[string]string{"u-1": "emby-a"})

	got, err := svc.UserSessions(context.Background(), "u-1")
	if err != nil {
		t.Fatalf("UserSessions error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 sessions, got %d: %+v", len(got), got)
	}
	if got[0].ItemName != "item-item-3" || got[1].ItemName != "item-item-1" {
		t.Fatalf("want newest first, got %q then %q", got[0].ItemName, got[1].ItemName)
	}
}

func TestUserSessionsUnboundUserReturnsEmptyWithoutFetching(t *testing.T) {
	called := false
	fetch := func() ([]embyint.EmbySession, error) {
		called = true
		return nil, nil
	}
	svc := newTestService(fetch, playbacksource.NoopStore{}, map[string]string{})

	got, err := svc.UserSessions(context.Background(), "u-unbound")
	if err != nil {
		t.Fatalf("UserSessions error: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("want empty non-nil slice, got %#v", got)
	}
	if called {
		t.Fatal("unbound user must not trigger Emby fetch")
	}
}

func TestUserSessionsMapsSourceTypeAndPlaybackFields(t *testing.T) {
	sessions := []embyint.EmbySession{
		playingSession("s1", "emby-a", "dev-1", "item-1", "/m/1.mkv", "2026-12-09T01:00:00Z"),
		playingSession("s2", "emby-a", "dev-2", "item-2", "/m/2.mkv", "2026-12-09T02:00:00Z"),
		playingSession("s3", "emby-a", "dev-3", "item-3", "/m/3.mkv", "2026-12-09T03:00:00Z"),
		playingSession("s4", "emby-a", "dev-4", "item-4", "/m/4.strm", "2026-12-09T04:00:00Z"),
		playingSession("s5", "emby-a", "dev-5", "item-5", "/m/5.mkv", "2026-12-09T05:00:00Z"),
	}
	episode := &sessions[4]
	episode.NowPlayingItem.Type = "Episode"
	episode.NowPlayingItem.SeriesName = "Show"
	episode.NowPlayingItem.ParentIndexNumber = 2
	episode.NowPlayingItem.IndexNumber = 5
	episode.PlayState.IsPaused = true
	episode.PlayState.PlayMethod = "SomethingNew"

	store := fakeSourceStore{records: map[playbacksource.Key]playbacksource.Record{
		{EmbyUserID: "emby-a", DeviceID: "dev-1", ItemID: "item-1"}: {Source: playbacksource.SourceLocal},
		{EmbyUserID: "emby-a", DeviceID: "dev-2", ItemID: "item-2"}: {Source: playbacksource.SourceP115Transfer, AccountOwner: "personal", CacheHit: true},
		{EmbyUserID: "emby-a", DeviceID: "dev-3", ItemID: "item-3"}: {Source: playbacksource.SourceP115Reuse},
	}}
	svc := newTestService(func() ([]embyint.EmbySession, error) { return sessions, nil }, store, map[string]string{"u-1": "emby-a"})

	got, err := svc.UserSessions(context.Background(), "u-1")
	if err != nil {
		t.Fatalf("UserSessions error: %v", err)
	}
	bySource := map[string]string{}
	for _, s := range got {
		bySource[s.ItemName] = s.SourceType
	}
	want := map[string]string{
		"item-item-1": SourceTypeLocal,
		"item-item-2": SourceTypeP115,
		"item-item-3": SourceTypeP115,
		"item-item-4": SourceTypeEmby,
		"item-item-5": SourceTypeEmby,
	}
	for name, w := range want {
		if bySource[name] != w {
			t.Errorf("%s: want sourceType %q, got %q", name, w, bySource[name])
		}
	}

	ep := got[0]
	if ep.ItemType != "Episode" || ep.SeriesName != "Show" || ep.SeasonNumber != 2 || ep.EpisodeNumber != 5 {
		t.Fatalf("episode fields not mapped: %+v", ep)
	}
	if !ep.IsPaused || ep.PlayMethod != "" {
		t.Fatalf("want paused with unknown playMethod blanked, got paused=%v method=%q", ep.IsPaused, ep.PlayMethod)
	}
	last := got[len(got)-1]
	if last.PlayMethod != "DirectPlay" || last.PositionTicks != 36_000_000_000 || last.RunTimeTicks != 72_000_000_000 {
		t.Fatalf("playback fields not mapped: %+v", last)
	}
	if last.RemoteEndpoint != "203.0.113.7" || last.DeviceName != "device-dev-1" || last.ClientName != "Infuse" {
		t.Fatalf("device fields not mapped: %+v", last)
	}
}

func TestUserSessionJSONExcludesInternalFields(t *testing.T) {
	svc := newTestService(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{playingSession("sess-secret", "emby-a", "dev-secret", "item-secret", "/secret/path.mkv", "")}, nil
	}, fakeSourceStore{records: map[playbacksource.Key]playbacksource.Record{
		{EmbyUserID: "emby-a", DeviceID: "dev-secret", ItemID: "item-secret"}: {Source: playbacksource.SourceP115Reuse, AccountOwner: "system", CacheHit: true},
	}}, map[string]string{"u-1": "emby-a"})

	got, err := svc.UserSessions(context.Background(), "u-1")
	if err != nil {
		t.Fatalf("UserSessions error: %v", err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, forbidden := range []string{"sess-secret", "\"dev-secret\"", "\"item-secret\"", "/secret/path", "emby-a", "accountOwner", "cacheHit", "system", "name-emby-a"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("user payload leaks %q: %s", forbidden, body)
		}
	}
}

func TestActiveSessionsCachesSuccessfulFetchWithinTTL(t *testing.T) {
	calls := 0
	svc := newTestService(func() ([]embyint.EmbySession, error) {
		calls++
		return []embyint.EmbySession{playingSession("s1", "emby-a", "dev-1", "item-1", "/m/a.mkv", "")}, nil
	}, playbacksource.NoopStore{}, nil)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if _, err := svc.ActiveSessions(context.Background()); err != nil {
			t.Fatalf("ActiveSessions error: %v", err)
		}
	}
	if calls != 1 {
		t.Fatalf("want 1 Emby fetch within TTL, got %d", calls)
	}

	now = now.Add(sessionCacheTTL + time.Millisecond)
	if _, err := svc.ActiveSessions(context.Background()); err != nil {
		t.Fatalf("ActiveSessions error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("want refetch after TTL, got %d calls", calls)
	}
}

func TestActiveSessionsDoesNotCacheFailure(t *testing.T) {
	calls := 0
	svc := newTestService(func() ([]embyint.EmbySession, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("connect refused")
		}
		return nil, nil
	}, playbacksource.NoopStore{}, nil)

	if _, err := svc.ActiveSessions(context.Background()); !errors.Is(err, ErrSessionsUnavailable) {
		t.Fatalf("want ErrSessionsUnavailable, got %v", err)
	}
	if _, err := svc.ActiveSessions(context.Background()); err != nil {
		t.Fatalf("second call should refetch and succeed, got %v", err)
	}
	if calls != 2 {
		t.Fatalf("failure must not be cached, got %d calls", calls)
	}
}

func TestActiveSessionsResolvesGatewayRecordAndFallback(t *testing.T) {
	store := fakeSourceStore{records: map[playbacksource.Key]playbacksource.Record{
		{EmbyUserID: "emby-a", DeviceID: "dev-1", ItemID: "item-1"}: {Source: playbacksource.SourceP115Transfer, AccountOwner: "personal", CacheHit: true},
	}}
	svc := newTestService(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{
			playingSession("s1", "emby-a", "dev-1", "item-1", "/m/a.mkv", ""),
			playingSession("s2", "emby-b", "dev-2", "item-2", "/m/b.strm", ""),
			{ID: "idle", UserID: "emby-c"},
		}, nil
	}, store, nil)

	got, err := svc.ActiveSessions(context.Background())
	if err != nil {
		t.Fatalf("ActiveSessions error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("admin view keeps all sessions, got %d", len(got))
	}
	if got[0].Source == nil || *got[0].Source != (playbacksource.Record{Source: playbacksource.SourceP115Transfer, AccountOwner: "personal", CacheHit: true}) {
		t.Fatalf("gateway record not applied: %+v", got[0].Source)
	}
	if got[1].Source == nil || got[1].Source.Source != playbacksource.SourceEmbySTRM {
		t.Fatalf("strm fallback not applied: %+v", got[1].Source)
	}
	if got[2].Source != nil {
		t.Fatalf("idle session must not carry source: %+v", got[2].Source)
	}
}

func TestActiveSessionsRefinesEmbyDirectFallbackUsingSTRMItemPath(t *testing.T) {
	store := fakeSourceStore{records: map[playbacksource.Key]playbacksource.Record{
		{EmbyUserID: "emby-a", DeviceID: "dev-1", ItemID: "item-1"}: {Source: playbacksource.SourceEmbyDirect},
		{EmbyUserID: "emby-b", DeviceID: "dev-2", ItemID: "item-2"}: {Source: playbacksource.SourceEmbyDirect},
		{EmbyUserID: "emby-c", DeviceID: "dev-3", ItemID: "item-3"}: {Source: playbacksource.SourceP115Transfer, AccountOwner: "system"},
		{EmbyUserID: "emby-d", DeviceID: "dev-4", ItemID: "item-4"}: {Source: playbacksource.SourceLocal},
	}}
	svc := newTestService(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{
			playingSession("s1", "emby-a", "dev-1", "item-1", "/mnt/storage/strm/show/ep1.strm", ""),
			playingSession("s2", "emby-b", "dev-2", "item-2", "/mnt/media/movie.mkv", ""),
			playingSession("s3", "emby-c", "dev-3", "item-3", "/mnt/storage/strm/show/ep3.strm", ""),
			playingSession("s4", "emby-d", "dev-4", "item-4", "/mnt/storage/strm/show/ep4.strm", ""),
		}, nil
	}, store, nil)

	got, err := svc.ActiveSessions(context.Background())
	if err != nil {
		t.Fatalf("ActiveSessions error: %v", err)
	}
	byID := map[string]playbacksource.Record{}
	for _, sess := range got {
		if sess.Source != nil {
			byID[sess.ID] = *sess.Source
		}
	}
	if byID["s1"].Source != playbacksource.SourceEmbySTRM {
		t.Fatalf("emby_direct fallback on .strm item should resolve to emby_strm, got %+v", byID["s1"])
	}
	if byID["s2"].Source != playbacksource.SourceEmbyDirect {
		t.Fatalf("emby_direct fallback on non-strm item must stay emby_direct, got %+v", byID["s2"])
	}
	if byID["s3"].Source != playbacksource.SourceP115Transfer {
		t.Fatalf("p115 source on .strm item must not be overridden, got %+v", byID["s3"])
	}
	if byID["s4"].Source != playbacksource.SourceLocal {
		t.Fatalf("local source on .strm item must not be overridden, got %+v", byID["s4"])
	}
}

func TestActiveSessionsSortsByStableKeys(t *testing.T) {
	named := func(sess embyint.EmbySession, userName, deviceName string) embyint.EmbySession {
		sess.UserName = userName
		sess.DeviceName = deviceName
		return sess
	}
	svc := newTestService(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{
			{ID: "idle-a", UserName: "alice", DeviceName: "TV"},
			named(playingSession("s-bob", "emby-b", "dev-1", "item-1", "/m/a.mkv", "2026-12-09T07:00:00Z"), "bob", "TV"),
			named(playingSession("s-alice-tv", "emby-a", "dev-2", "item-2", "/m/b.mkv", "2026-12-09T06:00:00Z"), "Alice", "TV"),
			named(playingSession("s-alice-ipad-2", "emby-a", "dev-3", "item-3", "/m/c.mkv", "2026-12-09T05:00:00Z"), "alice", "iPad"),
			named(playingSession("s-alice-ipad-1", "emby-a", "dev-4", "item-4", "/m/d.mkv", "2026-12-09T08:00:00Z"), "alice", "iPad"),
		}, nil
	}, playbacksource.NoopStore{}, nil)

	got, err := svc.ActiveSessions(context.Background())
	if err != nil {
		t.Fatalf("ActiveSessions error: %v", err)
	}
	want := []string{"s-alice-ipad-1", "s-alice-ipad-2", "s-alice-tv", "s-bob", "idle-a"}
	ids := make([]string, 0, len(got))
	for _, sess := range got {
		ids = append(ids, sess.ID)
	}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("want order %v, got %v", want, ids)
	}
}

func TestActiveSessionsFallsBackWhenSourceStoreFails(t *testing.T) {
	svc := newTestService(func() ([]embyint.EmbySession, error) {
		return []embyint.EmbySession{playingSession("s1", "emby-a", "dev-1", "item-1", "/m/a.mkv", "")}, nil
	}, fakeSourceStore{err: errors.New("redis down")}, nil)

	got, err := svc.ActiveSessions(context.Background())
	if err != nil {
		t.Fatalf("source store failure must not fail request: %v", err)
	}
	if got[0].Source == nil || got[0].Source.Source != playbacksource.SourceEmbyDirect {
		t.Fatalf("want emby_direct fallback, got %+v", got[0].Source)
	}
}
