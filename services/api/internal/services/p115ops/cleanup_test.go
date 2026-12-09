package p115ops

import (
	"context"
	"errors"
	"testing"
	"time"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

const gib = int64(1) << 30

type fakeCleanupAccounts struct {
	creds     map[string]p115account.ActiveAccountCredential
	loadErr   map[string]error
	busy      map[string][]bool // 每次调用依次返回；耗尽后返回 false
	busyErr   error
	reported  []p115account.RuntimeHealthOutcome
	busyCalls int
}

func (f *fakeCleanupAccounts) LoadCleanupCredential(_ context.Context, id string) (p115account.ActiveAccountCredential, error) {
	if err := f.loadErr[id]; err != nil {
		return p115account.ActiveAccountCredential{}, err
	}
	return f.creds[id], nil
}

func (f *fakeCleanupAccounts) PlaybackAccountBusy(_ context.Context, account p115account.ActiveAccountCredential) (bool, error) {
	f.busyCalls++
	if f.busyErr != nil {
		return false, f.busyErr
	}
	queue := f.busy[account.Credential.AccountID]
	if len(queue) == 0 {
		return false, nil
	}
	f.busy[account.Credential.AccountID] = queue[1:]
	return queue[0], nil
}

func (f *fakeCleanupAccounts) ReportRuntimeHealth(_ context.Context, _ p115account.ActiveAccountCredential, outcome p115account.RuntimeHealthOutcome) error {
	f.reported = append(f.reported, outcome)
	return nil
}

type fakeCleanupProvider struct {
	files     map[string][]p115integration.File // key: sha1
	searchErr map[string]error
	deleteErr map[string]error
	searched  []p115integration.FileQuery
	deleted   []string
}

func (f *fakeCleanupProvider) SearchBySHA1(_ context.Context, _ p115integration.Credential, query p115integration.FileQuery) ([]p115integration.File, error) {
	f.searched = append(f.searched, query)
	if err := f.searchErr[query.SHA1]; err != nil {
		return nil, err
	}
	return f.files[query.SHA1], nil
}

func (f *fakeCleanupProvider) DeleteFile(_ context.Context, _ p115integration.Credential, fileID string) error {
	if err := f.deleteErr[fileID]; err != nil {
		return err
	}
	f.deleted = append(f.deleted, fileID)
	return nil
}

type fakeCleanupStore struct {
	accounts       []CleanupAccountRef
	usage          map[string]int64
	candidates     map[string][]CleanupCandidate
	accessedBefore time.Time
	cleaned        []string
	results        map[string]int
}

func (f *fakeCleanupStore) ListCleanupAccounts(context.Context) ([]CleanupAccountRef, error) {
	return f.accounts, nil
}

func (f *fakeCleanupStore) TransferUsage(_ context.Context, accountID, _ string) (int64, error) {
	return f.usage[accountID], nil
}

func (f *fakeCleanupStore) Candidates(_ context.Context, accountID, _ string, accessedBefore time.Time, _ int) ([]CleanupCandidate, error) {
	f.accessedBefore = accessedBefore
	return f.candidates[accountID], nil
}

func (f *fakeCleanupStore) MarkCleaned(_ context.Context, taskID string, _ time.Time) error {
	f.cleaned = append(f.cleaned, taskID)
	return nil
}

func (f *fakeCleanupStore) RecordResult(_ context.Context, accountID string, _ time.Time, deleted int) error {
	if f.results == nil {
		f.results = map[string]int{}
	}
	f.results[accountID] = deleted
	return nil
}

var cleanupNow = time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)

func playbackCred(id string) p115account.ActiveAccountCredential {
	return p115account.ActiveAccountCredential{
		ProviderUserID: "uid-" + id, TargetParentID: "900",
		Credential: p115integration.Credential{AccountID: id},
	}
}

func candidate(id string, sizeGiB int64) CleanupCandidate {
	return CleanupCandidate{TaskID: id, SHA1: "sha-" + id, Size: sizeGiB * gib, TargetFileID: "f-" + id, TargetParentID: "900"}
}

func targetFile(c CleanupCandidate) []p115integration.File {
	return []p115integration.File{{ID: c.TargetFileID, ParentID: "900", Size: c.Size}}
}

