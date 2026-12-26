package directplay

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/p115quota"
)

type fakeRoutedAccountRuntime struct {
	fakeAccountLoader
	route        p115account.PlaybackRoute
	routeErr     error
	revalidate   func() error
	acquireErr   error
	acquireCalls int
	sourceLoads  int
}

// LoadActiveCredentialByRole counts source loads because the real loader may
// hand out the global source account's single half-open probe.
func (runtime *fakeRoutedAccountRuntime) LoadActiveCredentialByRole(ctx context.Context, role models.P115AccountRole) (p115account.ActiveAccountCredential, error) {
	if role == models.P115AccountRoleSource {
		runtime.sourceLoads++
	}
	return runtime.fakeAccountLoader.LoadActiveCredentialByRole(ctx, role)
}

func (runtime *fakeRoutedAccountRuntime) ResolvePlaybackRoute(_ context.Context, userID string, _ time.Time) (p115account.PlaybackRoute, error) {
	if runtime.routeErr != nil {
		return runtime.route, runtime.routeErr
	}
	route := runtime.route
	if route.AccountID == "" {
		route = routedPlaybackFixture()
	}
	if route.PlaybackMode == models.P115PlaybackModePersonal {
		route.OwnerUserID = userID
	}
	return route, nil
}

func TestSeatRouteLookupDistinguishesStorageAndAccountFailures(t *testing.T) {
	for _, tc := range []struct{ source, want error }{
		{errors.New("lookup failed"), ErrStoreUnavailable},
		{context.Canceled, context.Canceled},
		{context.DeadlineExceeded, context.DeadlineExceeded},
		{p115account.ErrAccountUnavailable, ErrSeatUnavailable},
		{p115account.ErrAccountCoolingDown, ErrSeatUnavailable},
	} {
		accounts := &fakeRoutedAccountRuntime{route: p115account.PlaybackRoute{SeatRole: "passenger", PlaybackMode: models.P115PlaybackModeSystem}, routeErr: tc.source}
		service := newRoutedDirectPlayForTest(t, accounts, newFakeProvider(), p115quota.NewMemoryLeaseStore())
		candidate, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "seat-lookup"))
		if !errors.Is(err, tc.want) || candidate.URL != "" || accounts.acquireCalls != 0 {
			t.Errorf("lookup %v: got %v, want %v without credential acquisition or redirect", tc.source, err, tc.want)
		}
	}
}

func TestRoutedResolveMediaPathKeepsKnownPolicyDiagnosticsWhenAccountIsMissing(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{
		route: p115account.PlaybackRoute{
			PlaybackMode: models.P115PlaybackModePersonal, SimultaneousStreamLimit: 3,
			TransferHourlyLimit: 5, TransferDailyLimit: 10,
		},
		routeErr: p115account.ErrPersonalAccountMissing,
	}
	service := newRoutedDirectPlayForTest(t, accounts, newFakeProvider(), p115quota.NewMemoryLeaseStore())

	candidate, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-missing"))
	if !errors.Is(err, ErrPersonalAccountMissing) {
		t.Fatalf("ResolveMediaPath() error = %v", err)
	}
	if !candidate.Routing.Routed || candidate.Routing.PlaybackMode != models.P115PlaybackModePersonal ||
		candidate.Routing.PlaybackAccountOwner != "current_user" || candidate.Routing.AccountLimitsAvailable {
		t.Fatalf("missing account routing diagnostics = %+v", candidate.Routing)
	}
}

func (runtime *fakeRoutedAccountRuntime) AcquirePlaybackRoute(_ context.Context, route p115account.PlaybackRoute) (p115account.ActiveAccountCredential, error) {
	runtime.acquireCalls++
	if runtime.acquireErr != nil {
		return p115account.ActiveAccountCredential{}, runtime.acquireErr
	}
	return p115account.ActiveAccountCredential{
		Role: models.P115AccountRolePlayback, ProviderUserID: route.ProviderUserID, TargetParentID: route.TargetParentID,
		DownloadCacheVersion: route.ConfigVersion,
		Credential:           p115integration.Credential{AccountID: route.AccountID, Cookie: "playback-cookie", AppType: "web", UserAgent: "fixture-agent"},
	}, nil
}

func routedPlaybackFixture() p115account.PlaybackRoute {
	return p115account.PlaybackRoute{
		PlaybackMode: models.P115PlaybackModePersonal, AccountID: "personal-account", OwnerUserID: "user-1",
		ProviderUserID: "100", TargetParentID: "200000002", TargetParentPath: "/Playback",
		ConfiguredMaxConcurrentStreams: 2, EffectiveMaxConcurrentStreams: 2, SimultaneousStreamLimit: 3,
		TransferHourlyLimit: 5, TransferDailyLimit: 10, Status: models.P115AccountStatusActive,
		ConfigVersion: 1,
	}
}

