package p115quota

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	redis "github.com/redis/go-redis/v9"
)

func newTestRedisLeaseStore(t *testing.T) (*RedisLeaseStore, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store, err := NewRedisLeaseStore(client)
	if err != nil {
		t.Fatalf("NewRedisLeaseStore() error = %v", err)
	}
	return store, server, client
}

func TestRedisLeaseStoreMaintainsOpaqueIndexesAndTTLs(t *testing.T) {
	store, server, _ := newTestRedisLeaseStore(t)
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	request := ReserveRequest{
		PlaybackAccountKey:   strings.Repeat("a", 64),
		UserID:               "user-1",
		SessionFingerprint:   strings.Repeat("b", 64),
		MaxConcurrentStreams: 2,
	}
	result, err := store.Reserve(context.Background(), request, now)
	if err != nil || !result.Created || result.Account.ReservedStreams != 1 || result.User.OccupiedStreams != 1 {
		t.Fatalf("Reserve() = %+v, %v", result, err)
	}

	wantScore := float64(now.Add(ReservationTTL).UnixMilli())
	for _, key := range []string{accountLeasesKey(request.PlaybackAccountKey), userLeasesKey(request.UserID)} {
		score, err := server.ZScore(key, request.SessionFingerprint)
		if err != nil || score != wantScore {
			t.Fatalf("ZScore(%s) = %f, %v", key, score, err)
		}
		if ttl := server.TTL(key); ttl != LeaseIndexTTL {
			t.Fatalf("TTL(%s) = %v", key, ttl)
		}
	}
	reverseKey := sessionKey(request.SessionFingerprint)
	if ttl := server.TTL(reverseKey); ttl != ReservationTTL {
		t.Fatalf("session TTL = %v", ttl)
	}
	value, err := server.Get(reverseKey)
	if err != nil || strings.Contains(value, "provider") || !strings.Contains(value, request.PlaybackAccountKey) {
		t.Fatalf("session value = %q, %v", value, err)
	}
}

func TestRedisLeaseStoreHandlesScriptFlushAndStateTransitions(t *testing.T) {
	store, server, client := newTestRedisLeaseStore(t)
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	request := ReserveRequest{
		PlaybackAccountKey:   strings.Repeat("c", 64),
		UserID:               "user-2",
		SessionFingerprint:   strings.Repeat("d", 64),
		MaxConcurrentStreams: 1,
	}
	if _, err := store.Reserve(context.Background(), request, now); err != nil {
		t.Fatalf("Reserve() error = %v", err)
	}
	if err := client.ScriptFlush(context.Background()).Err(); err != nil {
		t.Fatalf("ScriptFlush() error = %v", err)
	}

	active, err := store.Advance(context.Background(), request.SessionFingerprint, LeaseStateActive, now.Add(time.Second))
	if err != nil || !active.Found || active.PreviousState != LeaseStateReservation || active.Account.ActiveStreams != 1 {
		t.Fatalf("Advance(active) = %+v, %v", active, err)
	}
	if ttl := server.TTL(sessionKey(request.SessionFingerprint)); ttl != ActiveTTL {
		t.Fatalf("active session TTL = %v", ttl)
	}
	paused, err := store.Advance(context.Background(), request.SessionFingerprint, LeaseStatePaused, now.Add(2*time.Second))
	if err != nil || paused.State != LeaseStatePaused || paused.User.ActiveStreams != 1 {
		t.Fatalf("Advance(paused) = %+v, %v", paused, err)
	}
	if ttl := server.TTL(sessionKey(request.SessionFingerprint)); ttl != PausedTTL {
		t.Fatalf("paused session TTL = %v", ttl)
	}
	stopped, err := store.Stop(context.Background(), request.SessionFingerprint, now.Add(3*time.Second))
	if err != nil || !stopped.Found || stopped.Account.OccupiedStreams != 0 || stopped.User.ActiveStreams != 0 {
		t.Fatalf("Stop() = %+v, %v", stopped, err)
	}
	if server.Exists(sessionKey(request.SessionFingerprint)) {
		t.Fatal("stopped reverse session still exists")
	}
}

