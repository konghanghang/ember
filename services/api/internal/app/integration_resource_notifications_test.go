package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/models"
	rp "github.com/konghang/ember/backend/internal/services/resourcepoints"
)

// 通过缓冲通道收集异步通知，模拟投递失败而不连接真实 Bot。
type notificationProbe struct {
	submissions chan notifier.ResourceSubmissionNotification
	expiry      chan notifier.HiddenLibraryExpiryNotification
	expiryErr   error
}

func (p *notificationProbe) NotifyResourceSubmission(_ context.Context, data notifier.ResourceSubmissionNotification) error {
	p.submissions <- data
	return errors.New("mock submission delivery failed")
}

func (p *notificationProbe) NotifyHiddenLibraryExpiry(_ context.Context, data notifier.HiddenLibraryExpiryNotification) error {
	p.expiry <- data
	return p.expiryErr
}

func TestIntegrationResourceNotifications(t *testing.T) {
	h := newIntegrationHarness(t)
	probe := &notificationProbe{submissions: make(chan notifier.ResourceSubmissionNotification, 8)}
	h.submissions.Service.WithNotifier(probe)
	telegramID := int64(908070)
	member := h.seedUser(t, models.User{Username: "notifyuser", Email: "notifyuser@example.org", TelegramID: &telegramID})
	unbound := h.seedUser(t, models.User{Username: "unbound", Email: "unbound@example.org"})
	submit := func(userID, action, ref string, want int) models.ResourceSubmission {
		t.Helper()
		sub := seedPointSubmission(t, h, userID, ref)
		path := reviewSubmissions + "/" + sub.ID + "/" + action
		body := `{"expectedStatus":"awaiting_import","expectedAttemptId":"` + ref + `","reviewNote":"重复资源"}`
		if action == "approve" {
			body = `{"expectedStatus":"awaiting_import","expectedAttemptId":"` + ref + `","bonusPoints":4,"reviewNote":"内部备注"}`
		}
		if w := h.performAdminRequest("POST", path, []byte(body)); w.Code != want {
			t.Fatalf("%s got %d want %d", action, w.Code, want)
		}
		return sub
	}
	next := func(sub models.ResourceSubmission, status string) notifier.ResourceSubmissionNotification {
		t.Helper()
		select {
		case msg := <-probe.submissions:
			if msg.TelegramID != telegramID || msg.SubmissionID != sub.ID || msg.Title != sub.Title || msg.Status != status {
				t.Fatal("incorrect submission notification")
			}
			return msg
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for notification")
		}
		return notifier.ResourceSubmissionNotification{}
	}

	// 审计写失败回滚时不能通知，未绑定会员也不能接收私聊。
	if err := h.database.Exec(`ALTER TABLE admin_operation_logs ADD CONSTRAINT notification_block CHECK (action <> 'ApproveResourceSubmission' OR result <> 'success')`).Error; err != nil {
		t.Fatal(err)
	}
	submit(member.ID, "approve", "rolled-back", 500)
	if err := h.database.Exec("ALTER TABLE admin_operation_logs DROP CONSTRAINT notification_block").Error; err != nil {
		t.Fatal(err)
	}
	submit(unbound.ID, "reject", "unbound", 200)
	approved := submit(member.ID, "approve", "confirmed", 200)
	msg := next(approved, "approved")
	if msg.AwardedPoints != 21 || msg.BonusPoints != 4 || msg.Balance != 21 || msg.ReviewNote != "" {
		t.Fatal("wrong reward or leaked internal note")
	}
	rejected := submit(member.ID, "reject", "duplicate", 200)
	if reason := next(rejected, "rejected"); reason.ReviewNote != "重复资源" || reason.AwardedPoints != 0 || reason.BonusPoints != 0 {
		t.Fatal("wrong rejection details")
	}
	var b models.UserPointBalance
	if err := h.database.Where("user_id=?", member.ID).Take(&b).Error; err != nil || b.Balance != 21 {
		t.Fatal("delivery failure changed points")
	}
	for id, status := range map[string]string{approved.ID: "approved", rejected.ID: "rejected"} {
		var row models.ResourceSubmission
		if err := h.database.Where("id=?", id).Take(&row).Error; err != nil || row.Status != status {
			t.Fatal("delivery failure changed review state")
		}
	}
	select {
	case <-probe.submissions:
		t.Fatal("unexpected duplicate, unbound or rolled-back notification")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestIntegrationHiddenLibraryReminders(t *testing.T) {
	h := newIntegrationHarness(t)
	probe := &notificationProbe{expiry: make(chan notifier.HiddenLibraryExpiryNotification, 16)}
	loc := config.LoadConfiguredTimezone()
	const setting = "HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS"
	config.InvalidateCachedSetting(setting)
	t.Cleanup(func() { config.InvalidateCachedSetting(setting) })
	telegramID := int64(190801)
	member := h.seedUser(t, models.User{Username: "reminduser", Email: "reminduser@example.org", TelegramID: &telegramID})
	other := h.seedUser(t, models.User{Username: "unboundreader", Email: "read@example.org"})
	now := time.Now().In(loc).Truncate(time.Second)
	seed := func(owner, library, status string, days int) models.UserHiddenLibraryGrant {
		t.Helper()
		cfg := models.HiddenLibraryConfig{LibraryID: library, LibraryName: "兑换包" + library, LibraryType: "movies", Enabled: true, PointsPerMonth: 15}
		if err := h.database.Create(&cfg).Error; err != nil {
			t.Fatal(err)
		}
		if err := h.database.Create(&models.HiddenLibraryMember{PackageID: library, LibraryID: "film-b", LibraryName: "影展", LibraryType: "movies"}).Error; err != nil {
			t.Fatal(err)
		}
		g := models.UserHiddenLibraryGrant{UserID: owner, LibraryID: library, Status: status, Version: 1, LastRedeemedAt: now.AddDate(0, 0, -28), ExpiresAt: now.AddDate(0, 0, days)}
		if err := h.database.Create(&g).Error; err != nil {
			t.Fatal(err)
		}
		return g
	}
	grant := seed(member.ID, "soon", "active", 1)
	seed(member.ID, "future", "active", 4)
	seed(member.ID, "past", "active", -1)
	seed(member.ID, "cancelled", "revoked", 1)
	seed(member.ID, "expired", "expired", 1)
	unbound := seed(other.ID, "unbound", "active", 1)
	scan := func() error { return rp.RemindHiddenLibraries(t.Context(), h.database, loc, probe) }
	verify := func(deadline time.Time) {
		t.Helper()
		if len(probe.expiry) != 1 {
			t.Fatalf("expected one reminder, got %d", len(probe.expiry))
		}
		msg := <-probe.expiry
		if msg.GrantID != grant.ID || msg.TelegramID != telegramID || msg.LibraryName != "兑换包soon" || msg.ExpiresAt != deadline.In(loc).Format(time.RFC3339) {
			t.Fatal("incorrect reminder recipient or deadline")
		}
		var stored models.UserHiddenLibraryGrant
		if err := h.database.Where("id=?", grant.ID).Take(&stored).Error; err != nil || stored.ExpiryNotifiedFor == nil || !stored.ExpiryNotifiedFor.Equal(deadline) {
			t.Fatal("missing expiry reminder mark")
		}
	}
	// 两个扫描并发命中相同窗口，仅一个可以认领并发送。
	ready, done := make(chan struct{}), make(chan error, 2)
	for range 2 {
		go func() { <-ready; done <- scan() }()
	}
	close(ready)
	if err := errors.Join(<-done, <-done); err != nil {
		t.Fatal(err)
	}
	verify(grant.ExpiresAt)
	if err := h.database.Where("id=?", unbound.ID).Take(&unbound).Error; err != nil || unbound.ExpiryNotifiedFor != nil {
		t.Fatal("unbound grant incorrectly consumed reminder")
	}
	if err := scan(); err != nil || len(probe.expiry) > 0 {
		t.Fatalf("duplicate delivery: %v", err)
	}
	renewed := now.AddDate(0, 0, 2)
	if err := h.database.Model(&grant).Updates(map[string]any{"version": 2, "expires_at": renewed}).Error; err != nil {
		t.Fatal(err)
	}
	h.setSetting(t, setting, "0")
	if err := scan(); err != nil || len(probe.expiry) > 0 {
		t.Fatalf("disabled delivery: %v", err)
	}
	h.setSetting(t, setting, "3")
	// 投递结果不明时不应在下一轮重复提醒。
	probe.expiryErr = errors.New("mock expiry delivery failed")
	if err := scan(); err != nil {
		t.Fatal(err)
	}
	verify(renewed)
	if err := scan(); err != nil || len(probe.expiry) > 0 {
		t.Fatalf("unexpected retry after failed delivery: %v", err)
	}
}