// routedMediaPathRequest models a client with explicit intent; probe tests
// must clear or deny CanCreateTransfer to exercise the safe default.
func routedMediaPathRequest(method, sessionID string) MediaPathResolveRequest {
	return MediaPathResolveRequest{
		Path: "/mnt/cloudNAS/115lifetime/Media/fixture.mkv", ClientUserAgent: "Infuse-Fixture",
		Method: method, UserID: "user-1", MappingID: "mapping-1", DeviceID: "device-1", PlaySessionID: sessionID,
		AuthorizeTransfer: func() TransferAuthorization { return TransferAuthorization{Allowed: true} },
	}
}

func newRoutedDirectPlayForTest(t *testing.T, accounts *fakeRoutedAccountRuntime, provider *fakeProvider, leases p115quota.LeaseStore) *Service {
	t.Helper()
	deriver, err := p115quota.NewKeyDeriver("fixture-root-key")
	if err != nil {
		t.Fatalf("NewKeyDeriver() error = %v", err)
	}
	service, err := newRoutedServiceWithDependencies(accounts, accounts, provider, &fakeTaskStore{}, &fakeTaskLocker{}, leases, deriver, "server-1", time.UTC)
	if err != nil {
		t.Fatalf("newRoutedServiceWithDependencies() error = %v", err)
	}
	service.now = func() time.Time { return time.Date(2026, 9, 4, 0, 0, 0, 0, time.UTC) }
	return service
}

func TestRoutedResolveMediaPathCreatesOneReservationAndReusesIt(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{provider.targetFile}, {provider.targetFile}}
	leases := p115quota.NewMemoryLeaseStore()
	service := newRoutedDirectPlayForTest(t, accounts, provider, leases)
	request := routedMediaPathRequest("GET", "session-1")

	if _, err := service.ResolveMediaPath(context.Background(), request); err != nil {
		t.Fatalf("ResolveMediaPath(first) error = %v", err)
	}
	if _, err := service.ResolveMediaPath(context.Background(), request); err != nil {
		t.Fatalf("ResolveMediaPath(duplicate) error = %v", err)
	}
	accountKey, _ := service.keyDeriver.PlaybackAccountKey("100")
	usage, err := leases.AccountUsage(context.Background(), accountKey, service.now())
	if err != nil || usage.ReservedStreams != 1 || usage.OccupiedStreams != 1 {
		t.Fatalf("usage = %+v, %v", usage, err)
	}
}

func TestRoutedResolveMediaPathEnforcesAccountLimitAndReleasesFailedCandidate(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	accounts.route = routedPlaybackFixture()
	accounts.route.EffectiveMaxConcurrentStreams = 1
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{provider.targetFile}}
	leases := p115quota.NewMemoryLeaseStore()
	service := newRoutedDirectPlayForTest(t, accounts, provider, leases)

	if _, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-1")); err != nil {
		t.Fatalf("ResolveMediaPath(first) error = %v", err)
	}
	second := routedMediaPathRequest("GET", "session-2")
	second.DeviceID = "device-2"
	limited, err := service.ResolveMediaPath(context.Background(), second)
	if !errors.Is(err, ErrAccountConcurrencyExceeded) {
		t.Fatalf("ResolveMediaPath(limit) error = %v", err)
	}
	if !limited.Routing.LeaseUsageAvailable || limited.Routing.AccountUsage.OccupiedStreams != 1 ||
		limited.Routing.UserUsage.OccupiedStreams != 1 {
		t.Fatalf("ResolveMediaPath(limit) routing = %+v", limited.Routing)
	}

	failedAccounts := &fakeRoutedAccountRuntime{acquireErr: p115account.ErrRuntimeStateChanged}
	failedLeases := p115quota.NewMemoryLeaseStore()
	failedService := newRoutedDirectPlayForTest(t, failedAccounts, newFakeProvider(), failedLeases)
	if _, err := failedService.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-3")); !errors.Is(err, ErrAccountUnavailable) {
		t.Fatalf("ResolveMediaPath(stale account) error = %v", err)
	}
	accountKey, _ := failedService.keyDeriver.PlaybackAccountKey("100")
	usage, err := failedLeases.AccountUsage(context.Background(), accountKey, failedService.now())
	if err != nil || usage.OccupiedStreams != 0 {
		t.Fatalf("failed reservation usage = %+v, %v", usage, err)
	}
}

