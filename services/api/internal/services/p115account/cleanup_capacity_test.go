package p115account

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115quota"
)

func cleanupFixtureStore() *fakeAccountStore {
	providerUserID := "100"
	target := "900"
	return &fakeAccountStore{accounts: map[string]*models.P115Account{
		"shared": {ID: "shared", Role: models.P115AccountRolePlayback, Alias: "共享播放", ProviderUserID: &providerUserID,
			TargetParentID: &target, CookieCiphertext: stringPointer("encrypted:cookie"), AppType: stringPointer("web"),
			UserAgent: stringPointer("ua"), Status: models.P115AccountStatusActive, Enabled: true},
		"source": {ID: "source", Role: models.P115AccountRoleSource, Status: models.P115AccountStatusActive},
		"personal": {ID: "personal", Role: models.P115AccountRolePlayback, OwnerUserID: stringPointer("user-1"),
			ProviderUserID: &providerUserID, TargetParentID: &target, Status: models.P115AccountStatusActive, Enabled: true},
	}}
}

func TestSetCleanupCapacityValidatesAndPersists(t *testing.T) {
	store := cleanupFixtureStore()
	service := newServiceWithDependencies(store, fakeCredentialCipher{})

	for _, bad := range []int{0, 199, -1, 1_000_001} {
		value := bad
		if _, err := service.SetCleanupCapacity(context.Background(), "shared", &value); !errors.Is(err, ErrCleanupCapacityInvalid) {
			t.Fatalf("capacity %d: want ErrCleanupCapacityInvalid, got %v", bad, err)
		}
	}
	if store.cleanupCapacityCalls != 0 {
		t.Fatal("invalid capacity must not reach store")
	}

	value := 200
	summary, err := service.SetCleanupCapacity(context.Background(), "shared", &value)
	if err != nil {
		t.Fatalf("SetCleanupCapacity error: %v", err)
	}
	if summary.CleanupCapacityGB == nil || *summary.CleanupCapacityGB != 200 {
		t.Fatalf("summary capacity = %v", summary.CleanupCapacityGB)
	}

	summary, err = service.SetCleanupCapacity(context.Background(), "shared", nil)
	if err != nil || summary.CleanupCapacityGB != nil {
		t.Fatalf("clearing capacity: summary=%+v err=%v", summary, err)
	}
}

func TestSetCleanupCapacityRejectsSourceAndPersonalAccounts(t *testing.T) {
	service := newServiceWithDependencies(cleanupFixtureStore(), fakeCredentialCipher{})
	value := 300
	if _, err := service.SetCleanupCapacity(context.Background(), "source", &value); !errors.Is(err, ErrCleanupPlaybackOnly) {
		t.Fatalf("source account: want ErrCleanupPlaybackOnly, got %v", err)
	}
	if _, err := service.SetCleanupCapacity(context.Background(), "personal", &value); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("admin path must not touch personal account, got %v", err)
	}
}

func TestSetPersonalCleanupCapacityOnlyTouchesOwnAccount(t *testing.T) {
	store := cleanupFixtureStore()
	service := newServiceWithDependencies(store, fakeCredentialCipher{})
	value := 500
	summary, err := service.SetPersonalCleanupCapacity(context.Background(), "user-1", &value)
	if err != nil {
		t.Fatalf("SetPersonalCleanupCapacity error: %v", err)
	}
	if summary.CleanupCapacityGB == nil || *summary.CleanupCapacityGB != 500 || store.cleanupCapacityID != "personal" {
		t.Fatalf("summary=%+v storedID=%s", summary, store.cleanupCapacityID)
	}
	if _, err := service.SetPersonalCleanupCapacity(context.Background(), "user-2", &value); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("other user: want ErrAccountNotFound, got %v", err)
	}
	small := 100
	if _, err := service.SetPersonalCleanupCapacity(context.Background(), "user-1", &small); !errors.Is(err, ErrCleanupCapacityInvalid) {
		t.Fatalf("small capacity: want ErrCleanupCapacityInvalid, got %v", err)
	}
}

