package app

import (
	"context"
	"errors"
	"testing"
	"time"

	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/models"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
)

type reminderRetryConfig struct{}

func (reminderRetryConfig) IsTelegramExpiryReminderEnabled() bool     { return true }
func (reminderRetryConfig) GetTelegramExpiryReminderDays() []int      { return []int{3} }
func (reminderRetryConfig) IsTelegramRetentionReminderEnabled() bool  { return false }
func (reminderRetryConfig) GetTelegramRetentionReminderLeadDays() int { return 0 }

type reminderRetryNotifier struct {
	calls int
	errs  []error
}

func (n *reminderRetryNotifier) NotifyExpiryReminder(context.Context, notifierint.ExpiryReminderNotification) (*notifierint.ReminderDeliveryResult, error) {
	n.calls++
	if n.calls <= len(n.errs) && n.errs[n.calls-1] != nil {
		return nil, n.errs[n.calls-1]
	}
	return &notifierint.ReminderDeliveryResult{OK: true, Sent: true}, nil
}

func (n *reminderRetryNotifier) NotifyRetentionReminder(context.Context, notifierint.RetentionReminderNotification) (*notifierint.ReminderDeliveryResult, error) {
	return &notifierint.ReminderDeliveryResult{OK: true, Sent: true}, nil
}

// TestIntegrationReminderRetriesFailedDelivery：发送失败的预警在下一轮重发并覆盖原记录，发送成功后才去重。
func TestIntegrationReminderRetriesFailedDelivery(t *testing.T) {
	harness := newIntegrationHarness(t)
	user := harness.seedUser(t, models.User{Username: "reminder_retry", Email: "reminder-retry@example.com"})

	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 2, 19, 30, 0, 0, loc)
	botNotifier := &reminderRetryNotifier{errs: []error{errors.New("bot unavailable")}}
	worker := &telegrampkg.ProactiveReminderWorker{
		DB:           harness.database,
		Config:       reminderRetryConfig{},
		Notifier:     botNotifier,
		Location:     loc,
		TimezoneName: "Asia/Shanghai",
		LoadExpiryCandidatesFn: func(context.Context, time.Time) ([]telegrampkg.ExpiryReminderCandidate, error) {
			return []telegrampkg.ExpiryReminderCandidate{{
				UserID: user.ID, Username: user.Username, TelegramID: 1001,
				PlanGroupKey: "vip", PlanGroupName: "VIP", ValidityType: "limited",
				ExpiresAt: now.AddDate(0, 0, 3),
			}}, nil
		},
	}

	wantRuns := []struct {
		sent, failed, skipped int
		status                string
	}{
		{0, 1, 0, models.ReminderStatusFailed},
		{1, 0, 0, models.ReminderStatusSent},
		{0, 0, 1, models.ReminderStatusSent},
	}
	for i, want := range wantRuns {
		summary, err := worker.Run(context.Background(), now)
		if err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
		if summary.ExpirySent != want.sent || summary.ExpiryFailed != want.failed || summary.ExpirySkipped != want.skipped {
			t.Fatalf("run %d summary = %+v, want sent=%d failed=%d skipped=%d", i+1, summary, want.sent, want.failed, want.skipped)
		}
		var logs []models.TelegramReminderLog
		if err := harness.database.Where("user_id = ?", user.ID).Find(&logs).Error; err != nil {
			t.Fatalf("run %d load logs: %v", i+1, err)
		}
		if len(logs) != 1 || logs[0].Status != want.status {
			t.Fatalf("run %d logs = %+v, want one row with status %s", i+1, logs, want.status)
		}
		if sent := want.status == models.ReminderStatusSent; sent != (logs[0].SentAt != nil) || sent != (logs[0].ErrorCode == nil) {
			t.Fatalf("run %d log fields inconsistent with status: %+v", i+1, logs[0])
		}
	}
	if botNotifier.calls != 2 {
		t.Fatalf("notifier calls = %d, want 2", botNotifier.calls)
	}
}