// TestRoutedSourceResolutionFailureIsRequestScoped keeps a bad source path from
// changing account health or retaining admission, then exercises a healthy path.
func TestRoutedSourceResolutionFailureIsRequestScoped(t *testing.T) {
	tests := []struct {
		name       string
		resolveErr error
		mutateFile func(*p115integration.File)
	}{
		{name: "path rejected", resolveErr: p115integration.ErrProviderRejected},
		{name: "path response invalid", resolveErr: p115integration.ErrProviderProtocol},
		{name: "path missing", resolveErr: p115integration.ErrSourceFileNotFound},
		{name: "file ambiguous", resolveErr: p115integration.ErrSourceFileAmbiguous},
		{name: "directory too large", resolveErr: p115integration.ErrSourceDirectoryTooLarge},
		{name: "file size invalid", mutateFile: func(file *p115integration.File) { file.Size = 0 }},
		{name: "file hash invalid", mutateFile: func(file *p115integration.File) { file.SHA1 = "invalid" }},
		{name: "file is directory", mutateFile: func(file *p115integration.File) { file.IsDirectory = true }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			health := &fakeAccountHealthReporter{}
			accounts := &fakeRoutedAccountRuntime{fakeAccountLoader: fakeAccountLoader{health: health}}
			provider := newFakeProvider()
			healthyFile := provider.sourceFile
			provider.resolveErr = test.resolveErr
			if test.mutateFile != nil {
				test.mutateFile(&provider.sourceFile)
			}
			leases := p115quota.NewMemoryLeaseStore()
			service := newRoutedDirectPlayForTest(t, accounts, provider, leases)
			request := routedMediaPathRequest("GET", "failed-path-session")

			candidate, err := service.ResolveMediaPath(context.Background(), request)
			if !errors.Is(err, ErrProviderProtocol) || candidate.URL != "" {
				t.Fatalf("ResolveMediaPath(bad path) error=%v returnedCandidate=%t", err, candidate.URL != "")
			}
			if failure := InspectFailure(err); failure.ProviderOperation != "resolve_source_path" {
				t.Fatalf("source failure context = %+v", failure)
			}
			timingFields := strings.Join(candidate.Timing.LogFields(), " ")
			if !strings.Contains(timingFields, "sourceResolveCalls=1") {
				t.Fatalf("source failure lost stage timing: %s", timingFields)
			}
			if len(health.events) != 0 {
				t.Fatalf("source path failure changed account health: %+v", health.events)
			}
			if len(provider.calls) != 1 || provider.calls[0] != "resolve_source" {
				t.Fatalf("source path failure reached later Provider stages: %v", provider.calls)
			}
			accountKey, _ := service.keyDeriver.PlaybackAccountKey("100")
			accountUsage, err := leases.AccountUsage(context.Background(), accountKey, service.now())
			if err != nil || accountUsage.OccupiedStreams != 0 {
				t.Fatalf("failed path retained account reservation: %+v, %v", accountUsage, err)
			}
			userUsage, err := leases.UserUsage(context.Background(), request.UserID, service.now())
			if err != nil || userUsage.OccupiedStreams != 0 {
				t.Fatalf("failed path retained user reservation: %+v, %v", userUsage, err)
			}

			provider.resolveErr = nil
			provider.sourceFile = healthyFile
			provider.searchResults = [][]p115integration.File{{provider.targetFile}}
			request.Path = "/mnt/cloudNAS/115lifetime/Other/fixture.mkv"
			request.PlaySessionID = "healthy-path-session"
			candidate, err = service.ResolveMediaPath(context.Background(), request)
			if err != nil || candidate.URL == "" || !candidate.Preexisting {
				t.Fatalf("ResolveMediaPath(healthy path) error=%v returnedCandidate=%t", err, candidate.URL != "")
			}
			if len(health.events) != 2 || health.events[0].outcome != p115account.RuntimeHealthSucceeded ||
				health.events[1].outcome != p115account.RuntimeHealthSucceeded {
				t.Fatalf("healthy path did not report both account successes: %+v", health.events)
			}
		})
	}
}

func TestRoutedResolveMediaPathHEADRequiresExistingLease(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	provider := newFakeProvider()
	service := newRoutedDirectPlayForTest(t, accounts, provider, p115quota.NewMemoryLeaseStore())

	if _, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("HEAD", "session-1")); !errors.Is(err, ErrHeadLeaseMissing) {
		t.Fatalf("ResolveMediaPath(HEAD) error = %v", err)
	}
	if accounts.acquireCalls != 0 || len(provider.calls) != 0 {
		t.Fatalf("HEAD without lease acquired=%d providerCalls=%v", accounts.acquireCalls, provider.calls)
	}
}

func TestRoutedResolveMediaPathHEADRetryAndPlayingUseExistingLease(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{provider.targetFile}, {provider.targetFile}}
	leases := p115quota.NewMemoryLeaseStore()
	service := newRoutedDirectPlayForTest(t, accounts, provider, leases)
	request := routedMediaPathRequest("GET", "session-head-retry")

	if _, err := service.ResolveMediaPath(context.Background(), request); err != nil {
		t.Fatalf("ResolveMediaPath(GET) error = %v", err)
	}
	head := request
	head.Method = "HEAD"
	if candidate, err := service.ResolveMediaPath(context.Background(), head); err != nil || candidate.URL == "" {
		t.Fatalf("ResolveMediaPath(HEAD) candidate=%t error=%v", candidate.URL != "", err)
	}
	event := PlaybackSessionEvent{UserID: request.UserID, MappingID: request.MappingID, DeviceID: request.DeviceID, PlaySessionID: request.PlaySessionID}
	if result, err := service.HandlePlaybackSessionEvent(context.Background(), event); err != nil || !result.Found || result.State != p115quota.LeaseStateActive {
		t.Fatalf("HandlePlaybackSessionEvent(existing) = %+v, %v", result, err)
	}
	missing := event
	missing.PlaySessionID = "missing-session"
	if result, err := service.HandlePlaybackSessionEvent(context.Background(), missing); err != nil || result.Found {
		t.Fatalf("HandlePlaybackSessionEvent(missing) = %+v, %v", result, err)
	}
}

