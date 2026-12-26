package p115account

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/models"
)

func TestSeatCapacityIndependentOfPlan(t *testing.T) {
	for _, tt := range []struct{ n, m, l, want int }{
		{3, 2, 2, 1}, {3, 1, 2, 2}, {5, 2, 2, 2}, {5, 2, 0, 3}, {2, 4, 2, 2}, {2, 4, 1, 1}, {3, 0, 1, 1},
	} {
		if got := HostStreamLimit(tt.n, tt.m, tt.l); got != tt.want {
			t.Errorf("N=%d M=%d L=%d got %d want %d", tt.n, tt.m, tt.l, got, tt.want)
		}
	}
	for _, tt := range []struct {
		prev, next, m int
		reject        bool
	}{{5, 4, 4, true}, {5, 3, 2, false}, {2, 3, 4, false}, {0, 2, 4, false}, {3, 2, 4, true}} {
		if err := checkSeatReduction(intPointer(tt.prev), tt.next, tt.m); errors.Is(err, ErrSeatCapacityConflict) != tt.reject {
			t.Errorf("reduction %+v: %v", tt, err)
		}
	}
}

func TestSeatRouteOverridesBothPlansAndFailsClosed(t *testing.T) {
	now := time.Now()
	account := systemRouteFixtureAccount("owner-account", "201")
	account.OwnerUserID = stringPointer("owner")
	account.CleanupCapacityGB = intPointer(200)
	account.MaxConcurrentStreams = intPointer(3)
	platform := systemRouteFixtureAccount("platform", "202")
	own := systemRouteFixtureAccount("personal", "203")
	own.OwnerUserID = stringPointer("passenger")
	store := &fakeAccountStore{accounts: map[string]*models.P115Account{"platform": platform, "owner-account": account, "personal": own}}
	svc := newServiceWithDependencies(store, fakeCredentialCipher{})
	ctx := context.Background()
	for _, mode := range []models.P115PlaybackMode{models.P115PlaybackModeSystem, models.P115PlaybackModePersonal} {
		policy := systemRouteFixturePolicy("platform")
		policy.PlaybackMode = mode
		policy.SimultaneousStreamLimit = 2
		policy.seat = seatMembership{SeatID: "seat", HostUserID: "owner", Eligible: true, PassengerCount: 2}
		store.personalPolicy = policy
		route, err := svc.ResolvePlaybackRoute(ctx, "passenger", now)
		if err != nil || route.SeatRole != "passenger" || route.SeatID != "seat" || route.OwnerUserID != "owner" || route.RequesterUserID != "passenger" || route.AccountID != "owner-account" || route.UserStreamLimit != 1 || route.EffectiveMaxConcurrentStreams != 3 || route.PlaybackMode != mode {
			t.Fatalf("passenger route=%+v err=%v", route, err)
		}
		store.personalPolicy.seat.SeatID = ""
		host, err := svc.ResolvePlaybackRoute(ctx, "owner", now)
		if err != nil || host.SeatRole != "host" || host.UserStreamLimit != 1 || host.EffectiveMaxConcurrentStreams != 3 {
			t.Fatalf("host=%+v err=%v", host, err)
		}
		account.MaxConcurrentStreams = intPointer(2)
		host, err = svc.ResolvePlaybackRoute(ctx, "owner", now)
		if err != nil || host.UserStreamLimit != 2 {
			t.Fatalf("undersized host=%+v err=%v", host, err)
		}
		store.personalPolicy = policy
		if r, err := svc.ResolvePlaybackRoute(ctx, "passenger", now); !errors.Is(err, ErrAccountUnavailable) || r.SeatRole != "passenger" {
			t.Fatalf("undersized %+v err=%v", r, err)
		}
		account.MaxConcurrentStreams = intPointer(3)
		store.personalPolicy.seat.Eligible = false
		if _, err := svc.ResolvePlaybackRoute(ctx, "passenger", now); !errors.Is(err, ErrAccountUnavailable) {
			t.Fatalf("blocked owner: %v", err)
		}
		store.personalPolicy = policy
		account.CleanupCapacityGB = nil
		if _, err := svc.ResolvePlaybackRoute(ctx, "passenger", now); !errors.Is(err, ErrAccountUnavailable) {
			t.Fatalf("missing cleanup: %v", err)
		}
		account.CleanupCapacityGB = intPointer(200)
		store.personalPolicy.seat = seatMembership{}
		normal, err := svc.ResolvePlaybackRoute(ctx, "passenger", now)
		if err != nil || normal.AccountID == route.AccountID || normal.UserStreamLimit != 0 || normal.SeatRole != "" {
			t.Fatalf("after exit %+v err=%v", normal, err)
		}
	}
}

func TestCurrentRouteRejectsMembershipChange(t *testing.T) {
	store, mock := newAcquireStoreForTest(t)
	route := PlaybackRoute{AccountID: "own", RequesterUserID: "member", OwnerUserID: "member", SeatRole: "host", UserStreamLimit: 2, ConfiguredMaxConcurrentStreams: 3, SimultaneousStreamLimit: 2}
	for _, tt := range []struct {
		count int
		valid bool
	}{{1, true}, {2, false}} {
		mock.ExpectQuery("SELECT .*p115_seats.*").WillReturnRows(sqlmock.NewRows([]string{"host_user_id", "passenger_count", "eligible"}).AddRow("member", tt.count, true))
		err := store.CheckPlaybackRoute(context.Background(), route)
		if (err == nil) != tt.valid {
			t.Errorf("count=%d: %v", tt.count, err)
		}
	}
	route.SeatRole = ""
	mock.ExpectQuery("SELECT .*p115_seats.*").WillReturnRows(sqlmock.NewRows([]string{"host_user_id", "seat_id", "eligible"}).AddRow("host", "new", true))
	if err := store.CheckPlaybackRoute(context.Background(), route); !errors.Is(err, ErrRuntimeStateChanged) {
		t.Fatalf("new membership: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
