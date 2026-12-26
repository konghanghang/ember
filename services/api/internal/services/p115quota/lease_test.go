package p115quota

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemoryLeaseStoreReservationIsAtomicAndIdempotent(t *testing.T) {
	store := NewMemoryLeaseStore()
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)

	var admitted atomic.Int32
	admittedFingerprints := make(chan string, 12)
	var wait sync.WaitGroup
	for index := 0; index < 12; index++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			fingerprint := fmt.Sprintf("%064x", index+1)
			_, err := store.Reserve(context.Background(), ReserveRequest{
				PlaybackAccountKey:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				UserID:               "user-1",
				SessionFingerprint:   fingerprint,
				MaxConcurrentStreams: 2,
			}, now)
			if err == nil {
				admitted.Add(1)
				admittedFingerprints <- fingerprint
				return
			}
			if !errors.Is(err, ErrAccountConcurrencyExceeded) {
				t.Errorf("Reserve() error = %v", err)
			}
		}(index)
	}
	wait.Wait()
	close(admittedFingerprints)

	if admitted.Load() != 2 {
		t.Fatalf("admitted = %d, want 2", admitted.Load())
	}
	usage, err := store.AccountUsage(context.Background(), "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", now)
	if err != nil {
		t.Fatalf("AccountUsage() error = %v", err)
	}
	if usage.ReservedStreams != 2 || usage.ActiveStreams != 0 || usage.OccupiedStreams != 2 {
		t.Fatalf("usage = %+v", usage)
	}

	admittedFingerprint := <-admittedFingerprints
	duplicate, err := store.Reserve(context.Background(), ReserveRequest{
		PlaybackAccountKey:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		UserID:               "user-1",
		SessionFingerprint:   admittedFingerprint,
		MaxConcurrentStreams: 2,
	}, now.Add(time.Second))
	if err != nil || duplicate.Created || duplicate.State != LeaseStateReservation || duplicate.Account.OccupiedStreams != 2 {
		t.Fatalf("duplicate reservation = %+v, %v", duplicate, err)
	}
}

func TestMemoryLeaseStoreLimitResultIncludesAtomicUsage(t *testing.T) {
	store := NewMemoryLeaseStore()
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	accountKey := "abababababababababababababababababababababababababababababababab"
	first := ReserveRequest{
		PlaybackAccountKey:   accountKey,
		UserID:               "user-limit",
		SessionFingerprint:   "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd",
		MaxConcurrentStreams: 1,
	}
	if _, err := store.Reserve(context.Background(), first, now); err != nil {
		t.Fatalf("Reserve(first) error = %v", err)
	}

	second := first
	second.SessionFingerprint = "efefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefef"
	result, err := store.Reserve(context.Background(), second, now)
	if !errors.Is(err, ErrAccountConcurrencyExceeded) {
		t.Fatalf("Reserve(limit) error = %v", err)
	}
	if result.Account != (LeaseUsage{ReservedStreams: 1, OccupiedStreams: 1}) ||
		result.User != (LeaseUsage{ReservedStreams: 1, OccupiedStreams: 1}) {
		t.Fatalf("Reserve(limit) result = %+v", result)
	}
}

func TestMemoryLeaseStoreExpiredReservationCannotConfirmAfterCapacityIsReused(t *testing.T) {
	store := NewMemoryLeaseStore()
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	accountKey := "1212121212121212121212121212121212121212121212121212121212121212"
	first := ReserveRequest{
		PlaybackAccountKey:   accountKey,
		UserID:               "user-a",
		SessionFingerprint:   "3434343434343434343434343434343434343434343434343434343434343434",
		MaxConcurrentStreams: 1,
	}
	if _, err := store.Reserve(context.Background(), first, now); err != nil {
		t.Fatalf("Reserve(first) error = %v", err)
	}

	afterExpiry := now.Add(ReservationTTL + time.Second)
	second := first
	second.UserID = "user-b"
	second.SessionFingerprint = "5656565656565656565656565656565656565656565656565656565656565656"
	if _, err := store.Reserve(context.Background(), second, afterExpiry); err != nil {
		t.Fatalf("Reserve(second) error = %v", err)
	}

	confirmation, err := store.Confirm(context.Background(), ConfirmRequest{
		PlaybackAccountKey: first.PlaybackAccountKey,
		UserID:             first.UserID,
		SessionFingerprint: first.SessionFingerprint,
		RenewReservation:   true,
	}, afterExpiry)
	if err != nil || confirmation.Found {
		t.Fatalf("expired first Confirm() = %+v, %v", confirmation, err)
	}
	usage, err := store.AccountUsage(context.Background(), accountKey, afterExpiry)
	if err != nil || usage.OccupiedStreams != 1 || usage.ReservedStreams != 1 {
		t.Fatalf("AccountUsage() = %+v, %v", usage, err)
	}
}

