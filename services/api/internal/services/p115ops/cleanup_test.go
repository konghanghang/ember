package p115ops

import (
	"context"
	"errors"
	"slices"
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

func (f *fakeCleanupProvider) DeleteFile(ctx context.Context, _ p115integration.Credential, fileID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.deleteErr[fileID]; err != nil {
		return err
	}
	f.deleted = append(f.deleted, fileID)
	return nil
}

type fakeCleanupStore struct {
	expireDelete   bool
	recheck        func(CleanupAccountRef, CleanupCandidate, time.Time) (bool, error)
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

func TestCleanupMarksStaleRecordWhenDirectoryHoldsDifferentFileID(t *testing.T) {
	a, b := candidate("a", 40), candidate("b", 40)
	service, _, provider, store := newCleanupFixture(200, 250, a, b)
	// 目录里同内容的唯一文件 ID 已不是记录里的 ID：记录对应的文件已不存在
	provider.files["sha-a"] = []p115integration.File{{ID: "newer-file", ParentID: "900", Size: a.Size}}
	service.Run(context.Background())

	for _, id := range provider.deleted {
		if id == "newer-file" || id == "f-a" {
			t.Fatalf("stale record must not delete any file, deleted=%v", provider.deleted)
		}
	}
	if len(store.cleaned) < 1 || store.cleaned[0] != "a" {
		t.Fatalf("stale record must be marked cleaned first: %v", store.cleaned)
	}
	if len(provider.deleted) != 1 || provider.deleted[0] != "f-b" {
		t.Fatalf("freed size counts, next candidate still needed: %v", provider.deleted)
	}
}

func TestCleanupChecksBusyImmediatelyBeforeEachDelete(t *testing.T) {
	service, accounts, provider, _ := newCleanupFixture(200, 300, candidate("a", 40), candidate("b", 40), candidate("c", 40))
	service.Run(context.Background())
	// 1 次账号入口检查 + 每个实际删除前 1 次检查
	if len(provider.deleted) != 3 || accounts.busyCalls != 1+len(provider.deleted) {
		t.Fatalf("busy must be rechecked before every delete: deleted=%v busyCalls=%d", provider.deleted, accounts.busyCalls)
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

// addSecondAccount 追加一个同样超限的账号，用于判断故障是否扩散到后续账号。
func addSecondAccount(accounts *fakeCleanupAccounts, provider *fakeCleanupProvider, store *fakeCleanupStore) {
	store.accounts = append(store.accounts, CleanupAccountRef{AccountID: "pb2", CapacityGB: 200})
	accounts.creds["pb2"] = playbackCred("pb2")
	store.usage["pb2"] = 300 * gib
	z := candidate("z", 200)
	store.candidates["pb2"] = []CleanupCandidate{z}
	provider.files["sha-z"] = targetFile(z)
}

func TestCleanupStopsRunAndReportsHealthOnRateLimit(t *testing.T) {
	for _, err := range []error{p115integration.ErrProviderRateLimited, p115integration.ErrProviderRiskControl} {
		service, accounts, provider, store := newCleanupFixture(200, 300, candidate("a", 40), candidate("b", 40))
		provider.deleteErr = map[string]error{"f-a": err}
		addSecondAccount(accounts, provider, store)

		service.Run(context.Background())
		if len(provider.deleted) != 0 {
			t.Fatalf("%v must stop the whole run: %v", err, provider.deleted)
		}
		if len(accounts.reported) != 1 {
			t.Fatalf("%v must be reported to runtime health: %v", err, accounts.reported)
		}
	}
}

func TestCleanupAccountFailureOnlyStopsThatAccount(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want []p115account.RuntimeHealthOutcome
	}{
		{p115integration.ErrCredentialRejected, []p115account.RuntimeHealthOutcome{p115account.RuntimeHealthCredentialRejected}},
		{p115integration.ErrProviderUnavailable, nil},
	} {
		service, accounts, provider, store := newCleanupFixture(200, 300, candidate("a", 40), candidate("b", 40))
		provider.deleteErr = map[string]error{"f-a": tc.err}
		addSecondAccount(accounts, provider, store)

		service.Run(context.Background())
		if !slices.Equal(provider.deleted, []string{"f-z"}) || !slices.Equal(store.cleaned, []string{"z"}) {
			t.Fatalf("%v must stop only the failing account: deleted=%v cleaned=%v", tc.err, provider.deleted, store.cleaned)
		}
		if !slices.Equal(accounts.reported, tc.want) {
			t.Fatalf("%v reported=%v want=%v", tc.err, accounts.reported, tc.want)
		}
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
		scope   cleanupStopScope
		outcome p115account.RuntimeHealthOutcome
	}{
		{p115integration.ErrProviderRateLimited, stopRun, p115account.RuntimeHealthProviderRateLimited},
		{p115integration.ErrProviderRiskControl, stopRun, p115account.RuntimeHealthProviderRiskControl},
		{context.DeadlineExceeded, stopRun, ""},
		{context.Canceled, stopRun, ""},
		{p115integration.ErrCredentialRejected, stopAccount, p115account.RuntimeHealthCredentialRejected},
		{p115integration.ErrProviderUnavailable, stopAccount, ""},
		{p115integration.ErrProviderRejected, skipItem, ""},
		{errors.New("other"), skipItem, ""},
	}
	for _, tc := range cases {
		scope, outcome := classifyCleanupProviderError(tc.err)
		if scope != tc.scope || outcome != tc.outcome {
			t.Errorf("%v: scope=%v outcome=%q", tc.err, scope, outcome)
		}
	}
}

func (f *fakeCleanupStore) Finalize(ctx context.Context, ref CleanupAccountRef, c CleanupCandidate, at time.Time, remove func(context.Context) error) (bool, error) {
	if f.recheck != nil {
		if ok, err := f.recheck(ref, c, at.Add(-cleanupRecentAccessGuard)); !ok || err != nil {
			return ok, err
		}
	}
	if remove != nil {
		if f.expireDelete && ref.AccountID == "pb" {
			expired, cancel := context.WithTimeout(ctx, 0)
			defer cancel()
			ctx = expired
		}
		if err := remove(ctx); err != nil {
			return false, err
		}
	}
	f.cleaned = append(f.cleaned, c.TaskID)
	return true, nil
}

func TestCleanupRechecksRecentAccessAfterProviderLookup(t *testing.T) {
	for _, err := range []error{nil, errors.New("read failed")} {
		service, _, provider, store := newCleanupFixture(200, 230, candidate("a", 40))
		called := false
		store.recheck = func(ref CleanupAccountRef, c CleanupCandidate, before time.Time) (bool, error) {
			if len(provider.searched) != 1 || ref.AccountID != "pb" || ref.CapacityGB != 200 || c.TaskID != "a" || !before.Equal(cleanupNow.Add(-24*time.Hour)) {
				t.Fatal("wrong final cleanup check")
			}
			called = true
			return false, err
		}
		service.Run(context.Background())
		if !called || len(provider.deleted) > 0 || len(store.cleaned) > 0 {
			t.Fatalf("stale candidate must remain untouched: called=%v deleted=%v cleaned=%v", called, provider.deleted, store.cleaned)
		}
	}
}

func TestCleanupRefusesProviderMatchOutsideTargetParent(t *testing.T) {
	c := candidate("a", 40)
	service, _, provider, store := newCleanupFixture(200, 230, c)
	provider.files[c.SHA1][0].ParentID = "other"
	service.Run(context.Background())
	if len(provider.deleted) != 0 || len(store.cleaned) != 0 {
		t.Fatalf("different parent: deleted=%v cleaned=%v", provider.deleted, store.cleaned)
	}
}

func TestCleanupDeleteDeadlineOnlyStopsCurrentAccount(t *testing.T) {
	service, accounts, provider, store := newCleanupFixture(200, 300, candidate("a", 40), candidate("b", 40))
	addSecondAccount(accounts, provider, store)
	store.expireDelete = true
	service.Run(context.Background())
	if !slices.Equal(provider.deleted, []string{"f-z"}) || !slices.Equal(store.cleaned, []string{"z"}) || len(accounts.reported) > 0 {
		t.Fatalf("internal deadline: deleted=%v cleaned=%v reported=%v", provider.deleted, store.cleaned, accounts.reported)
	}
}

func TestCleanupCanceledWhileFinalizingStopsWholeRun(t *testing.T) {
	service, accounts, provider, store := newCleanupFixture(200, 300, candidate("a", 40))
	addSecondAccount(accounts, provider, store)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store.recheck = func(CleanupAccountRef, CleanupCandidate, time.Time) (bool, error) { cancel(); return false, ctx.Err() }
	service.Run(ctx)
	if len(provider.searched) != 1 || len(provider.deleted) > 0 || len(store.cleaned) > 0 || len(accounts.reported) > 0 {
		t.Fatalf("cancelled: searched=%d deleted=%v cleaned=%v", len(provider.searched), provider.deleted, store.cleaned)
	}
}