func newCleanupFixture(capacityGiB int, usageGiB int64, candidates ...CleanupCandidate) (*CleanupService, *fakeCleanupAccounts, *fakeCleanupProvider, *fakeCleanupStore) {
	accounts := &fakeCleanupAccounts{creds: map[string]p115account.ActiveAccountCredential{"pb": playbackCred("pb")}, busy: map[string][]bool{}}
	provider := &fakeCleanupProvider{files: map[string][]p115integration.File{}}
	for _, c := range candidates {
		provider.files[c.SHA1] = targetFile(c)
	}
	store := &fakeCleanupStore{
		accounts:   []CleanupAccountRef{{AccountID: "pb", CapacityGB: capacityGiB}},
		usage:      map[string]int64{"pb": usageGiB * gib},
		candidates: map[string][]CleanupCandidate{"pb": candidates},
	}
	service := &CleanupService{accounts: accounts, provider: provider, store: store, now: func() time.Time { return cleanupNow }}
	return service, accounts, provider, store
}

func TestCleanupSkipsAccountUnderCapacity(t *testing.T) {
	service, _, provider, store := newCleanupFixture(200, 150, candidate("a", 50))
	service.Run(context.Background())
	if len(provider.deleted) != 0 || len(store.cleaned) != 0 {
		t.Fatalf("must not delete under capacity: deleted=%v", provider.deleted)
	}
	if deleted, ok := store.results["pb"]; !ok || deleted != 0 {
		t.Fatalf("result must be recorded with 0 deletions: %v", store.results)
	}
}

func TestCleanupDeletesOldestUntilUnderCapacity(t *testing.T) {
	service, _, provider, store := newCleanupFixture(200, 260, candidate("a", 30), candidate("b", 40), candidate("c", 50))
	service.Run(context.Background())

	if len(provider.deleted) != 2 || provider.deleted[0] != "f-a" || provider.deleted[1] != "f-b" {
		t.Fatalf("want oldest two deleted, got %v", provider.deleted)
	}
	if len(store.cleaned) != 2 || store.results["pb"] != 2 {
		t.Fatalf("cleaned=%v results=%v", store.cleaned, store.results)
	}
	if !store.accessedBefore.Equal(cleanupNow.Add(-24 * time.Hour)) {
		t.Fatalf("candidates must exclude last 24h, got cutoff %v", store.accessedBefore)
	}
	if q := provider.searched[0]; q.ParentID != "900" || q.SHA1 != "sha-a" || q.Size != 30*gib {
		t.Fatalf("live verification must search target parent by sha1/size: %+v", q)
	}
}

func TestCleanupMarksMissingFileWithoutDeleting(t *testing.T) {
	service, _, provider, store := newCleanupFixture(200, 230, candidate("a", 40))
	provider.files["sha-a"] = nil
	service.Run(context.Background())
	if len(provider.deleted) != 0 || len(store.cleaned) != 1 || store.cleaned[0] != "a" {
		t.Fatalf("missing file must be marked cleaned without delete: deleted=%v cleaned=%v", provider.deleted, store.cleaned)
	}
	if store.results["pb"] != 0 {
		t.Fatalf("missing file is not counted as deletion: %v", store.results)
	}
}

func TestCleanupSkipsFileIDMismatch(t *testing.T) {
	a, b := candidate("a", 40), candidate("b", 40)
	service, _, provider, store := newCleanupFixture(200, 250, a, b)
	provider.files["sha-a"] = []p115integration.File{{ID: "other-file", ParentID: "900", Size: a.Size}}
	service.Run(context.Background())
	if len(provider.deleted) != 1 || provider.deleted[0] != "f-b" {
		t.Fatalf("mismatched file must be skipped, next candidate deleted: %v", provider.deleted)
	}
	for _, id := range store.cleaned {
		if id == "a" {
			t.Fatal("mismatched candidate must not be marked cleaned")
		}
	}
}

func TestCleanupSkipsCandidateFromOtherDirectory(t *testing.T) {
	stale := candidate("a", 40)
	stale.TargetParentID = "old-dir"
	service, _, provider, _ := newCleanupFixture(200, 250, stale, candidate("b", 60))
	service.Run(context.Background())
	if len(provider.deleted) != 1 || provider.deleted[0] != "f-b" {
		t.Fatalf("candidate outside current directory must be skipped: %v", provider.deleted)
	}
}