func TestRedisLeaseStoreAdmissionAndScoreExpiryAreAtomic(t *testing.T) {
	store, _, _ := newTestRedisLeaseStore(t)
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	accountKey := strings.Repeat("e", 64)

	var admitted atomic.Int32
	var wait sync.WaitGroup
	for index := 0; index < 8; index++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			_, err := store.Reserve(context.Background(), ReserveRequest{
				PlaybackAccountKey: accountKey, UserID: "user-3",
				SessionFingerprint:   strings.Repeat(string(rune('1'+index)), 64),
				MaxConcurrentStreams: 2,
			}, now)
			if err == nil {
				admitted.Add(1)
				return
			}
			if !errors.Is(err, ErrAccountConcurrencyExceeded) {
				t.Errorf("Reserve() error = %v", err)
			}
		}(index)
	}
	wait.Wait()
	if admitted.Load() != 2 {
		t.Fatalf("admitted = %d, want 2", admitted.Load())
	}

	usage, err := store.AccountUsage(context.Background(), accountKey, now.Add(ReservationTTL+time.Millisecond))
	if err != nil || usage != (LeaseUsage{}) {
		t.Fatalf("expired AccountUsage() = %+v, %v", usage, err)
	}
}

func TestRedisLeaseStoreLimitResultIncludesAtomicUsage(t *testing.T) {
	store, _, _ := newTestRedisLeaseStore(t)
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	request := ReserveRequest{
		PlaybackAccountKey:   strings.Repeat("a", 64),
		UserID:               "user-limit",
		SessionFingerprint:   strings.Repeat("b", 64),
		MaxConcurrentStreams: 1,
	}
	if _, err := store.Reserve(context.Background(), request, now); err != nil {
		t.Fatalf("Reserve(first) error = %v", err)
	}

	request.SessionFingerprint = strings.Repeat("c", 64)
	result, err := store.Reserve(context.Background(), request, now)
	if !errors.Is(err, ErrAccountConcurrencyExceeded) {
		t.Fatalf("Reserve(limit) error = %v", err)
	}
	if result.Account != (LeaseUsage{ReservedStreams: 1, OccupiedStreams: 1}) ||
		result.User != (LeaseUsage{ReservedStreams: 1, OccupiedStreams: 1}) {
		t.Fatalf("Reserve(limit) result = %+v", result)
	}
}