func TestRoutedPlaybackEventsPromotePauseAndStopExistingLease(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{provider.targetFile}}
	leases := p115quota.NewMemoryLeaseStore()
	service := newRoutedDirectPlayForTest(t, accounts, provider, leases)
	request := routedMediaPathRequest("GET", "session-1")
	if _, err := service.ResolveMediaPath(context.Background(), request); err != nil {
		t.Fatalf("ResolveMediaPath() error = %v", err)
	}

	event := PlaybackSessionEvent{UserID: request.UserID, MappingID: request.MappingID, DeviceID: request.DeviceID, PlaySessionID: request.PlaySessionID}
	if result, err := service.HandlePlaybackSessionEvent(context.Background(), event); err != nil || !result.Found || result.State != p115quota.LeaseStateActive {
		t.Fatalf("HandlePlaybackSessionEvent(active) = %+v, %v", result, err)
	}
	event.IsProgress = true
	event.IsPaused = true
	if result, err := service.HandlePlaybackSessionEvent(context.Background(), event); err != nil || result.State != p115quota.LeaseStatePaused {
		t.Fatalf("HandlePlaybackSessionEvent(paused) = %+v, %v", result, err)
	}
	event.Stopped = true
	if result, err := service.HandlePlaybackSessionEvent(context.Background(), event); err != nil || !result.Found || result.Account.OccupiedStreams != 0 {
		t.Fatalf("HandlePlaybackSessionEvent(stopped) = %+v, %v", result, err)
	}
}

type failingLeaseStore struct {
	p115quota.Store
	err error
}

func (store failingLeaseStore) Reserve(context.Context, p115quota.ReserveRequest, time.Time) (p115quota.ReserveResult, error) {
	return p115quota.ReserveResult{}, store.err
}

func TestRoutedResolveMediaPathRedisFailureDoesNotAcquireProviderAccount(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	service := newRoutedDirectPlayForTest(t, accounts, newFakeProvider(), failingLeaseStore{
		Store: p115quota.NewMemoryLeaseStore(), err: p115quota.ErrRedisUnavailable,
	})
	_, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-1"))
	if !errors.Is(err, ErrRedisUnavailable) || accounts.acquireCalls != 0 {
		t.Fatalf("ResolveMediaPath() error=%v acquireCalls=%d", err, accounts.acquireCalls)
	}
}

func TestRoutedSessionIdentityDoesNotLeakIntoAccountKeys(t *testing.T) {
	deriver, err := p115quota.NewKeyDeriver("fixture-root-key")
	if err != nil {
		t.Fatal(err)
	}
	fingerprint, err := deriver.SessionFingerprint(p115quota.SessionIdentity{
		ServerID: "server-1", UserID: "user-1", MappingID: "mapping-1", DeviceID: "device-1", PlaySessionID: "session-secret",
	})
	if err != nil || strings.Contains(fingerprint, "session-secret") {
		t.Fatalf("fingerprint=%q error=%v", fingerprint, err)
	}
}

func TestRoutedTransferQuotaChargesOnlyVerifiedNewTargets(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	accounts.route = routedPlaybackFixture()
	accounts.route.TransferHourlyLimit = 1
	accounts.route.TransferDailyLimit = 10
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{}, {}, {}, {}}
	quotas := p115quota.NewMemoryLeaseStore()
	service := newRoutedDirectPlayForTest(t, accounts, provider, quotas)

	if _, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-1")); err != nil {
		t.Fatalf("ResolveMediaPath(first transfer) error = %v", err)
	}
	// A different media path still needs transfer quota; replaying the cached
	// first file must not spend another transfer allowance.
	other := routedMediaPathRequest("GET", "session-2")
	other.Path = "/mnt/cloudNAS/115lifetime/Media/other.mkv"
	limited, err := service.ResolveMediaPath(context.Background(), other)
	if !errors.Is(err, ErrTransferQuotaExceeded) {
		t.Fatalf("ResolveMediaPath(quota) error = %v", err)
	}
	if !limited.Routing.TransferChecked || !limited.Routing.TransferUsageAvailable ||
		limited.Routing.TransferUsage.HourlyUsed != 1 || limited.Routing.TransferUsage.DailyUsed != 1 {
		t.Fatalf("ResolveMediaPath(quota) routing = %+v", limited.Routing)
	}
	initCalls := 0
	for _, call := range provider.calls {
		if call == "init_upload" {
			initCalls++
		}
	}
	if initCalls != 1 {
		t.Fatalf("InitRapidUpload calls = %d, want 1", initCalls)
	}
	dayStart, dayEnd := p115quota.DayWindow(service.now(), time.UTC)
	usage, err := quotas.TransferUsage(context.Background(), p115quota.TransferUsageRequest{
		UserID: "user-1", DayStart: dayStart, DayEnd: dayEnd,
	}, service.now())
	if err != nil || usage.HourlyUsed != 1 || usage.DailyUsed != 1 || usage.Pending != 0 {
		t.Fatalf("transfer usage = %+v, %v", usage, err)
	}
}

