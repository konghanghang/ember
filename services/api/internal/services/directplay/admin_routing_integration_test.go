package directplay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/p115quota"
)

// TestIntegrationPlaybackRolesFollowPlan exercises the real SQL role filter:
// administrators and users follow their plan, without an implicit shared fallback.
func TestIntegrationPlaybackRolesFollowPlan(t *testing.T) {
	database := newDirectPlayIntegrationDatabase(t)
	accounts := seedDirectPlayAccounts(t, database)
	ctx := context.Background()
	var bound models.P115Account
	if err := database.Where("owner_user_id IS NULL AND role = ?", models.P115AccountRolePlayback).First(&bound).Error; err != nil {
		t.Fatal(err)
	}
	group := models.PlanGroup{Key: "ROUTING", Name: "Routing fixture", P115PlaybackMode: models.P115PlaybackModeSystem,
		P115PlaybackAccountID: &bound.ID, P115TransferHourlyLimit: 7, P115TransferDailyLimit: 19}
	setMode := func(mode models.P115PlaybackMode) {
		t.Helper()
		values := map[string]any{"p115_playback_mode": mode, "p115_playback_account_id": nil}
		if mode == models.P115PlaybackModeSystem {
			values["p115_playback_account_id"] = bound.ID
		}
		if err := database.Model(&models.PlanGroup{}).Where("key = ?", "ROUTING").Updates(values).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	template := models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: group.Key, SimultaneousStreamLimit: 1}
	if err := database.Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"admin", "user"} {
		t.Run(role, func(t *testing.T) {
			user := models.User{ID: "routing-" + role, Username: "routing-" + role, Email: role + "@routing.example", Role: role, PlanGroup: &group.Key}
			if err := database.Create(&user).Error; err != nil {
				t.Fatal(err)
			}
			route, err := accounts.ResolvePlaybackRoute(ctx, user.ID, time.Now())
			if err != nil {
				t.Fatalf("system plan route: %v", err)
			}
			if route.PlaybackMode != models.P115PlaybackModeSystem || route.OwnerUserID != "" || route.AccountID != bound.ID ||
				route.TransferHourlyLimit != 7 || route.TransferDailyLimit != 19 || route.EffectiveMaxConcurrentStreams != 3 {
				t.Fatalf("plan policy or shared account capacity lost: %+v", route)
			}
			setMode(models.P115PlaybackModePersonal)
			if _, err := accounts.ResolvePlaybackRoute(ctx, user.ID, time.Now()); !errors.Is(err, p115account.ErrPersonalAccountMissing) {
				t.Fatalf("personal plan must not borrow shared account: %v", err)
			}
			// A pre-existing personal account must be selected by ownership, with
			// its effective concurrency capped by the same plan for both roles.
			var personal models.P115Account
			if err := database.Where("id = ?", route.AccountID).First(&personal).Error; err != nil {
				t.Fatal(err)
			}
			providerID := "provider-" + role
			personal.ID = "personal-" + role
			personal.OwnerUserID = &user.ID
			personal.ProviderUserID = &providerID
			if err := database.Create(&personal).Error; err != nil {
				t.Fatal(err)
			}
			if selected, err := accounts.ResolvePlaybackRoute(ctx, user.ID, time.Now()); err != nil || selected.AccountID != personal.ID || selected.OwnerUserID != user.ID || selected.EffectiveMaxConcurrentStreams != 1 {
				t.Fatalf("personal ownership/plan cap: route=%+v err=%v", selected, err)
			}
			if role == "admin" {
				if _, err := accounts.GetPersonalAccount(ctx, user.ID); !errors.Is(err, p115account.ErrPersonalPlanPolicyUnavailable) {
					t.Fatalf("personal management role boundary changed: %v", err)
				}
			}
			setMode(models.P115PlaybackModeSystem)
		})
	}
	// 第二个已启用的管理员账号只服务绑定它的分组；未绑定的 system 分组不借用任何账号。
	second := bound
	secondProvider := "provider-second-admin"
	second.ID, second.Alias, second.ProviderUserID = "playback-second-admin", "second", &secondProvider
	if err := database.Create(&second).Error; err != nil {
		t.Fatalf("second enabled administrator playback account: %v", err)
	}
	for key, accountID := range map[string]*string{"ROUTING_B": &second.ID, "ROUTING_UNBOUND": nil} {
		other := models.PlanGroup{Key: key, Name: key, P115PlaybackMode: models.P115PlaybackModeSystem,
			P115PlaybackAccountID: accountID, P115TransferHourlyLimit: 5, P115TransferDailyLimit: 10}
		if err := database.Create(&other).Error; err != nil {
			t.Fatal(err)
		}
		if err := database.Create(&models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: key, SimultaneousStreamLimit: 1}).Error; err != nil {
			t.Fatal(err)
		}
		user := models.User{ID: "routing-" + key, Username: "routing-" + key, Email: key + "@routing.example", Role: "user", PlanGroup: &other.Key}
		if err := database.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
	}
	if route, err := accounts.ResolvePlaybackRoute(ctx, "routing-ROUTING_B", time.Now()); err != nil || route.AccountID != second.ID {
		t.Fatalf("second binding: route=%+v err=%v", route, err)
	}
	if route, err := accounts.ResolvePlaybackRoute(ctx, "routing-user", time.Now()); err != nil || route.AccountID != bound.ID {
		t.Fatalf("first binding leaked to another account: route=%+v err=%v", route, err)
	}
	if _, err := accounts.ResolvePlaybackRoute(ctx, "routing-ROUTING_UNBOUND", time.Now()); !errors.Is(err, p115account.ErrAccountUnavailable) {
		t.Fatalf("unbound system plan borrowed an account: %v", err)
	}
	if _, err := accounts.ResolvePlaybackRoute(ctx, "missing-user", time.Now()); err == nil {
		t.Fatal("missing user admitted")
	}
	// An unset explicit group must use the configured default, including quotas.
	if err := database.Model(&models.PlanGroup{}).Where("is_default = ?", true).Update("is_default", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Model(&group).Update("is_default", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Model(&models.User{}).Where("id = ?", "routing-admin").Update("plan_group", nil).Error; err != nil {
		t.Fatal(err)
	}
	if route, err := accounts.ResolvePlaybackRoute(ctx, "routing-admin", time.Now()); err != nil || route.TransferHourlyLimit != 7 || route.PlaybackMode != models.P115PlaybackModeSystem {
		t.Fatalf("administrator default plan: route=%+v err=%v", route, err)
	}
	if err := database.Model(&models.P115Account{}).Where("role = ?", models.P115AccountRolePlayback).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.ResolvePlaybackRoute(ctx, "routing-admin", time.Now()); !errors.Is(err, p115account.ErrAccountUnavailable) {
		t.Fatalf("administrator bypassed disabled shared account: %v", err)
	}
	if err := database.Delete(&template).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.ResolvePlaybackRoute(ctx, "routing-admin", time.Now()); !errors.Is(err, p115account.ErrPersonalPlanPolicyUnavailable) {
		t.Fatalf("missing template must not grant administrator defaults: %v", err)
	}
}

// 实际套餐与关系选路贯穿 SQL、直链缓存、Redis 准入和转存任务，Provider 使用内存替身。
func TestIntegrationSeatSourceOverridesSystemUntilExit(t *testing.T) {
	ctx := t.Context()
	database := newDirectPlayIntegrationDatabase(t)
	accounts := seedDirectPlayAccounts(t, database)
	var personal models.P115Account
	if err := database.Where("role = ?", models.P115AccountRolePlayback).First(&personal).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Model(&personal).Update("provider_user_id", "5001").Error; err != nil {
		t.Fatal(err)
	}
	group := models.PlanGroup{Key: "SEAT", Name: "Seat fixture", P115PlaybackMode: models.P115PlaybackModeSystem, P115PlaybackAccountID: &personal.ID, P115TransferHourlyLimit: 5, P115TransferDailyLimit: 10}
	if err := database.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: group.Key, SimultaneousStreamLimit: 2}).Error; err != nil {
		t.Fatal(err)
	}
	host, passenger := "seat-host", "seat-user"
	for _, id := range []string{host, passenger} {
		if err := database.Create(&models.User{ID: id, Username: id, Email: id + "@example.test", Role: "user", PlanGroup: &group.Key, ResourceAccessGranted: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	providerID, capacity := "5002", p115account.MinCleanupCapacityGB
	personal.ID, personal.OwnerUserID, personal.ProviderUserID, personal.CleanupCapacityGB = "seat-account", &host, &providerID, &capacity
	if err := database.Create(&personal).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Create(&models.P115SeatHost{HostUserID: host, SharingEnabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	seat := models.P115Seat{HostUserID: &host, PassengerUserID: &passenger, Status: "active"}
	if err := database.Create(&seat).Error; err != nil {
		t.Fatal(err)
	}
	deriver, err := p115quota.NewKeyDeriver("fixture-key")
	if err != nil {
		t.Fatal(err)
	}
	provider := newFakeProvider()
	service, err := NewRoutedService(database, accounts, provider, p115quota.NewMemoryLeaseStore(), deriver, "server-seat", time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	req := routedMediaPathRequest("GET", "seat-playback")
	req.UserID = passenger
	if blocked, err := service.ResolveMediaPath(ctx, req); !errors.Is(err, ErrSeatUnavailable) || blocked.URL != "" {
		t.Fatalf("host sharing disabled by default: %v", err)
	}
	setHostEnabled := func(enabled bool) {
		t.Helper()
		if err := database.Model(&group).UpdateColumn("p115_seat_host_enabled", enabled).Error; err != nil {
			t.Fatal(err)
		}
	}
	setHostEnabled(true)
	candidate, err := service.ResolveMediaPath(ctx, req)
	if err != nil || candidate.Routing.PlaybackAccountOwner != "seat_host" || candidate.Routing.UserStreamLimit != 1 || candidate.PlaybackAccountRef == "" {
		t.Fatalf("first seat resolve: %+v %v", candidate.Routing, err)
	}
	var task models.PlaybackTransferTask
	if err := database.First(&task, "id = ?", candidate.TaskID).Error; err != nil || task.UserID == nil || *task.UserID != passenger || task.PlaybackAccountID != personal.ID {
		t.Fatalf("wrong seat transfer attribution: %v", err)
	}
	// 命中过的媒体和仍存活的用户租约均不得绕过车主资格复核。
	setHostEnabled(false)
	if blocked, err := service.ResolveMediaPath(ctx, req); !errors.Is(err, ErrSeatUnavailable) || blocked.URL != "" {
		t.Fatalf("cached redirect served despite disabled host: %v", err)
	}
	setHostEnabled(true)
	if resumed, err := service.ResolveMediaPath(ctx, req); err != nil || resumed.URL == "" || resumed.Routing.PlaybackAccountOwner != "seat_host" {
		t.Fatalf("seat did not resume after re-enable: %v", err)
	}
	if err := database.Model(&seat).Updates(map[string]any{"status": "ended", "ended_at": time.Now(), "end_reason": "left"}).Error; err != nil {
		t.Fatal(err)
	}
	if retry, err := service.ResolveMediaPath(ctx, req); !errors.Is(err, ErrPlaybackRouteChanged) || retry.URL != "" {
		t.Fatalf("old session changed account: %v", err)
	}
	req.PlaySessionID = "after-exit"
	after, err := service.ResolveMediaPath(ctx, req)
	if err != nil || after.Routing.PlaybackAccountOwner != "shared" || after.DownloadCacheHit() || after.PlaybackAccountRef == candidate.PlaybackAccountRef {
		t.Fatalf("new session did not use system: %+v %v", after.Routing, err)
	}
}