func TestRedisLeaseStoreMissingAndCanceledOperations(t *testing.T) {
	store, _, _ := newTestRedisLeaseStore(t)
	now := time.Now().UTC()
	usage, err := store.UserUsage(context.Background(), "user-4", now)
	if err != nil || usage != (LeaseUsage{}) {
		t.Fatalf("missing UserUsage() = %+v, %v", usage, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.AccountUsage(ctx, strings.Repeat("a", 64), now); !errors.Is(err, context.Canceled) {
		t.Fatalf("AccountUsage(canceled) error = %v", err)
	}
}

func TestRedisLeaseStoreFallsBackDuringDisconnectAndRestartsFromCurrentData(t *testing.T) {
	store, server, _ := newTestRedisLeaseStore(t)
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	accountKey := strings.Repeat("f", 64)
	request := ReserveRequest{
		PlaybackAccountKey: accountKey, UserID: "user-reconnect",
		SessionFingerprint: strings.Repeat("1", 64), MaxConcurrentStreams: 1,
	}
	if _, err := store.Reserve(context.Background(), request, now); err != nil {
		t.Fatalf("Reserve() error = %v", err)
	}

	server.Close()
	if _, err := store.AccountUsage(context.Background(), accountKey, now); !errors.Is(err, ErrRedisUnavailable) {
		t.Fatalf("AccountUsage(disconnected) error = %v", err)
	}
	if err := server.Restart(); err != nil {
		t.Fatalf("Restart() error = %v", err)
	}
	server.FlushAll()
	usage, err := store.AccountUsage(context.Background(), accountKey, now)
	if err != nil || usage != (LeaseUsage{}) {
		t.Fatalf("AccountUsage(after data loss) = %+v, %v", usage, err)
	}
}

func TestRedisLeaseStoreReclaimsSameDeviceReservationAndPausedOnly(t *testing.T) {
	store, server, _ := newTestRedisLeaseStore(t)
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	accountKey := strings.Repeat("a", 64)
	deviceA := strings.Repeat("1", 64)
	deviceB := strings.Repeat("2", 64)
	sess1 := strings.Repeat("b", 64)
	sess2 := strings.Repeat("c", 64)
	sess3 := strings.Repeat("d", 64)
	sess4 := strings.Repeat("e", 64)

	// 1. 未 Confirm 的在途 reservation 不会被并发新会话误杀；Confirm 后才可被同设备新 PlaySessionId 原子顶替。
	if _, err := store.Reserve(context.Background(), ReserveRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess1,
		DeviceFingerprint: deviceA, MaxConcurrentStreams: 1,
	}, now); err != nil {
		t.Fatalf("Reserve(sess1) error = %v", err)
	}
	if _, err := store.Reserve(context.Background(), ReserveRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess2,
		DeviceFingerprint: deviceA, MaxConcurrentStreams: 1,
	}, now.Add(time.Second)); !errors.Is(err, ErrAccountConcurrencyExceeded) {
		t.Fatalf("Reserve(sess2 while sess1 unconfirmed) error = %v, want ErrAccountConcurrencyExceeded", err)
	}
	if _, err := store.Confirm(context.Background(), ConfirmRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess1,
		DeviceFingerprint: deviceA, RenewReservation: true,
	}, now.Add(time.Second)); err != nil {
		t.Fatalf("Confirm(sess1) error = %v", err)
	}
	if ttl := server.TTL(deviceKey(deviceA)); ttl != LeaseIndexTTL {
		t.Fatalf("device pointer TTL = %v, want %v", ttl, LeaseIndexTTL)
	}
	res2, err := store.Reserve(context.Background(), ReserveRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess2,
		DeviceFingerprint: deviceA, MaxConcurrentStreams: 1,
	}, now.Add(2*time.Second))
	if err != nil || !res2.Created || res2.Account.OccupiedStreams != 1 || res2.Account.ReservedStreams != 1 {
		t.Fatalf("Reserve(sess2 replace reservation) = %+v, %v", res2, err)
	}
	if server.Exists(sessionKey(sess1)) {
		t.Fatal("reclaimed sess1 key still exists")
	}

	// 2. 同设备已 Confirm 的 paused 态被新 PlaySessionId 原子顶替，旧 Stop 不误删新会话。
	if _, err := store.Confirm(context.Background(), ConfirmRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess2,
		DeviceFingerprint: deviceA, RenewReservation: true,
	}, now.Add(2*time.Second)); err != nil {
		t.Fatalf("Confirm(sess2) error = %v", err)
	}
	if _, err := store.Advance(context.Background(), sess2, LeaseStatePaused, now.Add(3*time.Second)); err != nil {
		t.Fatalf("Advance(sess2 paused) error = %v", err)
	}
	res3, err := store.Reserve(context.Background(), ReserveRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess3,
		DeviceFingerprint: deviceA, MaxConcurrentStreams: 1,
	}, now.Add(4*time.Second))
	if err != nil || !res3.Created || res3.Account.OccupiedStreams != 1 || res3.Account.ActiveStreams != 0 || res3.Account.ReservedStreams != 1 {
		t.Fatalf("Reserve(sess3 replace paused) = %+v, %v", res3, err)
	}
	if server.Exists(sessionKey(sess2)) {
		t.Fatal("reclaimed paused sess2 key still exists")
	}
	if _, err := store.Confirm(context.Background(), ConfirmRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess3,
		DeviceFingerprint: deviceA, RenewReservation: true,
	}, now.Add(4*time.Second)); err != nil {
		t.Fatalf("Confirm(sess3) error = %v", err)
	}
	if stopped, err := store.Stop(context.Background(), sess2, now.Add(4*time.Second)); err != nil || stopped.Found {
		t.Fatalf("late Stop(sess2) should be no-op, got %+v, %v", stopped, err)
	}
	if !server.Exists(sessionKey(sess3)) {
		t.Fatal("sess3 must survive late Stop(sess2)")
	}

	// 3. 不同设备不能顶替。
	if _, err := store.Reserve(context.Background(), ReserveRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess4,
		DeviceFingerprint: deviceB, MaxConcurrentStreams: 1,
	}, now.Add(5*time.Second)); !errors.Is(err, ErrAccountConcurrencyExceeded) {
		t.Fatalf("Reserve(other device) error = %v, want ErrAccountConcurrencyExceeded", err)
	}

	// 4. 同设备 active 态不能被顶替。
	if _, err := store.Advance(context.Background(), sess3, LeaseStateActive, now.Add(6*time.Second)); err != nil {
		t.Fatalf("Advance(sess3 active) error = %v", err)
	}
	if _, err := store.Reserve(context.Background(), ReserveRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess4,
		DeviceFingerprint: deviceA, MaxConcurrentStreams: 1,
	}, now.Add(7*time.Second)); !errors.Is(err, ErrAccountConcurrencyExceeded) {
		t.Fatalf("Reserve(replace active) error = %v, want ErrAccountConcurrencyExceeded", err)
	}
	if s, found, err := store.Session(context.Background(), sess3, now.Add(7*time.Second)); err != nil || !found || s.State != LeaseStateActive {
		t.Fatalf("active sess3 must stay intact, got %+v found=%t err=%v", s, found, err)
	}
}