func TestSharedAccountTransferKeepsInitiatorOnReuse(t *testing.T) {
	route := routedPlaybackFixture()
	route.PlaybackMode, route.OwnerUserID = models.P115PlaybackModeSystem, ""
	provider := newFakeProvider()
	service := newRoutedDirectPlayForTest(t, &fakeRoutedAccountRuntime{route: route}, provider, p115quota.NewMemoryLeaseStore())
	first := routedMediaPathRequest("GET", "first")
	if _, err := service.ResolveMediaPath(t.Context(), first); err != nil {
		t.Fatal(err)
	}

	provider.searchResults = [][]p115integration.File{{provider.targetFile}}
	second := routedMediaPathRequest("GET", "second")
	second.UserID = "user-2"
	reused, err := service.ResolveMediaPath(t.Context(), second)
	if err != nil || !reused.Preexisting {
		t.Fatalf("reuse preexisting=%t, err=%v", reused.Preexisting, err)
	}
	store := service.store.(*fakeTaskStore)
	if store.beginCount != 1 || store.initiator == nil || *store.initiator != first.UserID {
		t.Fatal("shared file must retain the original transfer initiator")
	}
}

func TestRoutedTransferFailureReleasesPendingQuota(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	accounts.route = routedPlaybackFixture()
	accounts.route.TransferHourlyLimit = 1
	accounts.route.TransferDailyLimit = 1
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{}, {}, {}, {}}
	provider.uploadResults = []p115integration.RapidUploadResult{
		{Status: p115integration.RapidUploadOrdinaryUploadRequired},
		{Status: p115integration.RapidUploadReused},
	}
	service := newRoutedDirectPlayForTest(t, accounts, provider, p115quota.NewMemoryLeaseStore())

	if _, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-1")); !errors.Is(err, ErrRapidUploadUnavailable) {
		t.Fatalf("ResolveMediaPath(failed transfer) error = %v", err)
	}
	if initiator := service.store.(*fakeTaskStore).initiator; initiator == nil || *initiator != "user-1" {
		t.Fatal("failed transfer must retain its initiator")
	}
	if _, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-2")); err != nil {
		t.Fatalf("ResolveMediaPath(after refund) error = %v", err)
	}
}

// TestRoutedTransferCancelledAfterProviderReuseStillChargesQuota locks the
// Provider-success boundary: once rapid upload reused the file in 115, client
// cancellation must not refund the pending quota or abandon target bookkeeping.
func TestRoutedTransferCancelledAfterProviderReuseStillChargesQuota(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{}, {}}
	provider.findTargetHonorsContext = true
	quotas := p115quota.NewMemoryLeaseStore()
	service := newRoutedDirectPlayForTest(t, accounts, provider, quotas)
	tasks := service.store.(*fakeTaskStore)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	provider.afterUpload = cancel
	if _, err := service.ResolveMediaPath(ctx, routedMediaPathRequest("GET", "session-1")); err == nil {
		t.Fatal("ResolveMediaPath() error = nil, want cancellation after transfer")
	}
	if tasks.succeededTaskID != "task_1" || tasks.failedTaskID != "" {
		t.Fatalf("task terminal state succeeded=%q failed=%q code=%q", tasks.succeededTaskID, tasks.failedTaskID, tasks.failedCode)
	}
	dayStart, dayEnd := p115quota.DayWindow(service.now(), time.UTC)
	usage, err := quotas.TransferUsage(context.Background(), p115quota.TransferUsageRequest{
		UserID: "user-1", DayStart: dayStart, DayEnd: dayEnd,
	}, service.now())
	if err != nil || usage.HourlyUsed != 1 || usage.DailyUsed != 1 || usage.Pending != 0 {
		t.Fatalf("transfer usage = %+v, %v", usage, err)
	}
}

// TestRoutedPlaybackUnavailableDoesNotTouchGlobalSource keeps a user's own
// playback cooldown from consuming the global source account's probe lease.
func TestRoutedPlaybackUnavailableDoesNotTouchGlobalSource(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{acquireErr: p115account.ErrAccountCoolingDown}
	service := newRoutedDirectPlayForTest(t, accounts, newFakeProvider(), p115quota.NewMemoryLeaseStore())

	if _, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-1")); !errors.Is(err, ErrAccountUnavailable) {
		t.Fatalf("ResolveMediaPath() error = %v", err)
	}
	if accounts.acquireCalls != 1 || accounts.sourceLoads != 0 {
		t.Fatalf("acquireCalls=%d sourceLoads=%d, want playback first and no source load", accounts.acquireCalls, accounts.sourceLoads)
	}
}

type flakyTransferStore struct {
	*p115quota.MemoryLeaseStore
	mu             sync.Mutex
	commitFailures int
	commitCalls    int
}