func TestAccountSummaryIncludesTransferUsage(t *testing.T) {
	store := cleanupFixtureStore()
	service := newServiceWithDependencies(store, fakeCredentialCipher{})
	var gotAccount, gotParent string
	service.SetTransferUsageReader(func(_ context.Context, accountID, targetParentID string) (int64, error) {
		gotAccount, gotParent = accountID, targetParentID
		return 123456, nil
	})
	summary, err := service.Get(context.Background(), "shared")
	if err != nil {
		t.Fatal(err)
	}
	if summary.TransferUsageBytes == nil || *summary.TransferUsageBytes != 123456 || gotAccount != "shared" || gotParent != "900" {
		t.Fatalf("usage=%v account=%s parent=%s", summary.TransferUsageBytes, gotAccount, gotParent)
	}

	service.SetTransferUsageReader(func(context.Context, string, string) (int64, error) { return 0, errors.New("db down") })
	summary, err = service.Get(context.Background(), "shared")
	if err != nil || summary.TransferUsageBytes != nil {
		t.Fatalf("usage error must leave field empty: summary=%+v err=%v", summary, err)
	}
}

func TestLoadCleanupCredentialRequiresActivePlayback(t *testing.T) {
	store := cleanupFixtureStore()
	service := newServiceWithDependencies(store, fakeCredentialCipher{})

	account, err := service.LoadCleanupCredential(context.Background(), "shared")
	if err != nil {
		t.Fatalf("LoadCleanupCredential error: %v", err)
	}
	if account.TargetParentID != "900" || account.Credential.AccountID != "shared" || account.runtimeRef.accountID != "shared" {
		t.Fatalf("unexpected credential: %+v", account)
	}

	store.accounts["shared"].Status = models.P115AccountStatusCoolingDown
	if _, err := service.LoadCleanupCredential(context.Background(), "shared"); !errors.Is(err, ErrAccountUnavailable) {
		t.Fatalf("cooling account: want ErrAccountUnavailable, got %v", err)
	}
	if _, err := service.LoadCleanupCredential(context.Background(), "source"); !errors.Is(err, ErrAccountUnavailable) {
		t.Fatalf("source account: want ErrAccountUnavailable, got %v", err)
	}
}

func TestPlaybackAccountBusyReadsLeaseOccupancy(t *testing.T) {
	now := time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC)
	store := cleanupFixtureStore()
	service := newServiceWithDependencies(store, fakeCredentialCipher{})
	service.now = func() time.Time { return now }
	deriver, err := p115quota.NewKeyDeriver("fixture-root-key")
	if err != nil {
		t.Fatal(err)
	}
	leases := p115quota.NewMemoryLeaseStore()
	service.leases = leases
	service.keyDeriver = deriver
	account := ActiveAccountCredential{ProviderUserID: "100"}

	busy, err := service.PlaybackAccountBusy(context.Background(), account)
	if err != nil || busy {
		t.Fatalf("idle account: busy=%v err=%v", busy, err)
	}
	key, _ := deriver.PlaybackAccountKey("100")
	if _, err := leases.Reserve(context.Background(), p115quota.ReserveRequest{
		PlaybackAccountKey: key, UserID: "user-1",
		SessionFingerprint:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		MaxConcurrentStreams: 3,
	}, now); err != nil {
		t.Fatal(err)
	}
	busy, err = service.PlaybackAccountBusy(context.Background(), account)
	if err != nil || !busy {
		t.Fatalf("reserved account: busy=%v err=%v", busy, err)
	}

	account.runtimeRef.ownerUserID = "user-1"
	if busy, err = service.PlaybackAccountBusy(context.Background(), account); err != nil || !busy {
		t.Fatalf("ordinary account: busy=%v err=%v", busy, err)
	}
	store.personalPolicy.seat.HostUserID = "user-1"
	if busy, err = service.PlaybackAccountBusy(context.Background(), account); err != nil || !busy {
		t.Fatalf("shared reservations must block cleanup: busy=%v err=%v", busy, err)
	}
	if _, err := leases.Advance(context.Background(), "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", p115quota.LeaseStateActive, now); err != nil {
		t.Fatal(err)
	}
	if busy, err = service.PlaybackAccountBusy(context.Background(), account); err != nil || busy {
		t.Fatalf("team account: busy=%v err=%v", busy, err)
	}
	service.leases = p115quota.UnavailableLeaseStore{}
	if _, err := service.PlaybackAccountBusy(context.Background(), account); !errors.Is(err, ErrPlaybackUsageUnavailable) {
		t.Fatalf("redis down: want ErrPlaybackUsageUnavailable, got %v", err)
	}
}