func TestCleanupAbortsWholeRunWhenRedisUnavailable(t *testing.T) {
	service, accounts, provider, store := newCleanupFixture(200, 300, candidate("a", 200))
	accounts.busyErr = p115account.ErrPlaybackUsageUnavailable
	service.Run(context.Background())
	if len(provider.deleted) != 0 || len(provider.searched) != 0 || len(store.results) != 0 {
		t.Fatalf("redis unavailable must skip the round: deleted=%v results=%v", provider.deleted, store.results)
	}
}

func TestCleanupSkipsBusyAccountAndStopsWhenPlaybackStarts(t *testing.T) {
	service, accounts, provider, _ := newCleanupFixture(200, 300, candidate("a", 40), candidate("b", 40))
	accounts.busy["pb"] = []bool{true}
	service.Run(context.Background())
	if len(provider.deleted) != 0 {
		t.Fatalf("busy account must be skipped: %v", provider.deleted)
	}

	service, accounts, provider, _ = newCleanupFixture(200, 300, candidate("a", 40), candidate("b", 40))
	accounts.busy["pb"] = []bool{false, false, true}
	service.Run(context.Background())
	if len(provider.deleted) != 1 || provider.deleted[0] != "f-a" {
		t.Fatalf("playback starting mid-run must stop the account: %v", provider.deleted)
	}
}

func TestCleanupStopsRunAndReportsHealthOnRateLimit(t *testing.T) {
	service, accounts, provider, store := newCleanupFixture(200, 300, candidate("a", 40), candidate("b", 40))
	provider.deleteErr = map[string]error{"f-a": p115integration.ErrProviderRateLimited}
	store.accounts = append(store.accounts, CleanupAccountRef{AccountID: "pb2", CapacityGB: 200})
	accounts.creds["pb2"] = playbackCred("pb2")
	store.usage["pb2"] = 300 * gib
	store.candidates["pb2"] = []CleanupCandidate{candidate("z", 200)}
	provider.files["sha-z"] = targetFile(candidate("z", 200))

	service.Run(context.Background())
	if len(provider.deleted) != 0 {
		t.Fatalf("rate limit must stop the whole run: %v", provider.deleted)
	}
	if len(accounts.reported) != 1 || accounts.reported[0] != p115account.RuntimeHealthProviderRateLimited {
		t.Fatalf("rate limit must be reported to runtime health: %v", accounts.reported)
	}
}

func TestCleanupSkipsItemOnProviderRejection(t *testing.T) {
	service, accounts, provider, _ := newCleanupFixture(200, 250, candidate("a", 40), candidate("b", 40))
	provider.deleteErr = map[string]error{"f-a": p115integration.ErrProviderRejected}
	service.Run(context.Background())
	if len(provider.deleted) != 1 || provider.deleted[0] != "f-b" || len(accounts.reported) != 0 {
		t.Fatalf("rejection must skip only that item: deleted=%v reported=%v", provider.deleted, accounts.reported)
	}
}

func TestCleanupSkipsUnavailableAccount(t *testing.T) {
	service, accounts, provider, store := newCleanupFixture(200, 300, candidate("a", 200))
	accounts.loadErr = map[string]error{"pb": p115account.ErrAccountUnavailable}
	service.Run(context.Background())
	if len(provider.deleted) != 0 || len(store.results) != 0 {
		t.Fatalf("unavailable account must be skipped: %v", provider.deleted)
	}
}

func TestClassifyCleanupProviderError(t *testing.T) {
	cases := []struct {
		err     error
		stop    bool
		outcome p115account.RuntimeHealthOutcome
	}{
		{p115integration.ErrCredentialRejected, true, p115account.RuntimeHealthCredentialRejected},
		{p115integration.ErrProviderRateLimited, true, p115account.RuntimeHealthProviderRateLimited},
		{p115integration.ErrProviderRiskControl, true, p115account.RuntimeHealthProviderRiskControl},
		{p115integration.ErrProviderUnavailable, true, p115account.RuntimeHealthProviderUnavailable},
		{context.DeadlineExceeded, true, ""},
		{p115integration.ErrProviderRejected, false, ""},
		{errors.New("other"), false, ""},
	}
	for _, tc := range cases {
		stop, outcome := classifyCleanupProviderError(tc.err)
		if stop != tc.stop || outcome != tc.outcome {
			t.Errorf("%v: stop=%v outcome=%q", tc.err, stop, outcome)
		}
	}
}