func (store *flakyTransferStore) CommitTransfer(
	ctx context.Context,
	request p115quota.TransferCommitRequest,
	now time.Time,
) (p115quota.TransferCommitResult, error) {
	store.mu.Lock()
	store.commitCalls++
	if store.commitFailures > 0 {
		store.commitFailures--
		store.mu.Unlock()
		return p115quota.TransferCommitResult{}, p115quota.ErrRedisUnavailable
	}
	store.mu.Unlock()
	return store.MemoryLeaseStore.CommitTransfer(ctx, request, now)
}

func TestRoutedTransferCommitRetriesWithinIndependentBudget(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{}, {}}
	store := &flakyTransferStore{MemoryLeaseStore: p115quota.NewMemoryLeaseStore(), commitFailures: 2}
	service := newRoutedDirectPlayForTest(t, accounts, provider, store)
	service.transferRetryInterval = time.Millisecond

	if _, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-1")); err != nil {
		t.Fatalf("ResolveMediaPath() error = %v", err)
	}
	if store.commitCalls != 3 {
		t.Fatalf("commit calls = %d, want 3", store.commitCalls)
	}
}

func TestRoutedTransferCommitFailureFallsBackAndKeepsPending(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{}
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{}, {}}
	store := &flakyTransferStore{MemoryLeaseStore: p115quota.NewMemoryLeaseStore(), commitFailures: 1000}
	service := newRoutedDirectPlayForTest(t, accounts, provider, store)
	service.transferCommitBudget = 10 * time.Millisecond
	service.transferRetryInterval = time.Millisecond

	if _, err := service.ResolveMediaPath(context.Background(), routedMediaPathRequest("GET", "session-1")); !errors.Is(err, ErrTransferQuotaCommitFailed) {
		t.Fatalf("ResolveMediaPath() error = %v", err)
	}
	dayStart, dayEnd := p115quota.DayWindow(service.now(), time.UTC)
	usage, err := store.TransferUsage(context.Background(), p115quota.TransferUsageRequest{
		UserID: "user-1", DayStart: dayStart, DayEnd: dayEnd,
	}, service.now())
	if err != nil || usage.Pending != 1 || usage.HourlyUsed != 0 {
		t.Fatalf("failed commit usage = %+v, %v", usage, err)
	}
}

func TestRoutedSameDeviceNewPlaySessionReclaimsReservationAndPaused(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{route: routedPlaybackFixture()}
	accounts.route.EffectiveMaxConcurrentStreams = 1
	provider := newFakeProvider()
	leases := p115quota.NewMemoryLeaseStore()
	service := newRoutedDirectPlayForTest(t, accounts, provider, leases)

	first := routedMediaPathRequest("GET", "session-1")
	if _, err := service.ResolveMediaPath(context.Background(), first); err != nil {
		t.Fatalf("ResolveMediaPath(session-1) error = %v", err)
	}
	// 同设备在 session-1 仍是 reservation 时换 session-2 重试，应回收 session-1 并成功准入。
	second := routedMediaPathRequest("GET", "session-2")
	candidate, err := service.ResolveMediaPath(context.Background(), second)
	if err != nil {
		t.Fatalf("ResolveMediaPath(session-2 replace reservation) error = %v", err)
	}
	if candidate.Routing.AccountUsage.OccupiedStreams != 1 {
		t.Fatalf("occupied streams after reservation replace = %+v, want 1", candidate.Routing.AccountUsage)
	}

	// session-2 暂停后，同设备换 session-3 应回收 paused 租约并成功准入。
	if _, err := service.HandlePlaybackSessionEvent(context.Background(), PlaybackSessionEvent{
		UserID: second.UserID, MappingID: second.MappingID, DeviceID: second.DeviceID, PlaySessionID: second.PlaySessionID,
		IsProgress: true, IsPaused: true,
	}); err != nil {
		t.Fatalf("HandlePlaybackSessionEvent(paused) error = %v", err)
	}
	third := routedMediaPathRequest("GET", "session-3")
	if _, err := service.ResolveMediaPath(context.Background(), third); err != nil {
		t.Fatalf("ResolveMediaPath(session-3 replace paused) error = %v", err)
	}

	// session-3 处于 active 时，同设备换 session-4 不得顶替，必须触发并发上限。
	if _, err := service.HandlePlaybackSessionEvent(context.Background(), PlaybackSessionEvent{
		UserID: third.UserID, MappingID: third.MappingID, DeviceID: third.DeviceID, PlaySessionID: third.PlaySessionID,
	}); err != nil {
		t.Fatalf("HandlePlaybackSessionEvent(active) error = %v", err)
	}
	fourth := routedMediaPathRequest("GET", "session-4")
	if _, err := service.ResolveMediaPath(context.Background(), fourth); !errors.Is(err, ErrAccountConcurrencyExceeded) {
		t.Fatalf("ResolveMediaPath(session-4 replace active) error = %v, want ErrAccountConcurrencyExceeded", err)
	}
}

