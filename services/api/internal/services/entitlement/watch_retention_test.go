package entitlement

import (
	"context"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

// TestWatchRetentionInvalidationCannotRevive protects fallback, unrelated grants and explicit repurchase.
func TestWatchRetentionInvalidationCannotRevive(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 10, 8, 15, 0, 0, 0, loc)
	ranks := map[string]int{"A": 10, "B": 20}
	owned := []Holding{{PlanGroup: "A", ValidityType: Permanent, WatchRetentionInvalidatedAt: &now}}
	got, err := Resolve(owned, ranks, now)
	if err != nil || got != nil {
		t.Fatalf("invalidated grant revived: %+v %v", got, err)
	}
	next, err := Grant(owned, []Benefit{{PlanGroup: "B", ValidityType: Duration, DurationDays: 1}}, ranks, now, loc)
	if err != nil || next[0].WatchRetentionInvalidatedAt == nil {
		t.Fatalf("unrelated purchase reset A: %+v %v", next, err)
	}
	next, err = Grant(owned, []Benefit{{PlanGroup: "A", ValidityType: Permanent}}, ranks, now, loc)
	if err != nil || next[0].WatchRetentionInvalidatedAt != nil {
		t.Fatalf("repurchase did not recover A: %+v %v", next, err)
	}
}

// TestWatchRetentionSchedule covers configurable cron and exact calendar boundaries.
func TestWatchRetentionSchedule(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	start := time.Date(2026, 10, 8, 15, 0, 0, 0, loc)
	first, err := FirstWatchRetentionCheck(start, 30, "0 2 * * *", loc)
	want := time.Date(2026, 11, 8, 2, 0, 0, 0, loc)
	if err != nil || !first.Equal(want) {
		t.Fatalf("first=%s err=%v", first, err)
	}
	first, err = FirstWatchRetentionCheck(start, 14, "0 16 * * *", loc)
	if err != nil || !first.Equal(time.Date(2026, 10, 22, 16, 0, 0, 0, loc)) {
		t.Fatalf("custom=%s err=%v", first, err)
	}
	exact := time.Date(2026, 10, 8, 2, 0, 0, 0, loc)
	first, err = FirstWatchRetentionCheck(exact, 30, "0 2 * * *", loc)
	if err != nil || !first.Equal(exact.AddDate(0, 0, 30)) {
		t.Fatalf("exact boundary=%s %v", first, err)
	}
	if _, err = FirstWatchRetentionCheck(start, 30, "bad", loc); err == nil {
		t.Fatal("accepted invalid cron")
	}
	if _, err = FirstWatchRetentionCheck(start, 30, "@every 24h", loc); err == nil {
		t.Fatal("accepted interval schedule without runtime phase")
	}
}

// TestWatchRetentionWindowStartAlignsToBusinessMidnight 验证窗口起点按业务时区对齐到 N 天前 00:00:00。
func TestWatchRetentionWindowStartAlignsToBusinessMidnight(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	// UTC 2026-12-01 18:00 == Asia/Shanghai 2026-12-02 02:00 -> 倒推 30 天为 2026-11-02 00:00:00+08:00
	atUTC := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	got := WatchRetentionWindowStart(atUTC, 30, loc)
	want := time.Date(2026, 11, 2, 0, 0, 0, 0, loc)
	if !got.Equal(want) || got.Location() != loc {
		t.Fatalf("got=%s want=%s", got, want)
	}
}

// TestRegisterRetentionScheduleSuspendsUnsupportedSettings protects upgrades with an existing interval expression.
func TestRegisterRetentionScheduleSuspendsUnsupportedSettings(t *testing.T) {
	previous := registeredRetentionSchedule.Load()
	t.Cleanup(func() { registeredRetentionSchedule.Store(previous) })
	loc, _ := time.LoadLocation("Asia/Shanghai")
	for _, tc := range []struct {
		expression string
		enabled    bool
		want       bool
	}{
		{"@every 24h", true, false}, {"invalid", true, false},
		{"0 2 * * *", true, true}, {"@daily", true, true}, {"0 2 * * *", false, false},
	} {
		RegisterRetentionSchedule(context.Background(), tc.expression, loc, tc.enabled)
		state := RegisteredRetentionSchedule()
		if state.Enabled != tc.want || state.Expression != tc.expression || state.Location != loc {
			t.Fatalf("runtime schedule=%+v want enabled=%t", state, tc.want)
		}
	}
}

// TestRetentionActivationAndSnapshot keeps rule changes from replacing a holding's actual start.
func TestRetentionActivationAndSnapshot(t *testing.T) {
	now := time.Now()
	old := now.AddDate(0, 0, -10)
	holding := models.UserEntitlement{WatchRetentionStartedAt: &old}
	group := models.PlanGroup{Key: "A", WatchRetentionDays: 30, WatchRetentionMinMinutes: 60}
	if !RetentionStart(holding).Equal(old) {
		t.Fatal("policy replaced the entitlement's actual start")
	}
	if RetentionStart(models.UserEntitlement{}) != nil {
		t.Fatal("policy invented a start for a legacy holding")
	}
	zero := time.Time{}
	if RetentionStart(models.UserEntitlement{WatchRetentionStartedAt: &zero}) != nil {
		t.Fatal("zero activation became eligible")
	}
	holding.WatchRetentionInvalidatedAt = &old
	if RetentionStart(holding) != nil {
		t.Fatal("policy revived invalidated grant")
	}
	a := &retentionSnapshot{User: models.User{EmbyID: "emby"}, Group: group, Start: now}
	b := *a
	if !sameRetentionSnapshot(a, &b) {
		t.Fatal("identical snapshot rejected")
	}
	b.Start = old
	if sameRetentionSnapshot(a, &b) {
		t.Fatal("accepted stale grace")
	}
	b = *a
	b.User.EmbyID = "new"
	if sameRetentionSnapshot(a, &b) {
		t.Fatal("accepted changed identity")
	}
	b = *a
	b.Group.WatchRetentionMinMinutes = 120
	if sameRetentionSnapshot(a, &b) {
		t.Fatal("accepted changed policy")
	}
}

// TestRetentionScheduleUsesGlobalTimezone rejects per-expression overrides and preserves DST calendar semantics.
func TestRetentionScheduleUsesGlobalTimezone(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	start := time.Date(2026, 3, 7, 12, 0, 0, 0, loc)
	next, err := FirstWatchRetentionCheck(start, 1, "0 12 * * *", loc)
	if err != nil || next.Sub(start) != 23*time.Hour {
		t.Fatalf("calendar boundary: %s %v", next, err)
	}
	if _, err := FirstWatchRetentionCheck(start, 30, "CRON_TZ=UTC 0 2 * * *", loc); err == nil {
		t.Fatal("accepted timezone override")
	}
	old := registeredRetentionSchedule.Load()
	t.Cleanup(func() { registeredRetentionSchedule.Store(old) })
	RegisterRetentionSchedule(context.Background(), "0 3 * * *", loc, true)
	if got := RegisteredRetentionSchedule(); got.Expression != "0 3 * * *" || got.Location != loc || !got.Enabled {
		t.Fatalf("schedule %+v", got)
	}
}
