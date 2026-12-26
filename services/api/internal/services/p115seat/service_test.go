package p115seat

import (
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115quota"
)

func TestEligibilityAndMask(t *testing.T) {
	member := models.User{Role: "user", IsActive: true, ResourceAccessGranted: true, IsOperator: true}
	if !eligible(&member) {
		t.Fatal("operator still has personal access")
	}
	for _, change := range []func(*models.User){
		func(u *models.User) { u.Role = "admin" },
		func(u *models.User) { u.ResourceAccessGranted = false },
		func(u *models.User) { u.IsActive = false },
		func(u *models.User) { u.EmbyDisabled = true },
		func(u *models.User) { u.EmbyAccessDisabled = true },
	} {
		u := member
		change(&u)
		if eligible(&u) {
			t.Fatal("ineligible member accepted")
		}
	}
	if masked("车主小明") != "车***明" || masked("a") != "***" {
		t.Fatal("unmasked name")
	}
}

func TestInviteAttemptLimits(t *testing.T) {
	now := time.Now()
	var a models.P115SeatJoinAttempt
	for range 5 {
		if !allowAttempt(&a, now) {
			t.Fatal("locked prematurely")
		}
		recordAttempt(&a, now, false)
	}
	if allowAttempt(&a, now.Add(59*time.Minute)) {
		t.Fatal("lock missing")
	}
	now = now.Add(time.Hour)
	for range 10 {
		if !allowAttempt(&a, now) {
			t.Fatal("expired lock or hourly limit")
		}
		recordAttempt(&a, now, true)
	}
	if allowAttempt(&a, now) {
		t.Fatal("hourly limit missing")
	}
	if !allowAttempt(&a, now.Add(time.Hour)) {
		t.Fatal("window should reset")
	}
}

func TestUsageUnavailableVsZero(t *testing.T) {
	key := strings.Repeat("k", 32)
	provider := "123"
	account := &models.P115Account{ProviderUserID: &provider}
	unknown := NewService("Asia/Shanghai").WithUsage(p115quota.UnavailableLeaseStore{}, key)
	if unknown.occupation(t.Context(), account) != nil {
		t.Fatal("unavailable Redis reported zero")
	}
	live := NewService("Asia/Shanghai").WithUsage(p115quota.NewMemoryLeaseStore(), key)
	if value := live.occupation(t.Context(), account); value == nil || *value != 0 {
		t.Fatal("empty lease store should report zero")
	}
}
