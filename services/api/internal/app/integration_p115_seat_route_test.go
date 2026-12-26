package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/p115seat"
)

// system 用户加入车队后只用车主账号，换绑、容量不足、成员退出时旧选路不得继续签发。
func TestIntegrationP115SeatRoute(t *testing.T) {
	h := newIntegrationHarness(t)
	ctx := context.Background()
	accounts, err := p115account.NewService(h.database, strings.Repeat("x", 32), &integrationFakeP115Validator{t: t})
	if err != nil {
		t.Fatal(err)
	}
	team := p115seat.NewService("Asia/Shanghai")
	platform := seedIntegrationAdminPlaybackAccount(t, h, "platform", "991", true)
	group := h.seedPlanGroup(t, models.PlanGroup{Key: "SEAT_SYSTEM", P115PlaybackMode: models.P115PlaybackModeSystem, P115PlaybackAccountID: &platform.ID})
	h.seedPlanGroupTemplate(t, models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: group.Key, SimultaneousStreamLimit: 2})
	hostGroup := h.seedPlanGroup(t, models.PlanGroup{Key: "SEAT_HOST", P115PlaybackMode: models.P115PlaybackModeSystem, P115PlaybackAccountID: &platform.ID, P115SeatHostEnabled: true})
	h.seedPlanGroupTemplate(t, models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: hostGroup.Key, SimultaneousStreamLimit: 2})
	seed := func(name, key string) models.User {
		return h.seedUser(t, models.User{Username: name, Email: name + "@example.org", PlanGroup: &key})
	}
	owner := seed("routeowner", hostGroup.Key)
	member, second := seed("routemember", group.Key), seed("routesecond", group.Key)
	bind := func(id, uid string, capacity int) {
		t.Helper()
		now := time.Now()
		a := integrationP115Account(id, models.P115AccountRolePlayback, "cipher-"+id, uid)
		dir, path, cleanup := "directory", "/target", 200
		a.OwnerUserID, a.TargetParentID, a.TargetParentPath = &owner.ID, &dir, &path
		a.MaxConcurrentStreams, a.CleanupCapacityGB = &capacity, &cleanup
		a.LastValidatedAt, a.Status, a.Enabled = &now, models.P115AccountStatusActive, true
		if err := h.database.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
	}
	join := func(uid string) {
		t.Helper()
		invite, err := team.CreateInvite(ctx, owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := team.Join(ctx, uid, invite.InviteCode); err != nil {
			t.Fatal(err)
		}
	}
	check := func(uid, expectedAccount, role string, limit int) p115account.PlaybackRoute {
		t.Helper()
		route, err := accounts.ResolvePlaybackRoute(ctx, uid, time.Now())
		if err != nil || route.AccountID != expectedAccount || route.SeatRole != role || route.UserStreamLimit != limit || route.PlaybackMode != models.P115PlaybackModeSystem {
			t.Fatalf("expected %s/%d on %s, got %s/%d on %s: %v", role, limit, expectedAccount, route.SeatRole, route.UserStreamLimit, route.AccountID, err)
		}
		if err := accounts.RevalidatePlaybackRoute(ctx, route); err != nil {
			t.Fatalf("revalidate %s: %v", role, err)
		}
		return route
	}
	reject := func(route p115account.PlaybackRoute) {
		t.Helper()
		if err := accounts.RevalidatePlaybackRoute(ctx, route); !errors.Is(err, p115account.ErrRuntimeStateChanged) {
			t.Fatalf("stale %s route: %v", route.SeatRole, err)
		}
	}
	unavailable := func() {
		t.Helper()
		route, err := accounts.ResolvePlaybackRoute(ctx, member.ID, time.Now())
		if !errors.Is(err, p115account.ErrAccountUnavailable) || route.SeatRole != "passenger" || route.AccountID != "" {
			t.Fatalf("seat unavailable: %s %v", route.AccountID, err)
		}
	}
	bind("host-first", "992", 2)
	before := check(member.ID, platform.ID, "", 0)
	if err := team.SetSharing(ctx, owner.ID, true, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.SetPersonalCleanupCapacity(ctx, owner.ID, nil); !errors.Is(err, p115account.ErrSeatCleanupRequired) {
		t.Fatalf("clear while sharing: %v", err)
	}
	if result, err := accounts.UpdatePersonalConcurrency(ctx, owner.ID, 3); err != nil || *result.MaxConcurrentStreams != 3 || *result.EffectiveMaxConcurrentStreams != 2 {
		t.Fatalf("account capacity independent of template: %v", err)
	}
	join(member.ID)
	reject(before)
	host := check(owner.ID, "host-first", "host", 2)
	old := check(member.ID, "host-first", "passenger", 1)
	join(second.ID)
	reject(host)
	check(owner.ID, "host-first", "host", 1)
	// 车主切换到未开放的分组时仅暂停共享，乘客身份与车主自用路数保持不变。
	if err := h.database.Model(&owner).UpdateColumn("plan_group", group.Key).Error; err != nil {
		t.Fatal(err)
	}
	reject(old)
	unavailable()
	check(owner.ID, "host-first", "host", 1)
	if err := h.database.Model(&owner).UpdateColumn("plan_group", hostGroup.Key).Error; err != nil {
		t.Fatal(err)
	}
	check(member.ID, "host-first", "passenger", 1)
	if _, err := accounts.UpdatePersonalConcurrency(ctx, owner.ID, 2); !errors.Is(err, p115account.ErrSeatCapacityConflict) {
		t.Fatalf("shrink: %v", err)
	}
	if err := h.database.Model(&owner).UpdateColumn("resource_access_granted", false).Error; err != nil {
		t.Fatal(err)
	}
	reject(old)
	unavailable()
	if err := h.database.Model(&owner).UpdateColumn("resource_access_granted", true).Error; err != nil {
		t.Fatal(err)
	}
	check(member.ID, "host-first", "passenger", 1)
	if err := accounts.RevokePersonalAccount(ctx, owner.ID); err != nil {
		t.Fatal(err)
	}
	reject(old)
	unavailable()
	bind("host-second", "993", 2)
	check(owner.ID, "host-second", "host", 2)
	unavailable()
	secondSeat, err := team.Seat(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := team.Leave(ctx, second.ID, secondSeat.SeatID); err != nil {
		t.Fatal(err)
	}
	current := check(member.ID, "host-second", "passenger", 1)
	memberSeat, err := team.Seat(ctx, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := team.Leave(ctx, member.ID, memberSeat.SeatID); err != nil {
		t.Fatal(err)
	}
	reject(current)
	check(member.ID, platform.ID, "", 0)
}
