package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

// 同账号刷新后尚未验证就再次换号，仍需区分新账号首次配置和原账号降配。
func TestIntegrationP115SeatSwap(t *testing.T) {
	h := newIntegrationHarness(t)
	ctx := context.Background()
	const first = "UID=100_A1_1700000000; CID=fixture"
	const other = "UID=200_F1_1700000003; CID=fixture"
	validator := &integrationFakeP115Validator{t: t, outcomes: map[string][]integrationP115ValidationOutcome{
		first: {{identity: p115integration.AccountIdentity{ProviderUserID: "100"}}},
		other: {{identity: p115integration.AccountIdentity{ProviderUserID: "200"}}},
	}}
	accounts, err := p115account.NewService(h.database, strings.Repeat("x", 32), validator)
	if err != nil {
		t.Fatal(err)
	}
	owner := h.seedUser(t, models.User{Username: "swapowner", Email: "swapowner@example.org"})
	member := h.seedUser(t, models.User{Username: "swapmember", Email: "swapmember@example.org"})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// 车主未指定分组时跟随默认分组的共享资格。
	must(h.database.Model(&owner).UpdateColumn("plan_group", nil).Error)
	must(h.database.Model(&models.PlanGroup{}).Where("is_default").UpdateColumn("p115_seat_host_enabled", true).Error)
	configure := func(limit int) {
		t.Helper()
		_, err := accounts.ValidatePersonalAccount(ctx, owner.ID)
		must(err)
		_, err = accounts.UpdatePersonalDirectory(ctx, owner.ID, "/Playback", nil)
		must(err)
		_, err = accounts.UpdatePersonalConcurrency(ctx, owner.ID, limit)
		must(err)
		_, err = accounts.SetPersonalEnabled(ctx, owner.ID, true)
		must(err)
	}
	_, err = accounts.CreatePersonalAccount(ctx, owner.ID, first)
	must(err)
	configure(2)
	capacity := 200
	_, err = accounts.SetPersonalCleanupCapacity(ctx, owner.ID, &capacity)
	must(err)
	now := time.Now()
	must(h.database.Create(&models.P115SeatHost{HostUserID: owner.ID, SharingEnabled: true, RiskAcknowledgedAt: &now}).Error)
	must(h.database.Create(&models.P115Seat{HostUserID: &owner.ID, PassengerUserID: &member.ID, Status: "active"}).Error)
	for _, cookie := range []string{"UID=00100_D1_1700000001", "UID=100_F1_1700000002"} {
		summary, err := accounts.ReplacePersonalCookie(ctx, owner.ID, cookie)
		must(err)
		if summary.MaxConcurrentStreams == nil || *summary.MaxConcurrentStreams != 2 {
			t.Fatal("same account lost configured capacity")
		}
	}
	summary, err := accounts.ReplacePersonalCookie(ctx, owner.ID, other)
	must(err)
	if summary.MaxConcurrentStreams != nil || summary.Enabled || summary.ProviderUserID != nil {
		t.Fatal("replacement account inherited old capacity or validation")
	}
	configure(1)
	route, err := accounts.ResolvePlaybackRoute(ctx, member.ID, time.Now())
	if !errors.Is(err, p115account.ErrAccountUnavailable) || route.SeatRole != "passenger" {
		t.Fatal("insufficient capacity must pause but retain membership")
	}
	_, err = accounts.UpdatePersonalConcurrency(ctx, owner.ID, 2)
	must(err)
	route, err = accounts.ResolvePlaybackRoute(ctx, member.ID, time.Now())
	must(err)
	if route.ProviderUserID != "200" || route.UserStreamLimit != 1 {
		t.Fatal("passenger did not resume on new account")
	}
	if _, err = accounts.UpdatePersonalConcurrency(ctx, owner.ID, 1); !errors.Is(err, p115account.ErrSeatCapacityConflict) {
		t.Fatalf("normal reduction: %v", err)
	}
}