func TestMemoryLeaseStorePromotesPausesStopsAndExpiresSessions(t *testing.T) {
	store := NewMemoryLeaseStore()
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	request := ReserveRequest{
		PlaybackAccountKey:   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		UserID:               "user-2",
		SessionFingerprint:   "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		MaxConcurrentStreams: 1,
	}
	if _, err := store.Reserve(context.Background(), request, now); err != nil {
		t.Fatalf("Reserve() error = %v", err)
	}

	active, err := store.Advance(context.Background(), request.SessionFingerprint, LeaseStateActive, now.Add(time.Second))
	if err != nil || !active.Found || active.PreviousState != LeaseStateReservation || active.State != LeaseStateActive {
		t.Fatalf("active advance = %+v, %v", active, err)
	}
	if active.Account.ReservedStreams != 0 || active.Account.ActiveStreams != 1 || active.Account.OccupiedStreams != 1 {
		t.Fatalf("active usage = %+v", active.Account)
	}

	pausedAt := now.Add(2 * time.Second)
	paused, err := store.Advance(context.Background(), request.SessionFingerprint, LeaseStatePaused, pausedAt)
	if err != nil || paused.State != LeaseStatePaused || paused.Account.ActiveStreams != 1 {
		t.Fatalf("paused advance = %+v, %v", paused, err)
	}
	if session, found, err := store.Session(context.Background(), request.SessionFingerprint, pausedAt.Add(PausedTTL-time.Second)); err != nil || !found || session.State != LeaseStatePaused {
		t.Fatalf("paused session = %+v found=%t err=%v", session, found, err)
	}
	if _, found, err := store.Session(context.Background(), request.SessionFingerprint, pausedAt.Add(PausedTTL+time.Millisecond)); err != nil || found {
		t.Fatalf("expired session found=%t err=%v", found, err)
	}

	if _, err := store.Reserve(context.Background(), request, pausedAt.Add(PausedTTL+time.Second)); err != nil {
		t.Fatalf("Reserve(after expiry) error = %v", err)
	}
	stopped, err := store.Stop(context.Background(), request.SessionFingerprint, pausedAt.Add(PausedTTL+2*time.Second))
	if err != nil || !stopped.Found || stopped.Account.OccupiedStreams != 0 || stopped.User.OccupiedStreams != 0 {
		t.Fatalf("Stop() = %+v, %v", stopped, err)
	}
}

func TestMemoryLeaseStoreReleaseReservationDoesNotDeleteActiveSession(t *testing.T) {
	store := NewMemoryLeaseStore()
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	request := ReserveRequest{
		PlaybackAccountKey:   "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		UserID:               "user-3",
		SessionFingerprint:   "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
		MaxConcurrentStreams: 1,
	}
	if _, err := store.Reserve(context.Background(), request, now); err != nil {
		t.Fatalf("Reserve() error = %v", err)
	}
	if _, err := store.Advance(context.Background(), request.SessionFingerprint, LeaseStateActive, now.Add(time.Second)); err != nil {
		t.Fatalf("Advance() error = %v", err)
	}
	released, err := store.ReleaseReservation(context.Background(), request.SessionFingerprint, now.Add(2*time.Second))
	if err != nil || released {
		t.Fatalf("ReleaseReservation(active) = %t, %v", released, err)
	}
	usage, err := store.UserUsage(context.Background(), request.UserID, now.Add(2*time.Second))
	if err != nil || usage.ActiveStreams != 1 || usage.OccupiedStreams != 1 {
		t.Fatalf("UserUsage() = %+v, %v", usage, err)
	}
}

func TestMemoryLeaseStoreRejectsInvalidAndCanceledRequests(t *testing.T) {
	store := NewMemoryLeaseStore()
	now := time.Now().UTC()
	if _, err := store.Reserve(context.Background(), ReserveRequest{}, now); !errors.Is(err, ErrLeaseIdentityInvalid) {
		t.Fatalf("Reserve(invalid) error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.AccountUsage(ctx, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", now); !errors.Is(err, context.Canceled) {
		t.Fatalf("AccountUsage(canceled) error = %v", err)
	}
}

func TestMemoryLeaseStoreReclaimsSameDeviceReservationAndPausedOnly(t *testing.T) {
	store := NewMemoryLeaseStore()
	now := time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC)
	accountKey := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	deviceA := "1111111111111111111111111111111111111111111111111111111111111111"
	deviceB := "2222222222222222222222222222222222222222222222222222222222222222"
	sess1 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	sess2 := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	sess3 := "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	sess4 := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"

	// 1. 未 Confirm 的在途 reservation 不会被并发新会话误杀；Confirm 后才可被同设备新 PlaySessionId 顶替。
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
	res2, err := store.Reserve(context.Background(), ReserveRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess2,
		DeviceFingerprint: deviceA, MaxConcurrentStreams: 1,
	}, now.Add(2*time.Second))
	if err != nil || !res2.Created || res2.Account.OccupiedStreams != 1 || res2.Account.ReservedStreams != 1 {
		t.Fatalf("Reserve(sess2 replace reservation) = %+v, %v", res2, err)
	}
	if _, found, err := store.Session(context.Background(), sess1, now.Add(2*time.Second)); err != nil || found {
		t.Fatalf("reclaimed sess1 should be removed, found=%t err=%v", found, err)
	}

	// 2. 同设备已 Confirm 的 paused 态被新 PlaySessionId 顶替，且旧会话晚到的 Stop 不误删新会话。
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
	if _, err := store.Confirm(context.Background(), ConfirmRequest{
		PlaybackAccountKey: accountKey, UserID: "user-1", SessionFingerprint: sess3,
		DeviceFingerprint: deviceA, RenewReservation: true,
	}, now.Add(4*time.Second)); err != nil {
		t.Fatalf("Confirm(sess3) error = %v", err)
	}
	if stopped, err := store.Stop(context.Background(), sess2, now.Add(4*time.Second)); err != nil || stopped.Found {
		t.Fatalf("late Stop(sess2) should be no-op, got %+v, %v", stopped, err)
	}
	if _, found, err := store.Session(context.Background(), sess3, now.Add(4*time.Second)); err != nil || !found {
		t.Fatalf("sess3 should survive late Stop(sess2), found=%t err=%v", found, err)
	}

	// 3. 不同设备不能顶替 reservation/paused。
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