func TestSeatMemberLeaseLimits(t *testing.T) {
	redisStore, _, _ := newTestRedisLeaseStore(t)
	for name, store := range map[string]LeaseStore{"memory": NewMemoryLeaseStore(), "redis": redisStore} {
		t.Run(name, func(t *testing.T) {
			ctx, now := context.Background(), time.Now()
			req := ReserveRequest{PlaybackAccountKey: strings.Repeat("a", 64), UserID: "passenger", MaxConcurrentStreams: 3, UserStreamLimit: 1}
			var group sync.WaitGroup
			var count atomic.Int32
			for _, ch := range "bcdef" {
				group.Add(1)
				go func() {
					defer group.Done()
					r := req
					r.SessionFingerprint = strings.Repeat(string(ch), 64)
					res, err := store.Reserve(ctx, r, now)
					if err == nil && res.Created {
						count.Add(1)
						return
					}
					if !errors.Is(err, ErrUserConcurrencyExceeded) || res.User.OccupiedStreams != 1 || res.Account.OccupiedStreams != 1 {
						t.Errorf("duplicate member: %+v, %v", res, err)
					}
				}()
			}
			group.Wait()
			if count.Load() != 1 {
				t.Fatalf("member reserved %d times", count.Load())
			}
			req.SessionFingerprint = strings.Repeat("1", 64)
			req.PlaybackAccountKey = strings.Repeat("0", 64)
			if res, err := store.Reserve(ctx, req, now); !errors.Is(err, ErrUserConcurrencyExceeded) || res.Account.OccupiedStreams != 0 {
				t.Fatalf("switched account lost old occupancy: %+v %v", res, err)
			}
			req.PlaybackAccountKey = strings.Repeat("a", 64)
			req.UserID = "host"
			req.UserStreamLimit = 2
			for _, ch := range "12" {
				req.SessionFingerprint = strings.Repeat(string(ch), 64)
				if res, err := store.Reserve(ctx, req, now); err != nil || !res.Created {
					t.Fatalf("owner: %+v %v", res, err)
				}
			}
			req.UserStreamLimit = 1
			if res, err := store.Reserve(ctx, req, now); err != nil || res.Created {
				t.Fatalf("existing session: %+v %v", res, err)
			}
			if _, err := store.Stop(ctx, strings.Repeat("1", 64), now); err != nil {
				t.Fatal(err)
			}
			req.SessionFingerprint = strings.Repeat("3", 64)
			if _, err := store.Reserve(ctx, req, now); !errors.Is(err, ErrUserConcurrencyExceeded) {
				t.Fatalf("vacant seat stolen by owner: %v", err)
			}
			req.UserID = "other"
			if res, err := store.Reserve(ctx, req, now); err != nil || !res.Created {
				t.Fatalf("other passenger: %+v %v", res, err)
			}
		})
	}
}
