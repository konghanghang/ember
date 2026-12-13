package p115alert

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

type fakeDeps struct {
	sent      []notifier.P115AccountAlertNotification
	telegram  map[string]int64
	lookupErr error
	claimed   map[string]bool
	claimErr  error
	claimKeys []string
	claimTTL  time.Duration
}

func newTestDispatcher(deps *fakeDeps) *Dispatcher {
	location, _ := time.LoadLocation("Asia/Shanghai")
	return &Dispatcher{
		send: func(_ context.Context, n notifier.P115AccountAlertNotification) { deps.sent = append(deps.sent, n) },
		ownerTelegramID: func(_ context.Context, userID string) (int64, bool, error) {
			if deps.lookupErr != nil {
				return 0, false, deps.lookupErr
			}
			id, ok := deps.telegram[userID]
			return id, ok, nil
		},
		claim: func(_ context.Context, key string, ttl time.Duration) (bool, error) {
			deps.claimKeys = append(deps.claimKeys, key)
			deps.claimTTL = ttl
			if deps.claimErr != nil {
				return false, deps.claimErr
			}
			if deps.claimed[key] {
				return false, nil
			}
			deps.claimed[key] = true
			return true, nil
		},
		location: func() *time.Location { return location },
	}
}

func event(status models.P115AccountStatus, owner, reason string) p115account.AccountAlertEvent {
	return p115account.AccountAlertEvent{
		AccountID: "acc-1", Alias: "播放账号A", Role: models.P115AccountRolePlayback, OwnerUserID: owner,
		Status: status, ReasonCode: reason, OccurredAt: time.Date(2026, 12, 9, 5, 30, 0, 0, time.UTC),
	}
}

func TestDispatchExpiredSystemAccountGoesToAdmin(t *testing.T) {
	deps := &fakeDeps{claimed: map[string]bool{}}
	newTestDispatcher(deps).dispatch(context.Background(), event(models.P115AccountStatusExpired, "", "credential_rejected"))

	want := notifier.P115AccountAlertNotification{
		Event: "expired", Recipient: "admin", AccountAlias: "播放账号A", AccountKind: "system",
		AccountRole: "playback", ReasonCode: "credential_rejected", OccurredAt: "2026-12-09 13:30:00",
	}
	if len(deps.sent) != 1 || deps.sent[0] != want {
		t.Fatalf("sent = %+v, want %+v", deps.sent, want)
	}
}

func TestDispatchExpiredPersonalAccountGoesToOwner(t *testing.T) {
	deps := &fakeDeps{claimed: map[string]bool{}, telegram: map[string]int64{"user-9": 424242}}
	newTestDispatcher(deps).dispatch(context.Background(), event(models.P115AccountStatusExpired, "user-9", "credential_rejected"))

	if len(deps.sent) != 1 || deps.sent[0].Recipient != "owner" || deps.sent[0].OwnerTelegramID != 424242 || deps.sent[0].AccountKind != "personal" {
		t.Fatalf("sent = %+v", deps.sent)
	}
}

func TestDispatchExpiredPersonalAccountWithoutTelegramIsSkipped(t *testing.T) {
	for _, deps := range []*fakeDeps{
		{claimed: map[string]bool{}, telegram: map[string]int64{}},
		{claimed: map[string]bool{}, lookupErr: errors.New("db down")},
	} {
		newTestDispatcher(deps).dispatch(context.Background(), event(models.P115AccountStatusExpired, "user-9", "credential_rejected"))
		if len(deps.sent) != 0 {
			t.Fatalf("must not send without owner telegram: %+v", deps.sent)
		}
	}
}

func TestDispatchErrorAlwaysGoesToAdmin(t *testing.T) {
	deps := &fakeDeps{claimed: map[string]bool{}, telegram: map[string]int64{"user-9": 424242}}
	newTestDispatcher(deps).dispatch(context.Background(), event(models.P115AccountStatusError, "user-9", "provider_protocol_error"))

	if len(deps.sent) != 1 || deps.sent[0].Recipient != "admin" || deps.sent[0].OwnerTelegramID != 0 || deps.sent[0].AccountKind != "personal" {
		t.Fatalf("sent = %+v", deps.sent)
	}
	if len(deps.claimKeys) != 0 {
		t.Fatalf("error alert must not use cooldown dedupe")
	}
}

func TestDispatchCoolingDownDedupesPerAccountAndReasonFor24h(t *testing.T) {
	deps := &fakeDeps{claimed: map[string]bool{}}
	d := newTestDispatcher(deps)
	d.dispatch(context.Background(), event(models.P115AccountStatusCoolingDown, "", "provider_rate_limited"))
	d.dispatch(context.Background(), event(models.P115AccountStatusCoolingDown, "", "provider_rate_limited"))
	d.dispatch(context.Background(), event(models.P115AccountStatusCoolingDown, "", "provider_unavailable"))

	if len(deps.sent) != 2 || deps.sent[0].ReasonCode != "provider_rate_limited" || deps.sent[1].ReasonCode != "provider_unavailable" {
		t.Fatalf("sent = %+v", deps.sent)
	}
	if deps.sent[0].Recipient != "admin" || deps.claimTTL != 24*time.Hour {
		t.Fatalf("recipient=%s ttl=%s", deps.sent[0].Recipient, deps.claimTTL)
	}
	if deps.claimKeys[0] != "ember:p115_account_alert:v1:acc-1:provider_rate_limited" {
		t.Fatalf("unexpected key %q", deps.claimKeys[0])
	}
}

func TestDispatchCoolingDownSkipsWhenRedisUnavailable(t *testing.T) {
	deps := &fakeDeps{claimed: map[string]bool{}, claimErr: errors.New("redis down")}
	newTestDispatcher(deps).dispatch(context.Background(), event(models.P115AccountStatusCoolingDown, "", "provider_rate_limited"))
	if len(deps.sent) != 0 {
		t.Fatalf("must skip when dedupe unavailable: %+v", deps.sent)
	}
}

func TestDispatchIgnoresNonAlertingStatus(t *testing.T) {
	deps := &fakeDeps{claimed: map[string]bool{}}
	newTestDispatcher(deps).dispatch(context.Background(), event(models.P115AccountStatusActive, "", ""))
	if len(deps.sent) != 0 {
		t.Fatalf("active must not alert: %+v", deps.sent)
	}
}

func TestAccountStatusChangedReturnsImmediately(t *testing.T) {
	block := make(chan struct{})
	done := make(chan struct{})
	d := &Dispatcher{
		send: func(ctx context.Context, _ notifier.P115AccountAlertNotification) {
			<-block
			if logging.TraceID(ctx) != "alert-test" || ctx.Err() != nil {
				t.Errorf("async traceId=%q err=%v", logging.TraceID(ctx), ctx.Err())
			}
			close(done)
		},
		ownerTelegramID: func(context.Context, string) (int64, bool, error) { return 0, false, nil },
		claim:           func(context.Context, string, time.Duration) (bool, error) { return true, nil },
		location:        func() *time.Location { return time.UTC },
	}
	returned := make(chan struct{})
	ctx, cancel := context.WithCancel(logging.WithTraceID(context.Background(), "alert-test"))
	defer cancel()
	go func() {
		d.AccountStatusChanged(ctx, event(models.P115AccountStatusError, "", "provider_protocol_error"))
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("AccountStatusChanged blocked on send")
	}
	cancel()
	close(block)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("async send never ran")
	}
}
