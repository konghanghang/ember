package telegram

import (
	"context"
	"errors"
	"testing"
	"time"

	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/models"
)

type stubReminderConfig struct {
	expiryEnabled    bool
	expiryDays       []int
	retentionEnabled bool
	retentionLead    int
}

func (s stubReminderConfig) IsTelegramExpiryReminderEnabled() bool    { return s.expiryEnabled }
func (s stubReminderConfig) GetTelegramExpiryReminderDays() []int     { return s.expiryDays }
func (s stubReminderConfig) IsTelegramRetentionReminderEnabled() bool { return s.retentionEnabled }
func (s stubReminderConfig) GetTelegramRetentionReminderLeadDays() int {
	if s.retentionLead <= 0 {
		return 3
	}
	return s.retentionLead
}

type stubReminderNotifier struct {
	expiryCalls    []notifierint.ExpiryReminderNotification
	retentionCalls []notifierint.RetentionReminderNotification
	expiryFn       func(notifierint.ExpiryReminderNotification) (*notifierint.ReminderDeliveryResult, error)
	retentionFn    func(notifierint.RetentionReminderNotification) (*notifierint.ReminderDeliveryResult, error)
}

func (s *stubReminderNotifier) NotifyExpiryReminder(_ context.Context, data notifierint.ExpiryReminderNotification) (*notifierint.ReminderDeliveryResult, error) {
	s.expiryCalls = append(s.expiryCalls, data)
	if s.expiryFn != nil {
		return s.expiryFn(data)
	}
	return &notifierint.ReminderDeliveryResult{OK: true, Sent: true}, nil
}

func (s *stubReminderNotifier) NotifyRetentionReminder(_ context.Context, data notifierint.RetentionReminderNotification) (*notifierint.ReminderDeliveryResult, error) {
	s.retentionCalls = append(s.retentionCalls, data)
	if s.retentionFn != nil {
		return s.retentionFn(data)
	}
	return &notifierint.ReminderDeliveryResult{OK: true, Sent: true}, nil
}