func (runtime *fakeRoutedAccountRuntime) RevalidatePlaybackRoute(context.Context, p115account.PlaybackRoute) error {
	if runtime.revalidate != nil {
		return runtime.revalidate()
	}
	return nil
}

func passengerRuntime() *fakeRoutedAccountRuntime {
	route := routedPlaybackFixture()
	route.PlaybackMode = models.P115PlaybackModeSystem
	route.OwnerUserID = "host"
	route.SeatRole = "passenger"
	route.SeatID = "seat-1"
	route.UserStreamLimit = 1
	return &fakeRoutedAccountRuntime{route: route}
}

func TestPassengerRoutingChargesRequesterAndReservesOnlyOne(t *testing.T) {
	ctx := context.Background()
	leases := p115quota.NewMemoryLeaseStore()
	provider := newFakeProvider()
	service := newRoutedDirectPlayForTest(t, passengerRuntime(), provider, leases)
	req := routedMediaPathRequest("GET", "first")
	result, err := service.ResolveMediaPath(ctx, req)
	if err != nil || result.Routing.PlaybackAccountOwner != "seat_host" || result.Routing.SeatRole != "passenger" || result.Routing.UserStreamLimit != 1 {
		t.Fatalf("route=%+v err=%v", result.Routing, err)
	}
	if initiator := service.store.(*fakeTaskStore).initiator; initiator == nil || *initiator != req.UserID {
		t.Fatal("wrong task initiator")
	}
	start, end := p115quota.DayWindow(service.now(), service.businessTimezone)
	for user, want := range map[string]int{"host": 0, req.UserID: 1} {
		usage, err := leases.TransferUsage(ctx, p115quota.TransferUsageRequest{UserID: user, DayStart: start, DayEnd: end}, service.now())
		if err != nil || usage.DailyUsed != want {
			t.Fatalf("initiator quota %s %+v %v", user, usage, err)
		}
	}
	req.PlaySessionID = "second"
	req.DeviceID = "second-device"
	result, err = service.ResolveMediaPath(ctx, req)
	if !errors.Is(err, ErrUserConcurrencyExceeded) || result.URL != "" || !result.Routing.LeaseUsageAvailable || result.Routing.UserUsage.OccupiedStreams != 1 || result.Routing.AccountUsage.OccupiedStreams != 1 {
		t.Fatalf("unexpected second stream: %+v err=%v", result.Routing, err)
	}
}

func TestSeatRouteRevokedDuringTransferOrReuse(t *testing.T) {
	for _, stage := range []string{"admission", "preid", "challenge", "issued", "cached"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			leases := p115quota.NewMemoryLeaseStore()
			accounts := passengerRuntime()
			provider := newFakeProvider()
			service := newRoutedDirectPlayForTest(t, accounts, provider, leases)
			store := service.store.(*fakeTaskStore)
			req := routedMediaPathRequest("GET", "first")
			if stage == "challenge" {
				provider.uploadResults = []p115integration.RapidUploadResult{{Status: p115integration.RapidUploadRangeChallenge, Challenge: &p115integration.RapidUploadChallenge{Range: p115integration.ByteRange{Start: 10, End: 19}, SignKey: "fixture-sign-key"}}}
			}
			if stage == "cached" {
				provider.searchResults = [][]p115integration.File{{provider.targetFile}}
				if _, err := service.ResolveMediaPath(ctx, req); err != nil {
					t.Fatal(err)
				}
				req.PlaySessionID = "cached"
				providerCalls := len(provider.calls)
				defer func() {
					if len(provider.calls) != providerCalls {
						t.Error("expected cached candidate")
					}
				}()
			}
			accounts.revalidate = func() error {
				switch {
				case stage == "admission",
					stage == "preid" && len(provider.rangeRequests) > 0,
					stage == "challenge" && len(provider.rangeRequests) > 1,
					stage == "issued" && store.succeededTaskID != "",
					stage == "cached" && store.touchCount > 1:
					return p115account.ErrRuntimeStateChanged
				}
				return nil
			}
			result, err := service.ResolveMediaPath(ctx, req)
			if !errors.Is(err, ErrPlaybackRouteChanged) || result.URL != "" {
				t.Fatalf("route change url=%t err=%v", result.URL != "", err)
			}
			usage, err := leases.UserUsage(ctx, req.UserID, service.now())
			if err != nil || usage.OccupiedStreams != 0 {
				t.Fatalf("reservation leaked %+v err=%v", usage, err)
			}
			if stage == "admission" && len(provider.calls) > 0 {
				t.Fatal("invalid route reached provider")
			}
			if stage == "preid" || stage == "challenge" {
				want := 0
				if stage == "challenge" {
					want = 1
				}
				if len(provider.uploadRequests) != want || store.failedCode != "playback_route_changed" {
					t.Fatalf("uploads=%d taskError=%q", len(provider.uploadRequests), store.failedCode)
				}
			}
		})
	}
}