func TestProactiveReminderWorkerExpiryFlowIdempotencyRenewalAndErrors(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-12-02 10:00 +08:00
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, loc)
	// 2026-12-05 01:00 +08:00 (UTC is 2026-12-04 17:00 — tests CRON_TIMEZONE calendar day boundary!)
	expiresIn3Days := time.Date(2026, 12, 5, 1, 0, 0, 0, loc)
	expiresIn5Days := time.Date(2026, 12, 7, 10, 0, 0, 0, loc)

	seenLogs := map[string]*models.TelegramReminderLog{}
	notifierStub := &stubReminderNotifier{
		expiryFn: func(n notifierint.ExpiryReminderNotification) (*notifierint.ReminderDeliveryResult, error) {
			if n.TelegramID == 2002 {
				return &notifierint.ReminderDeliveryResult{OK: false, Sent: false, ErrorCode: "telegram_forbidden"}, nil
			}
			return &notifierint.ReminderDeliveryResult{OK: true, Sent: true}, nil
		},
	}

	candidates := []ExpiryReminderCandidate{
		{UserID: "u_perm", Username: "perm", TelegramID: 1000, PlanGroupKey: "vip", PlanGroupName: "VIP", ValidityType: "permanent", ExpiresAt: expiresIn3Days},
		{UserID: "u_ok", Username: "alice", TelegramID: 1001, PlanGroupKey: "vip", PlanGroupName: "VIP 会员", ValidityType: "limited", ExpiresAt: expiresIn3Days},
		{UserID: "u_blocked", Username: "bob", TelegramID: 2002, PlanGroupKey: "vip", PlanGroupName: "VIP 会员", ValidityType: "limited", ExpiresAt: expiresIn3Days},
		{UserID: "u_far", Username: "charlie", TelegramID: 3003, PlanGroupKey: "vip", PlanGroupName: "VIP 会员", ValidityType: "limited", ExpiresAt: expiresIn5Days},
	}

	worker := &ProactiveReminderWorker{
		Config:       stubReminderConfig{expiryEnabled: true, expiryDays: []int{3, 1}},
		Notifier:     notifierStub,
		Location:     loc,
		TimezoneName: "Asia/Shanghai",
		LoadExpiryCandidatesFn: func(ctx context.Context, _ time.Time) ([]ExpiryReminderCandidate, error) {
			return candidates, nil
		},
		HasReminderLogFn: func(ctx context.Context, reminderType, dedupeKey string) (bool, error) {
			entry, ok := seenLogs[reminderType+"::"+dedupeKey]
			return ok && entry.Status == models.ReminderStatusSent, nil
		},
		SaveReminderLogFn: func(ctx context.Context, entry *models.TelegramReminderLog) error {
			seenLogs[entry.ReminderType+"::"+entry.DedupeKey] = entry
			return nil
		},
	}

	summary, err := worker.Run(context.Background(), now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary.ExpirySent != 1 || summary.ExpiryFailed != 1 || summary.ExpirySkipped != 2 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if len(notifierStub.expiryCalls) != 2 {
		t.Fatalf("expected 2 notify attempts (ok + blocked), got %d", len(notifierStub.expiryCalls))
	}
	if notifierStub.expiryCalls[0].RemainingDays != 3 || notifierStub.expiryCalls[0].BusinessTimezone != "Asia/Shanghai" {
		t.Fatalf("unexpected first notification: %+v", notifierStub.expiryCalls[0])
	}

	// 同一天重复执行：已发送的跳过，发送失败的重试
	summary2, err := worker.Run(context.Background(), now)
	if err != nil {
		t.Fatalf("unexpected error on rerun: %v", err)
	}
	if summary2.ExpirySent != 0 || summary2.ExpiryFailed != 1 || summary2.ExpirySkipped != 3 {
		t.Fatalf("expected sent skipped and failed retried on rerun, got %+v", summary2)
	}
	if len(notifierStub.expiryCalls) != 3 || notifierStub.expiryCalls[2].TelegramID != 2002 {
		t.Fatalf("expected only the failed reminder to be retried, got %+v", notifierStub.expiryCalls)
	}

	// 用户续费后 expiresAt 推迟到 2027-01-04，在 2027-01-01 应重新触发新周期提醒
	renewedExpiry := time.Date(2027, 1, 4, 10, 0, 0, 0, loc)
	candidates = []ExpiryReminderCandidate{
		{UserID: "u_ok", Username: "alice", TelegramID: 1001, PlanGroupKey: "vip", PlanGroupName: "VIP 会员", ValidityType: "limited", ExpiresAt: renewedExpiry},
	}
	summary3, err := worker.Run(context.Background(), time.Date(2027, 1, 1, 10, 0, 0, 0, loc))
	if err != nil {
		t.Fatalf("unexpected error on renewed cycle: %v", err)
	}
	if summary3.ExpirySent != 1 {
		t.Fatalf("expected renewed cycle to send 1 reminder, got %+v", summary3)
	}
}

func TestProactiveReminderWorkerRetentionFlowAndEmbyErrorSkip(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	// Started 2026-11-05 10:00 -> 30 days later is 2026-12-05 10:00 -> first check at 2026-12-06 02:00
	started := time.Date(2026, 11, 5, 10, 0, 0, 0, loc)
	// Current time 2026-12-03 10:00 -> 3 calendar days before 2026-12-06 -> hits leadDays=3
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, loc)

	seenLogs := map[string]*models.TelegramReminderLog{}
	notifierStub := &stubReminderNotifier{}

	candidates := []RetentionReminderCandidate{
		{UserID: "u_low", Username: "alice", EmbyID: "emby_low", TelegramID: 1001, PlanGroupKey: "free", PlanGroupName: "公益组", WatchRetentionDays: 30, WatchRetentionMinMinutes: 60, WatchRetentionStartedAt: started},
		{UserID: "u_met", Username: "bob", EmbyID: "emby_met", TelegramID: 1002, PlanGroupKey: "free", PlanGroupName: "公益组", WatchRetentionDays: 30, WatchRetentionMinMinutes: 60, WatchRetentionStartedAt: started},
		{UserID: "u_err", Username: "charlie", EmbyID: "emby_err", TelegramID: 1003, PlanGroupKey: "free", PlanGroupName: "公益组", WatchRetentionDays: 30, WatchRetentionMinMinutes: 60, WatchRetentionStartedAt: started},
	}

	worker := &ProactiveReminderWorker{
		Config:            stubReminderConfig{retentionEnabled: true, retentionLead: 3},
		Notifier:          notifierStub,
		Location:          loc,
		TimezoneName:      "Asia/Shanghai",
		RetentionSchedule: "0 2 * * *",
		WatchQuery: func(_ context.Context, embyID string, from, to time.Time, location *time.Location) (int64, error) {
			wantFrom := time.Date(2026, 11, 3, 0, 0, 0, 0, loc)
			if !from.Equal(wantFrom) || !to.Equal(now) || location != loc {
				t.Fatalf("unexpected reminder watch window: from=%s to=%s loc=%v", from, to, location)
			}
			switch embyID {
			case "emby_low":
				return 15 * 60, nil // 15 min < 60 min
			case "emby_met":
				return 90 * 60, nil // 90 min >= 60 min
			default:
				return 0, errors.New("emby timeout")
			}
		},
		LoadRetentionCandidatesFn: func(ctx context.Context) ([]RetentionReminderCandidate, error) {
			return candidates, nil
		},
		HasReminderLogFn: func(ctx context.Context, reminderType, dedupeKey string) (bool, error) {
			entry, ok := seenLogs[reminderType+"::"+dedupeKey]
			return ok && entry.Status == models.ReminderStatusSent, nil
		},
		SaveReminderLogFn: func(ctx context.Context, entry *models.TelegramReminderLog) error {
			seenLogs[entry.ReminderType+"::"+entry.DedupeKey] = entry
			return nil
		},
	}

	summary, err := worker.Run(context.Background(), now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if summary.RetentionSent != 1 || summary.RetentionSkipped != 2 || summary.RetentionFailed != 0 {
		t.Fatalf("unexpected retention summary: %+v", summary)
	}
	if len(notifierStub.retentionCalls) != 1 || notifierStub.retentionCalls[0].WatchedMinutes != 15 || notifierStub.retentionCalls[0].RequiredWatchMinutes != 60 {
		t.Fatalf("unexpected retention notification payload: %+v", notifierStub.retentionCalls)
	}
}

func TestProactiveReminderWorkerSkipsWhenDisabledOrLockContended(t *testing.T) {
	notifierStub := &stubReminderNotifier{}
	disabledWorker := &ProactiveReminderWorker{
		Config:   stubReminderConfig{expiryEnabled: false, retentionEnabled: false},
		Notifier: notifierStub,
	}
	summary, err := disabledWorker.Run(context.Background(), time.Now())
	if err != nil || summary.ExpiryScanned != 0 || summary.RetentionScanned != 0 {
		t.Fatalf("expected disabled worker to exit cleanly, summary=%+v err=%v", summary, err)
	}

	lockedWorker := &ProactiveReminderWorker{
		Config:   stubReminderConfig{expiryEnabled: true, expiryDays: []int{3}},
		Notifier: notifierStub,
		TryLockFn: func(ctx context.Context) (func(), bool, error) {
			return func() {}, false, nil
		},
	}
	summary2, err := lockedWorker.Run(context.Background(), time.Now())
	if err != nil || !summary2.SkippedByLock {
		t.Fatalf("expected SkippedByLock=true, summary=%+v err=%v", summary2, err)
	}
}