func TestPlaybackSourceReferenceTracksAccountGeneration(t *testing.T) {
	accounts := &fakeRoutedAccountRuntime{route: routedPlaybackFixture()}
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{provider.targetFile}, {provider.targetFile}}
	service := newRoutedDirectPlayForTest(t, accounts, provider, p115quota.NewMemoryLeaseStore())
	resolve := func() string {
		t.Helper()
		candidate, err := service.ResolveMediaPath(t.Context(), routedMediaPathRequest("GET", "same-session"))
		if err != nil || candidate.PlaybackAccountRef == "" || strings.Contains(candidate.PlaybackAccountRef, accounts.route.AccountID) {
			t.Fatalf("non-opaque or missing account reference, err=%v", err)
		}
		return candidate.PlaybackAccountRef
	}
	before := resolve()
	if resolve() != before {
		t.Fatal("reused source changed identity")
	}
	accounts.route.ConfigVersion++
	if resolve() == before {
		t.Fatal("account version change inherited prior transfer")
	}
}

func TestRevalidateRouteClassifiesFailure(t *testing.T) {
	for _, tc := range []struct{ failure, want error }{
		{p115account.ErrRuntimeStateChanged, ErrPlaybackRouteChanged},
		{p115account.ErrStoreUnavailable, ErrStoreUnavailable},
		{context.DeadlineExceeded, context.DeadlineExceeded},
		{context.Canceled, context.Canceled},
	} {
		accounts := passengerRuntime()
		accounts.revalidate = func() error { return tc.failure }
		service := newRoutedDirectPlayForTest(t, accounts, newFakeProvider(), p115quota.NewMemoryLeaseStore())
		result, err := service.ResolveMediaPath(t.Context(), routedMediaPathRequest("GET", "changed"))
		if !errors.Is(err, tc.want) || result.URL != "" {
			t.Errorf("%v mapped to %v, want %v", tc.failure, err, tc.want)
		}
	}
}

func TestSeatReuseTouchesBeforeDownload(t *testing.T) {
	for _, locked := range []bool{false, true} {
		provider := newFakeProvider()
		if locked {
			provider.searchResults = append(provider.searchResults, nil)
		}
		provider.searchResults = append(provider.searchResults, []p115integration.File{provider.targetFile})
		provider.downloadErr = p115integration.ErrProviderUnavailable
		service := newRoutedDirectPlayForTest(t, passengerRuntime(), provider, p115quota.NewMemoryLeaseStore())
		service.locker = &fakeTaskLocker{waited: locked}
		if _, err := service.ResolveMediaPath(t.Context(), routedMediaPathRequest("GET", "touch")); err == nil {
			t.Fatal("expected download failure")
		}
		if count := service.store.(*fakeTaskStore).touchCount; count != 1 {
			t.Fatalf("locked=%v, expected protection before failed download, count=%d", locked, count)
		}
	}
}

func TestSeatCacheProtectsOriginalPhysicalFile(t *testing.T) {
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{provider.targetFile}}
	service := newRoutedDirectPlayForTest(t, passengerRuntime(), provider, p115quota.NewMemoryLeaseStore())
	store := service.store.(*fakeTaskStore)
	req := routedMediaPathRequest("GET", "touch-cache")
	if _, err := service.ResolveMediaPath(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	store.touchTarget = [3]string{}
	store.touchErr = ErrTargetUnavailable
	result, err := service.ResolveMediaPath(t.Context(), req)
	want := [3]string{"personal-account", provider.targetFile.ParentID, provider.targetFile.ID}
	if !errors.Is(err, ErrTargetUnavailable) || result.URL != "" || !result.DownloadCacheHit() || store.touchTarget != want {
		t.Fatalf("cache got=%v, err=%v hit=%t", store.touchTarget, err, result.DownloadCacheHit())
	}
}

func TestSeatRevalidationStoreFailureRecordsTaskReason(t *testing.T) {
	accounts := passengerRuntime()
	provider := newFakeProvider()
	leases := p115quota.NewMemoryLeaseStore()
	service := newRoutedDirectPlayForTest(t, accounts, provider, leases)
	accounts.revalidate = func() error {
		if len(provider.rangeRequests) > 0 {
			return p115account.ErrStoreUnavailable
		}
		return nil
	}
	req := routedMediaPathRequest("GET", "store-check")
	candidate, err := service.ResolveMediaPath(t.Context(), req)
	if !errors.Is(err, ErrStoreUnavailable) || candidate.URL != "" || len(provider.uploadRequests) != 0 || service.store.(*fakeTaskStore).failedCode != "store_unavailable" {
		t.Fatalf("revalidation err=%v, task=%s", err, service.store.(*fakeTaskStore).failedCode)
	}
	start, end := p115quota.DayWindow(service.now(), service.businessTimezone)
	usage, err := leases.TransferUsage(t.Context(), p115quota.TransferUsageRequest{UserID: req.UserID, DayStart: start, DayEnd: end}, service.now())
	if err != nil || usage.Pending != 0 || usage.DailyUsed != 0 {
		t.Fatalf("left pending quota %+v %v", usage, err)
	}
}
