package directplay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/p115quota"
	"gorm.io/gorm"
)

const (
	directPlayPreIDBytes         = int64(128 * 1024)
	maxDirectPlayClientUserAgent = 1024
	maxDirectPlayMediaPath       = 16 * 1024
	maxMappedRelativePath        = 4 * 1024
	maxMappedPathSegment         = 1024
	taskTerminalWriteTimeout     = 5 * time.Second
	accountHealthWriteTimeout    = 2 * time.Second
	reservationReleaseTimeout    = time.Second
	transferCommitTimeout        = 2 * time.Second
	transferCommitRetryInterval  = 50 * time.Millisecond
	// providerReusedVerifyTimeout covers the adapter's 10s target-visibility
	// polling plus one in-flight request after the caller has gone away.
	providerReusedVerifyTimeout = 30 * time.Second
)

// ResolveRequest contains the already mapped source path and the actual
// playback client's User-Agent. It never carries a signed URL or Cookie.
type ResolveRequest struct {
	downloadScope   *downloadCacheScope
	SourceFile      p115integration.FilePathQuery
	ClientUserAgent string
	// AuthorizeTransfer rechecks explicit intent or configured video admission
	// only when a new target is needed under the content lock. Nil denies creation.
	AuthorizeTransfer func() TransferAuthorization
}

// MediaPathResolveRequest is the future gateway input before source-account
// path mapping has produced a Provider FilePathQuery.
type MediaPathResolveRequest struct {
	Path            string
	ClientUserAgent string
	Method          string
	UserID          string
	MappingID       string
	DeviceID        string
	PlaySessionID   string
	// AuthorizeTransfer authorizes only a new retained transfer; nil still
	// permits existing targets and cached candidates. HEAD never creates files.
	AuthorizeTransfer func() TransferAuthorization
}

// MediaPathMapping keeps the exact Emby path and the source-account mapping
// selected for one Gateway request. It is runtime diagnostic provenance only:
// callers may log it, but it is never serialized or persisted by DirectPlay.
type MediaPathMapping struct {
	OriginalPath   string
	EmbyPathPrefix string
	SourceRootID   string
	RelativePath   string
}

// RedirectCandidate is the internal handoff to the future playback gateway.
// URL is deliberately excluded from JSON and persistent task state.
type RedirectCandidate struct {
	PlaybackAccountRef  string `json:"-"`
	downloadCacheKey    string
	targetFileID        string
	downloadCacheHit    bool
	URL                 string                             `json:"-"`
	ExpiresAt           time.Time                          `json:"expiresAt"`
	HeaderMode          p115integration.DownloadHeaderMode `json:"headerMode"`
	ConcurrentOpenLimit int64                              `json:"concurrentOpenLimit"`
	TaskID              string                             `json:"taskId,omitempty"`
	Preexisting         bool                               `json:"preexisting"`
	PathMapping         MediaPathMapping                   `json:"-"`
	Routing             RoutingDiagnostics                 `json:"-"`
	Timing              TimingDiagnostics                  `json:"-"`
}

// DownloadCacheHit 报告本次 302 直链是否直接命中短期下载链接缓存。
func (c RedirectCandidate) DownloadCacheHit() bool {
	return c.downloadCacheHit
}

// RoutingDiagnostics contains only fixed modes and aggregate counts used by
// the Gateway's single final decision log.
type RoutingDiagnostics struct {
	Routed                         bool
	PlaybackMode                   models.P115PlaybackMode
	PlaybackAccountOwner           string
	SeatRole                       string
	UserStreamLimit                int
	AccountLimitsAvailable         bool
	ConfiguredMaxConcurrentStreams int
	EffectiveMaxConcurrentStreams  int
	SimultaneousStreamLimit        int
	LeaseUsageAvailable            bool
	AccountUsage                   p115quota.LeaseUsage
	UserUsage                      p115quota.LeaseUsage
	TransferChecked                bool
	TransferUsageAvailable         bool
	TransferUsage                  p115quota.TransferUsage
	TransferHourlyLimit            int
	TransferDailyLimit             int
}

type activeAccountLoader interface {
	LoadActiveCredentialByRole(ctx context.Context, role models.P115AccountRole) (p115account.ActiveAccountCredential, error)
}

type accountHealthReporter interface {
	ReportRuntimeHealth(ctx context.Context, account p115account.ActiveAccountCredential, outcome p115account.RuntimeHealthOutcome) error
}

type accountRuntime interface {
	activeAccountLoader
	accountHealthReporter
	LoadEnabledSourceLocation(ctx context.Context) (p115account.SourceLocation, error)
}

type playbackAccountRouter interface {
	RevalidatePlaybackRoute(context.Context, p115account.PlaybackRoute) error
	ResolvePlaybackRoute(context.Context, string, time.Time) (p115account.PlaybackRoute, error)
	AcquirePlaybackRoute(context.Context, p115account.PlaybackRoute) (p115account.ActiveAccountCredential, error)
}

type leaseKeyDeriver interface {
	PlaybackAccountKey(string) (string, error)
	SessionFingerprint(p115quota.SessionIdentity) (string, error)
	DeviceFingerprint(p115quota.DeviceIdentity) (string, error)
}

// TransferProvider intentionally omits DeleteFile so the phase-one service
// cannot delete retained playback files.
type TransferProvider interface {
	ResolveFileByPath(ctx context.Context, credential p115integration.Credential, query p115integration.FilePathQuery) (*p115integration.File, error)
	SearchBySHA1(ctx context.Context, credential p115integration.Credential, query p115integration.FileQuery) ([]p115integration.File, error)
	HashFileRange(ctx context.Context, credential p115integration.Credential, request p115integration.FileRangeRequest) (p115integration.FileRangeHash, error)
	InitRapidUpload(ctx context.Context, credential p115integration.Credential, request p115integration.RapidUploadRequest) (p115integration.RapidUploadResult, error)
	FindTargetFile(ctx context.Context, credential p115integration.Credential, query p115integration.FileQuery) (*p115integration.File, error)
	GetDownloadURL(ctx context.Context, credential p115integration.Credential, request p115integration.DownloadURLRequest) (p115integration.DownloadURLResult, error)
}

type beginAttemptInput struct {
	UserID            *string
	SourceAccountID   string
	PlaybackAccountID string
	SHA1              string
	Size              int64
	FileName          string
	TargetParentID    string
	StartedAt         time.Time
}

type taskStore interface {
	BeginAttempt(ctx context.Context, input beginAttemptInput) (*models.PlaybackTransferTask, error)
	MarkStatus(ctx context.Context, taskID string, status models.PlaybackTransferTaskStatus, at time.Time) error
	IncrementAttempt(ctx context.Context, taskID string, at time.Time) error
	MarkSucceeded(ctx context.Context, taskID string, target p115integration.File, at time.Time) error
	MarkFailed(ctx context.Context, taskID, code, message string, at time.Time) error
	TouchSucceeded(ctx context.Context, playbackAccountID, parentID, fileID string, at time.Time) error
}

type taskLocker interface {
	Acquire(ctx context.Context, playbackAccountID, sha1 string, size int64) (taskLock, error)
}

type taskLock interface {
	Release(context.Context) error
}

type waitAwareTaskLock interface {
	Waited() bool
}

// taskLockWaited 判断本次加锁是否经历过等待；未实现该接口的锁默认保守视为等待过。
func taskLockWaited(lock taskLock) bool {
	if aware, ok := lock.(waitAwareTaskLock); ok {
		return aware.Waited()
	}
	return true
}

type transferQuotaContext struct {
	route            *p115account.PlaybackRoute
	UserID           string
	HourlyLimit      int
	DailyLimit       int
	Checked          bool
	UsageAvailable   bool
	Usage            p115quota.TransferUsage
	AdditionalScopes []p115quota.TransferQuotaScope
}

// Service serializes retained playback transfers and returns a validated 115
// redirect candidate without exposing an HTTP endpoint.
type Service struct {
	sourceReadBudget       time.Duration // Test seam for the source-directory budget only.
	sourceReadTimeout      func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	sessionRequests        requestGate
	targetGenerations      targetGenerationTracker
	downloadCache          *downloadURLCache
	mediaCache             *mediaResolutionCache
	preIDCache             *preIDCache
	sourceFailures         *sourceFailureBackoff
	sourceWarms            sourceWarmer
	sourceWarmFinished     func(sourceWarmOutcome) // Test seam observing background warm completion only.
	leaseHeartbeatInterval time.Duration
	resolveTimeout         time.Duration
	accounts               accountRuntime
	playbackRouter         playbackAccountRouter
	provider               TransferProvider
	store                  taskStore
	locker                 taskLocker
	leases                 p115quota.LeaseStore
	transferQuotas         p115quota.TransferQuotaStore
	keyDeriver             leaseKeyDeriver
	serverID               string
	businessTimezone       *time.Location
	transferCommitBudget   time.Duration
	transferRetryInterval  time.Duration
	now                    func() time.Time
}

// NewService builds the production transfer service using PostgreSQL task
// persistence and session-scoped advisory locks.
func NewService(database *gorm.DB, accounts *p115account.Service, provider TransferProvider) (*Service, error) {
	if database == nil || accounts == nil || provider == nil {
		return nil, ErrStoreUnavailable
	}
	locker, err := newPostgresTaskLocker(database)
	if err != nil {
		return nil, err
	}
	return newServiceWithDependencies(accounts, provider, &gormTaskStore{db: database}, locker), nil
}

// newServiceWithDependencies keeps unit tests on fake accounts, Provider,
// task persistence, and locks without weakening the production constructor.
func newServiceWithDependencies(accounts accountRuntime, provider TransferProvider, store taskStore, locker taskLocker) *Service {
	return &Service{accounts: accounts, provider: provider, store: store, locker: locker, now: time.Now,
		preIDCache: newPreIDCache(preIDCacheCapacity), sourceFailures: newSourceFailureBackoff(sourceFailureBackoffCapacity)}
}

// NewRoutedService adds personal/system account routing and Redis admission to
// the production media-path entrypoint while preserving the lower transfer state machine.
func NewRoutedService(
	database *gorm.DB,
	accounts *p115account.Service,
	provider TransferProvider,
	leases p115quota.LeaseStore,
	keyDeriver *p115quota.KeyDeriver,
	serverID string,
	businessTimezone *time.Location,
) (*Service, error) {
	if database == nil || accounts == nil || provider == nil || leases == nil || keyDeriver == nil || strings.TrimSpace(serverID) == "" || businessTimezone == nil {
		return nil, ErrStoreUnavailable
	}
	locker, err := newPostgresTaskLocker(database)
	if err != nil {
		return nil, err
	}
	return newRoutedServiceWithDependencies(
		accounts, accounts, provider, &gormTaskStore{db: database}, locker, leases, keyDeriver, serverID, businessTimezone,
	)
}

func newRoutedServiceWithDependencies(
	accounts accountRuntime,
	playbackRouter playbackAccountRouter,
	provider TransferProvider,
	store taskStore,
	locker taskLocker,
	leases p115quota.LeaseStore,
	keyDeriver leaseKeyDeriver,
	serverID string,
	businessTimezone *time.Location,
) (*Service, error) {
	transferQuotas, ok := leases.(p115quota.TransferQuotaStore)
	if accounts == nil || playbackRouter == nil || provider == nil || store == nil || locker == nil || leases == nil ||
		!ok || keyDeriver == nil || strings.TrimSpace(serverID) == "" || businessTimezone == nil {
		return nil, ErrStoreUnavailable
	}
	return &Service{
		accounts: accounts, playbackRouter: playbackRouter, provider: provider, store: store, locker: locker,
		leases: leases, transferQuotas: transferQuotas, keyDeriver: keyDeriver, serverID: serverID,
		businessTimezone: businessTimezone, transferCommitBudget: transferCommitTimeout,
		transferRetryInterval: transferCommitRetryInterval, now: time.Now,
		downloadCache:  newDownloadURLCache(downloadCacheCapacity),
		mediaCache:     newMediaResolutionCache(downloadCacheCapacity),
		preIDCache:     newPreIDCache(preIDCacheCapacity),
		sourceFailures: newSourceFailureBackoff(sourceFailureBackoffCapacity),
	}, nil
}

// Resolve returns a fresh playback-account download URL, creating and
// retaining the target file exactly once when it is absent. Timing is returned
// on both success and failure for the Gateway's single decision log.
func (service *Service) Resolve(ctx context.Context, request ResolveRequest) (candidate RedirectCandidate, resolveErr error) {
	ctx, timing := withTiming(ctx)
	defer func() { candidate.Timing = timing.finish() }()
	if err := validateResolveRequest(request); err != nil {
		return RedirectCandidate{}, err
	}
	source, playback, err := service.loadAccounts(ctx)
	if err != nil {
		return RedirectCandidate{}, err
	}
	return service.resolveWithAccounts(ctx, source, playback, request, nil)
}

// ResolveMediaPath maps an Emby media path through the active source account
// before entering transfer orchestration, preserving elapsed diagnostics even
// when mapping, account admission or Provider operations fail. Routed playback
// has a bounded preparation budget distinct from the client's own deadline.
func (service *Service) ResolveMediaPath(ctx context.Context, request MediaPathResolveRequest) (candidate RedirectCandidate, resolveErr error) {
	if service.playbackRouter != nil {
		parentCtx := ctx
		budget := service.resolveTimeout
		if budget <= 0 {
			budget = playbackResolveTimeout
		}
		budgetCtx, cancelBudget := context.WithTimeout(ctx, budget)
		defer cancelBudget()
		defer func() {
			if parentCtx.Err() != nil {
				resolveErr = parentCtx.Err()
				candidate.URL = ""
			} else if errors.Is(budgetCtx.Err(), context.DeadlineExceeded) {
				resolveErr = ErrPlaybackResolveTimeout
				candidate.URL = ""
			}
		}()
		ctx = budgetCtx
	}
	ctx, timing := withTiming(ctx)
	defer func() { candidate.Timing = timing.finish() }()
	mapping := MediaPathMapping{OriginalPath: request.Path}
	if !validAbsoluteMediaPath(request.Path, maxDirectPlayMediaPath) {
		return RedirectCandidate{PathMapping: mapping}, ErrPathNotMapped
	}
	finishLocation := observeStep(ctx, "sourceLocation")
	location, err := service.accounts.LoadEnabledSourceLocation(ctx)
	finishLocation()
	if err != nil {
		return RedirectCandidate{PathMapping: mapping}, withFailureContext(
			ErrAccountUnavailable,
			FailureContext{AccountRole: string(models.P115AccountRoleSource)},
		)
	}
	mapping.EmbyPathPrefix = location.EmbyPathPrefix
	mapping.SourceRootID = location.SourceRootID
	fileQuery, err := mapMediaPath(location.EmbyPathPrefix, location.SourceRootID, request.Path)
	if err != nil {
		return RedirectCandidate{PathMapping: mapping}, err
	}
	mapping.RelativePath = fileQuery.RelativePath
	if !validClientUserAgent(request.ClientUserAgent) {
		return RedirectCandidate{PathMapping: mapping}, ErrInvalidRequest
	}
	// HEAD may inspect an existing lease and file, but cannot create a retained
	// target even when the caller still has a valid playback intent.
	if request.Method == http.MethodHead {
		request.AuthorizeTransfer = nil
	}
	if service.playbackRouter != nil {
		candidate, err := service.resolveRoutedMediaPath(ctx, request, fileQuery, location)
		candidate.PathMapping = mapping
		return candidate, err
	}
	source, playback, err := service.loadAccounts(ctx)
	if err != nil {
		return RedirectCandidate{PathMapping: mapping}, err
	}
	if source.Credential.AccountID != location.AccountID || source.EmbyPathPrefix != location.EmbyPathPrefix ||
		source.SourceRootID != location.SourceRootID {
		return RedirectCandidate{PathMapping: mapping}, withFailureContext(
			ErrAccountUnavailable,
			FailureContext{AccountRole: string(models.P115AccountRoleSource)},
		)
	}
	candidate, err = service.resolveWithAccounts(ctx, source, playback, ResolveRequest{
		SourceFile: fileQuery, ClientUserAgent: request.ClientUserAgent,
		AuthorizeTransfer: request.AuthorizeTransfer,
	}, nil)
	candidate.PathMapping = mapping
	return candidate, err
}

// PlaybackSessionEvent is the authenticated, bounded event identity forwarded
// by Gateway only after Emby accepted Playing/Progress/Stopped.
type PlaybackSessionEvent struct {
	UserID        string
	MappingID     string
	DeviceID      string
	PlaySessionID string
	IsProgress    bool
	IsPaused      bool
	Stopped       bool
}

// PlaybackSessionEventResult exposes only bounded lease observations needed by
// Gateway diagnostics; it contains no raw Provider or session identifiers.
type PlaybackSessionEventResult struct {
	Found   bool
	State   p115quota.LeaseState
	Account p115quota.LeaseUsage
	User    p115quota.LeaseUsage
}

// HandlePlaybackSessionEvent advances or releases only an existing reverse
// session; ordinary Emby/local playback events cannot create a 115 lease.
func (service *Service) HandlePlaybackSessionEvent(ctx context.Context, event PlaybackSessionEvent) (PlaybackSessionEventResult, error) {
	if service.leases == nil || service.keyDeriver == nil || strings.TrimSpace(service.serverID) == "" {
		return PlaybackSessionEventResult{}, ErrRedisUnavailable
	}
	fingerprint, err := service.keyDeriver.SessionFingerprint(p115quota.SessionIdentity{
		ServerID: service.serverID, UserID: event.UserID, MappingID: event.MappingID,
		DeviceID: event.DeviceID, PlaySessionID: event.PlaySessionID,
	})
	if err != nil {
		return PlaybackSessionEventResult{}, ErrInvalidRequest
	}
	now := service.now().UTC()
	var result p115quota.TransitionResult
	if event.Stopped {
		result, err = service.leases.Stop(ctx, fingerprint, now)
	} else {
		state := p115quota.LeaseStateActive
		if event.IsProgress && event.IsPaused {
			state = p115quota.LeaseStatePaused
		}
		result, err = service.leases.Advance(ctx, fingerprint, state, now)
	}
	if err != nil {
		return PlaybackSessionEventResult{}, mapLeaseError(err)
	}
	return PlaybackSessionEventResult{Found: result.Found, State: result.State, Account: result.Account, User: result.User}, nil
}

// resolveRoutedMediaPath owns one bounded candidate attempt per session, including
// reservation renewal, final lease confirmation and failure cleanup.
func (service *Service) resolveRoutedMediaPath(
	ctx context.Context,
	request MediaPathResolveRequest,
	fileQuery p115integration.FilePathQuery,
	location p115account.SourceLocation,
) (candidate RedirectCandidate, resolveErr error) {
	parentCtx := ctx
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return RedirectCandidate{}, ErrInvalidRequest
	}
	fingerprint, err := service.keyDeriver.SessionFingerprint(p115quota.SessionIdentity{
		ServerID: service.serverID, UserID: request.UserID, MappingID: request.MappingID,
		DeviceID: request.DeviceID, PlaySessionID: request.PlaySessionID,
	})
	if err != nil {
		return RedirectCandidate{}, ErrInvalidRequest
	}
	deviceFingerprint, err := service.keyDeriver.DeviceFingerprint(p115quota.DeviceIdentity{
		ServerID: service.serverID, UserID: request.UserID, MappingID: request.MappingID,
		DeviceID: request.DeviceID,
	})
	if err != nil {
		return RedirectCandidate{}, ErrInvalidRequest
	}
	finishSessionWait := observeStep(ctx, "sessionWait")
	releaseSession, err := service.sessionRequests.acquire(ctx, fingerprint)
	finishSessionWait()
	if err != nil {
		return RedirectCandidate{}, err
	}
	defer releaseSession()
	// Admission uses the current clock after any same-session queue wait.
	now := service.now().UTC()
	finishRouting := observeStep(ctx, "routing")
	route, err := service.playbackRouter.ResolvePlaybackRoute(ctx, request.UserID, now)
	finishRouting()
	diagnostics := routingDiagnosticsFromRoute(route)
	if err != nil {
		if route.SeatRole != "" {
			return RedirectCandidate{Routing: diagnostics}, mapSeatRouteError(ctx, err)
		}
		return RedirectCandidate{Routing: diagnostics}, mapPlaybackRouteError(err)
	}
	accountKey, err := service.keyDeriver.PlaybackAccountKey(route.ProviderUserID)
	if err != nil {
		return RedirectCandidate{Routing: diagnostics}, withFailureContext(ErrAccountUnavailable, FailureContext{AccountRole: string(models.P115AccountRolePlayback)})
	}

	createdReservation := false
	activeSession := ""
	confirmationRequest := p115quota.ConfirmRequest{PlaybackAccountKey: accountKey, UserID: request.UserID, SessionFingerprint: fingerprint, RenewReservation: request.Method == http.MethodGet}
	if request.Method == http.MethodGet {
		confirmationRequest.DeviceFingerprint = deviceFingerprint
	}
	if request.Method == http.MethodHead {
		finishAdmission := observeStep(ctx, "leaseAdmission")
		confirmation, leaseErr := service.leases.Confirm(ctx, confirmationRequest, now)
		finishAdmission()
		if leaseErr != nil {
			return RedirectCandidate{Routing: diagnostics}, mapConfirmationError(leaseErr)
		}
		if !confirmation.Found {
			return RedirectCandidate{Routing: diagnostics}, ErrHeadLeaseMissing
		}
		diagnostics.LeaseUsageAvailable = true
		if confirmation.Session.State == p115quota.LeaseStateActive || confirmation.Session.State == p115quota.LeaseStatePaused {
			activeSession = request.PlaySessionID
		}
		diagnostics.AccountUsage = confirmation.Account
		diagnostics.UserUsage = confirmation.User
	} else {
		finishAdmission := observeStep(ctx, "leaseAdmission")
		admission, leaseErr := service.leases.Reserve(ctx, p115quota.ReserveRequest{
			PlaybackAccountKey: accountKey, UserID: request.UserID, SessionFingerprint: fingerprint,
			DeviceFingerprint: deviceFingerprint, MaxConcurrentStreams: route.EffectiveMaxConcurrentStreams,
			UserStreamLimit: route.UserStreamLimit,
		}, now)
		finishAdmission()
		if leaseErr != nil {
			if errors.Is(leaseErr, p115quota.ErrAccountConcurrencyExceeded) || errors.Is(leaseErr, p115quota.ErrUserConcurrencyExceeded) {
				diagnostics.LeaseUsageAvailable = true
				diagnostics.AccountUsage = admission.Account
				diagnostics.UserUsage = admission.User
			}
			return RedirectCandidate{Routing: diagnostics}, mapLeaseError(leaseErr)
		}
		if admission.PlaybackAccountKey != accountKey || admission.UserID != request.UserID {
			return RedirectCandidate{Routing: diagnostics}, ErrPlaybackRouteChanged
		}
		createdReservation = admission.Created
		if admission.State == p115quota.LeaseStateActive || admission.State == p115quota.LeaseStatePaused {
			activeSession = request.PlaySessionID
		}
		observeLeaseAdmission(ctx, admission.Created)
		diagnostics.LeaseUsageAvailable = true
		diagnostics.AccountUsage = admission.Account
		diagnostics.UserUsage = admission.User
	}
	defer func() {
		if resolveErr != nil || parentCtx.Err() != nil {
			service.releaseNewReservation(parentCtx, fingerprint, createdReservation)
		}
	}()
	var finishHeartbeat func() error
	if request.Method == http.MethodGet {
		ctx, finishHeartbeat = service.maintainPlaybackLease(ctx, confirmationRequest)
		defer func() {
			if finishHeartbeat == nil {
				return
			}
			if err := finishHeartbeat(); err != nil && parentCtx.Err() == nil {
				resolveErr = err
				candidate.URL = ""
			}
		}()
	}

	// Serialize the expensive path across PlaySessionIds. Each waiter already
	// owns its own lease; account snapshots are acquired only after the wait.
	requestKey := mediaRequestKey(service.serverID, request)
	if service.mediaCache != nil && requestKey != "" {
		finishMediaWait := observeStep(ctx, "mediaWait")
		releaseMedia, err := service.mediaCache.flights.acquire(ctx, requestKey)
		finishMediaWait()
		if err != nil {
			return RedirectCandidate{Routing: diagnostics}, err
		}
		defer releaseMedia()
	}
	// 排队期间车队关系与实际账号可能变化，在读取凭证与缓存前重新核对。
	if err := service.revalidateRoute(ctx, &route); err != nil {
		return RedirectCandidate{Routing: diagnostics}, err
	}
	finishAccounts := observeStep(ctx, "accounts")
	source, playback, err := service.loadRoutedAccounts(ctx, route, location)
	finishAccounts()
	if err != nil {
		return RedirectCandidate{Routing: diagnostics}, err
	}
	quotaContext := &transferQuotaContext{route: &route, UserID: request.UserID, HourlyLimit: route.TransferHourlyLimit, DailyLimit: route.TransferDailyLimit}
	mediaKey := mediaResolutionKey(requestKey, source, playback)
	resolutionStarted := service.now()
	candidate, mediaHit := service.cachedMediaCandidate(ctx, mediaKey, resolutionStarted, activeSession)
	if mediaHit {
		err = service.touchSucceeded(ctx, playback, candidate.targetFileID)
	} else {
		candidate, err = service.resolveWithAccounts(
			ctx, source, playback,
			ResolveRequest{SourceFile: fileQuery, ClientUserAgent: request.ClientUserAgent,
				AuthorizeTransfer: request.AuthorizeTransfer,
				downloadScope:     &downloadCacheScope{serverID: service.serverID, userID: request.UserID, mappingID: request.MappingID, deviceID: request.DeviceID}},
			quotaContext,
		)
	}
	diagnostics.TransferChecked = quotaContext.Checked
	diagnostics.TransferUsageAvailable = quotaContext.UsageAvailable
	diagnostics.TransferUsage = quotaContext.Usage
	candidate.Routing = diagnostics
	if err != nil {
		candidate.URL = ""
		return candidate, err
	}
	// Join the heartbeat before final admission and cache publication so a
	// late renewal failure cannot publish a candidate from a failed request.
	if finishHeartbeat != nil {
		heartbeatErr := finishHeartbeat()
		finishHeartbeat = nil
		ctx = parentCtx
		if heartbeatErr != nil {
			candidate.URL = ""
			return candidate, heartbeatErr
		}
	}
	// Redis 只能确认账号和会话，直链发放前还需核对成员授权与换绑。
	if err := service.revalidateRoute(ctx, &route); err != nil {
		candidate.URL = ""
		return candidate, err
	}
	finishConfirmation := observeStep(ctx, "leaseConfirm")
	confirmation, err := service.leases.Confirm(ctx, confirmationRequest, service.now().UTC())
	finishConfirmation()
	if err != nil {
		candidate.URL = ""
		return candidate, mapConfirmationError(err)
	}
	if !confirmation.Found {
		candidate.URL = ""
		return candidate, ErrPlaybackLeaseLost
	}
	// 同设备换绑后 Redis 来源标记必须与实际播放账号、配置代次和成员关系一致。
	candidate.PlaybackAccountRef = mediaDigest(route.AccountID, strconv.FormatInt(route.ConfigVersion, 10), "seat:"+route.SeatID)
	candidate.Routing.AccountUsage, candidate.Routing.UserUsage = confirmation.Account, confirmation.User
	if err := ctx.Err(); err != nil {
		candidate.URL = ""
		return candidate, err
	}
	if !mediaHit && service.mediaCache != nil && service.downloadCache != nil {
		if entry, found := service.downloadCache.getEntry(candidate.downloadCacheKey, service.now()); found {
			service.mediaCache.put(mediaKey, candidate, resolutionStarted, service.now(), entry.expiresAt, request.PlaySessionID)
		}
	}
	return candidate, nil
}

// routingDiagnosticsFromRoute converts only policy labels, aggregate limits
// and availability markers; account identity and Provider UID stay private.
func routingDiagnosticsFromRoute(route p115account.PlaybackRoute) RoutingDiagnostics {
	diagnostics := RoutingDiagnostics{
		PlaybackMode: route.PlaybackMode, SimultaneousStreamLimit: route.SimultaneousStreamLimit,
		TransferHourlyLimit: route.TransferHourlyLimit, TransferDailyLimit: route.TransferDailyLimit,
	}
	diagnostics.SeatRole = route.SeatRole
	diagnostics.UserStreamLimit = route.UserStreamLimit
	switch {
	case route.SeatRole == "passenger":
		diagnostics.Routed = true
		diagnostics.PlaybackAccountOwner = "seat_host"
	case route.SeatRole == "host" || route.PlaybackMode == models.P115PlaybackModePersonal:
		diagnostics.Routed = true
		diagnostics.PlaybackAccountOwner = "current_user"
	case route.PlaybackMode == models.P115PlaybackModeSystem:
		diagnostics.Routed = true
		diagnostics.PlaybackAccountOwner = "shared"
	}
	if route.AccountID != "" {
		diagnostics.AccountLimitsAvailable = true
		diagnostics.ConfiguredMaxConcurrentStreams = route.ConfiguredMaxConcurrentStreams
		diagnostics.EffectiveMaxConcurrentStreams = route.EffectiveMaxConcurrentStreams
	}
	return diagnostics
}

// revalidateRoute 拒绝在旧账号、旧车队身份或旧容量快照上继续授权。
func (service *Service) revalidateRoute(ctx context.Context, route *p115account.PlaybackRoute) error {
	if route == nil {
		return nil
	}
	if err := service.playbackRouter.RevalidatePlaybackRoute(ctx, *route); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cause := ErrStoreUnavailable
		switch {
		case errors.Is(err, p115account.ErrRuntimeStateChanged):
			cause = ErrPlaybackRouteChanged
		case errors.Is(err, context.Canceled):
			cause = context.Canceled
		case errors.Is(err, context.DeadlineExceeded):
			cause = context.DeadlineExceeded
		}
		return withFailureContext(cause, FailureContext{probeInconclusive: true})
	}
	return nil
}

func (service *Service) loadRoutedAccounts(
	ctx context.Context,
	route p115account.PlaybackRoute,
	location p115account.SourceLocation,
) (p115account.ActiveAccountCredential, p115account.ActiveAccountCredential, error) {
	// Acquire the routed playback account first. Either load may hand out a
	// one-minute half-open probe; failing on the narrower playback scope must
	// not consume the global source probe, which would hold every user on
	// Emby fallback for another cooldown window.
	playback, err := service.playbackRouter.AcquirePlaybackRoute(ctx, route)
	if err != nil {
		return p115account.ActiveAccountCredential{}, p115account.ActiveAccountCredential{}, withFailureContext(
			ErrAccountUnavailable, FailureContext{AccountRole: string(models.P115AccountRolePlayback)},
		)
	}
	source, err := service.accounts.LoadActiveCredentialByRole(ctx, models.P115AccountRoleSource)
	if err != nil {
		return p115account.ActiveAccountCredential{}, p115account.ActiveAccountCredential{}, withFailureContext(
			ErrAccountUnavailable, FailureContext{AccountRole: string(models.P115AccountRoleSource)},
		)
	}
	if source.Credential.AccountID != location.AccountID || source.EmbyPathPrefix != location.EmbyPathPrefix ||
		source.SourceRootID != location.SourceRootID {
		return p115account.ActiveAccountCredential{}, p115account.ActiveAccountCredential{}, withFailureContext(
			ErrAccountUnavailable, FailureContext{AccountRole: string(models.P115AccountRoleSource)},
		)
	}
	if source.ProviderUserID == playback.ProviderUserID || source.Credential.AccountID == playback.Credential.AccountID {
		return p115account.ActiveAccountCredential{}, p115account.ActiveAccountCredential{}, ErrAccountsSame
	}
	return source, playback, nil
}

func (service *Service) releaseNewReservation(ctx context.Context, fingerprint string, created bool) {
	if !created {
		return
	}
	releaseContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), reservationReleaseTimeout)
	defer cancel()
	_, _ = service.leases.ReleaseReservation(releaseContext, fingerprint, service.now().UTC())
}

// 已识别车队身份后仍需查找实际账号，查询失败不能误报为车队暂停。
func mapSeatRouteError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, p115account.ErrAccountUnavailable), errors.Is(err, p115account.ErrAccountCoolingDown), errors.Is(err, p115account.ErrAccountNotFound):
		return ErrSeatUnavailable
	default:
		return ErrStoreUnavailable
	}
}

func mapPlaybackRouteError(err error) error {
	if errors.Is(err, p115account.ErrPersonalAccountMissing) {
		return ErrPersonalAccountMissing
	}
	return withFailureContext(ErrAccountUnavailable, FailureContext{AccountRole: string(models.P115AccountRolePlayback)})
}

func mapLeaseError(err error) error {
	if errors.Is(err, p115quota.ErrUserConcurrencyExceeded) {
		return ErrUserConcurrencyExceeded
	}
	if errors.Is(err, p115quota.ErrAccountConcurrencyExceeded) {
		return ErrAccountConcurrencyExceeded
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return ErrRedisUnavailable
}

// resolveWithAccounts shares the transfer state machine between callers that
// already have a FilePathQuery and the gateway-facing media-path entrypoint.
func (service *Service) resolveWithAccounts(
	ctx context.Context,
	source, playback p115account.ActiveAccountCredential,
	request ResolveRequest,
	quota *transferQuotaContext,
) (candidate RedirectCandidate, resolveErr error) {
	// 源请求中断时，已取得的播放探测也没有恢复证据。归还租约让下次请求重新探测。
	if source.IsRecoveryProbe() || playback.IsRecoveryProbe() {
		defer func() {
			failure := InspectFailure(resolveErr)
			if !failure.probeInconclusive {
				return
			}
			if failure.sourceHealthFailed && source.IsRecoveryProbe() {
				service.reportRuntimeHealth(ctx, source, p115account.RuntimeHealthProbeInconclusive)
			}
			if playback.IsRecoveryProbe() {
				service.reportRuntimeHealth(ctx, playback, p115account.RuntimeHealthProbeInconclusive)
			}
		}()
	}
	finishPreparation(ctx)
	finishSource := measureStage(ctx, "sourceResolve")
	readCtx, cancelRead := service.sourcePathContext(ctx)
	sourceFile, err := service.provider.ResolveFileByPath(readCtx, source.Credential, request.SourceFile)
	err = sourceReadResult(ctx, readCtx, err)
	cancelRead()
	finishSource()
	if err != nil {
		return RedirectCandidate{}, service.reportProviderFailure(ctx, source, failureOperationResolveSourcePath, err)
	}
	sha1Value, err := validateSourceFile(sourceFile)
	if err != nil {
		// A malformed file identity cannot establish an account-wide failure.
		return RedirectCandidate{}, withFailureContext(err, FailureContext{ProviderOperation: failureOperationResolveSourcePath})
	}
	defer func() {
		// Finish source recovery even when an unrelated downstream step refuses
		// playback. Wait until all source reads finish so a later source failure
		// is not hidden by advancing the account's optimistic-lock version.
		if !InspectFailure(resolveErr).sourceHealthFailed {
			service.reportRuntimeHealth(ctx, source, p115account.RuntimeHealthSucceeded)
		}
	}()
	query := p115integration.FileQuery{SHA1: sha1Value, Size: sourceFile.Size, ParentID: playback.TargetParentID}
	targetGenKey := targetGenerationKey{
		playbackAccountID: playback.Credential.AccountID,
		sha1:              sha1Value,
		size:              sourceFile.Size,
		targetParentID:    playback.TargetParentID,
	}
	genBefore := service.targetGenerations.generation(targetGenKey)

	target, found, err := service.searchTarget(ctx, playback, query)
	if err != nil {
		return RedirectCandidate{}, err
	}
	if found {
		return service.issueTarget(ctx, playback, *target, request, quota, "", true)
	}

	finishLock := measureStage(ctx, "lockWait")
	lock, err := service.locker.Acquire(ctx, playback.Credential.AccountID, sha1Value, sourceFile.Size)
	finishLock()
	if err != nil {
		return RedirectCandidate{}, fmt.Errorf("%w: acquire", ErrLockUnavailable)
	}
	released := false
	defer func() {
		if !released {
			if releaseErr := lock.Release(ctx); releaseErr != nil {
				logging.InfoCtx(ctx, "[DirectPlay] 释放 transfer lock 失败 playbackAccountId=%s errorType=%T", playback.Credential.AccountID, releaseErr)
			}
		}
	}()

	recheckTarget := taskLockWaited(lock) || service.targetGenerations.generation(targetGenKey) != genBefore
	failureKey := sourceFailureBackoffKey(source, playback, *sourceFile, request)
	lockedTarget, taskID, preexisting, err := service.resolveUnderLock(ctx, source, playback, *sourceFile, query, quota, request.AuthorizeTransfer, failureKey, recheckTarget, targetGenKey)
	if err != nil {
		return RedirectCandidate{}, err
	}
	if err := lock.Release(ctx); err != nil {
		return RedirectCandidate{}, fmt.Errorf("%w: release", ErrLockUnavailable)
	}
	released = true
	return service.issueTarget(ctx, playback, lockedTarget, request, quota, taskID, preexisting)
}

// 车队播放与清理可能并行，复用文件须先登记保护，非车队仍只在成功取链后刷新访问。
func (service *Service) issueTarget(ctx context.Context, playback p115account.ActiveAccountCredential, target p115integration.File, request ResolveRequest, quota *transferQuotaContext, taskID string, preexisting bool) (RedirectCandidate, error) {
	shared := quota != nil && quota.route != nil && quota.route.SeatRole != ""
	if preexisting && shared {
		if err := service.touchSucceeded(ctx, playback, target.ID); err != nil {
			return RedirectCandidate{}, err
		}
	}
	candidate, err := service.downloadCandidate(ctx, playback, target, request.ClientUserAgent, taskID, preexisting, request.downloadScope)
	if err != nil {
		return RedirectCandidate{}, err
	}
	if preexisting && !shared {
		if err := service.touchSucceeded(ctx, playback, target.ID); err != nil {
			return RedirectCandidate{}, err
		}
	}
	candidate.targetFileID = target.ID
	finishHealth := observeStep(ctx, "healthUpdate")
	service.reportPlaybackSuccess(ctx, playback, !candidate.downloadCacheHit)
	finishHealth()
	return candidate, nil
}

// loadAccounts resolves the unique active source/playback pair and rejects an
// accidental same-account configuration before any Provider data call.
func (service *Service) loadAccounts(ctx context.Context) (p115account.ActiveAccountCredential, p115account.ActiveAccountCredential, error) {
	source, err := service.accounts.LoadActiveCredentialByRole(ctx, models.P115AccountRoleSource)
	if err != nil {
		return p115account.ActiveAccountCredential{}, p115account.ActiveAccountCredential{}, withFailureContext(
			ErrAccountUnavailable,
			FailureContext{AccountRole: string(models.P115AccountRoleSource)},
		)
	}
	playback, err := service.accounts.LoadActiveCredentialByRole(ctx, models.P115AccountRolePlayback)
	if err != nil {
		return p115account.ActiveAccountCredential{}, p115account.ActiveAccountCredential{}, withFailureContext(
			ErrAccountUnavailable,
			FailureContext{AccountRole: string(models.P115AccountRolePlayback)},
		)
	}
	if source.ProviderUserID == playback.ProviderUserID || source.Credential.AccountID == playback.Credential.AccountID {
		return p115account.ActiveAccountCredential{}, p115account.ActiveAccountCredential{}, ErrAccountsSame
	}
	if strings.TrimSpace(playback.TargetParentID) == "" {
		return p115account.ActiveAccountCredential{}, p115account.ActiveAccountCredential{}, withFailureContext(
			ErrAccountUnavailable,
			FailureContext{AccountRole: string(models.P115AccountRolePlayback)},
		)
	}
	return source, playback, nil
}

func (service *Service) checkUploadRoute(ctx context.Context, quota *transferQuotaContext) error {
	if quota == nil {
		return nil
	}
	return service.revalidateRoute(ctx, quota.route)
}

func (service *Service) failRouteCheck(ctx context.Context, taskID string, cause error) (p115integration.File, string, bool, error) {
	code := "store_unavailable"
	switch {
	case errors.Is(cause, ErrPlaybackRouteChanged):
		code = "playback_route_changed"
	case errors.Is(cause, context.DeadlineExceeded):
		code = "deadline_exceeded"
	case errors.Is(cause, context.Canceled):
		code = "canceled"
	}
	return service.failTask(ctx, taskID, code, "playback route check failed before upload", cause)
}

// resolveUnderLock repeats target lookup under the content lock when lock
// contention or concurrent target writes occurred, and owns the complete task
// lifecycle only when the target is still absent and current playback intent
// permits creation. Reuse never needs transfer permission.
func (service *Service) resolveUnderLock(
	ctx context.Context,
	source, playback p115account.ActiveAccountCredential,
	sourceFile p115integration.File,
	query p115integration.FileQuery,
	quota *transferQuotaContext,
	authorizeTransfer func() TransferAuthorization,
	failureKey string,
	recheckTarget bool,
	targetGenKey targetGenerationKey,
) (p115integration.File, string, bool, error) {
	var target *p115integration.File
	if recheckTarget {
		var found bool
		var err error
		target, found, err = service.searchTarget(ctx, playback, query)
		if err != nil {
			return p115integration.File{}, "", false, err
		}
		if found {
			return *target, "", true, nil
		}
	}
	// Recheck after both the lock wait and target lookup, before consuming quota
	// or beginning any task, preID read or retained Provider write.
	authorization := TransferAuthorization{}
	if authorizeTransfer != nil {
		authorization = authorizeTransfer()
	}
	if !authorization.Allowed {
		logging.InfoCtx(ctx, "[DirectPlay] 跳过新增转存 code=playback_intent_required playbackAccountId=%s", playback.Credential.AccountID)
		return p115integration.File{}, "", false, ErrPlaybackIntentRequired
	}
	if err := service.cachedSourceFailure(ctx, failureKey, source, sourceFile); err != nil {
		return p115integration.File{}, "", false, err
	}
	scopes, scopeErr := service.compatibilityQuotaScopes(quota, playback, authorization.CompatibilityLimits)
	if scopeErr != nil {
		return p115integration.File{}, "", false, scopeErr
	}
	if quota != nil {
		if err := service.checkUploadRoute(ctx, quota); err != nil {
			return p115integration.File{}, "", false, err
		}
		quota.AdditionalScopes = scopes
	}

	now := service.now().UTC()
	transferAttemptID := ""
	var initiator *string
	releasePending := false
	if quota != nil {
		var err error
		transferAttemptID, err = newTransferAttemptID()
		if err != nil {
			return p115integration.File{}, "", false, ErrStoreUnavailable
		}
		dayStart, dayEnd := p115quota.DayWindow(now, service.businessTimezone)
		finishQuota := observeStep(ctx, "transferAdmission")
		reservation, err := service.transferQuotas.ReserveTransfer(ctx, p115quota.TransferReserveRequest{
			UserID: quota.UserID, AttemptID: transferAttemptID,
			HourlyLimit: quota.HourlyLimit, DailyLimit: quota.DailyLimit, DayStart: dayStart, DayEnd: dayEnd,
			AdditionalScopes: quota.AdditionalScopes,
		}, now)
		finishQuota()
		quota.Checked = true
		quota.Usage = reservation.Usage
		quota.UsageAvailable = err == nil || errors.Is(err, p115quota.ErrTransferQuotaExceeded) || errors.Is(err, p115quota.ErrCompatibilityQuotaExceeded)
		if err != nil {
			return p115integration.File{}, "", false, mapTransferQuotaError(err)
		}
		if !reservation.Created {
			return p115integration.File{}, "", false, ErrRedisUnavailable
		}
		// 记录实际发起转存的用户，共享账号下的后续播放不改变任务归属。
		if userID := strings.TrimSpace(quota.UserID); userID != "" {
			initiator = &userID
		}
		releasePending = true
		defer func() {
			if releasePending {
				service.releaseTransferReservations(ctx, quota, transferAttemptID)
			}
		}()
	}
	finishTask := observeStep(ctx, "taskBegin")
	task, err := service.store.BeginAttempt(ctx, beginAttemptInput{
		UserID:          initiator,
		SourceAccountID: source.Credential.AccountID, PlaybackAccountID: playback.Credential.AccountID,
		SHA1: query.SHA1, Size: query.Size, FileName: sourceFile.Name,
		TargetParentID: playback.TargetParentID, StartedAt: now,
	})
	finishTask()
	if err != nil {
		return p115integration.File{}, "", false, fmt.Errorf("%w: begin", ErrStoreUnavailable)
	}
	logging.InfoCtx(ctx, "[DirectPlay] transfer task 开始 taskId=%s sourceAccountId=%s playbackAccountId=%s size=%d",
		task.ID, source.Credential.AccountID, playback.Credential.AccountID, sourceFile.Size)

	if err := service.markStatus(ctx, task.ID, models.PlaybackTransferTaskStatusInitializing); err != nil {
		return p115integration.File{}, "", false, err
	}
	preIDRange := boundedRange(sourceFile.Size)
	preIDHash, err := service.sourcePreID(ctx, source, sourceFile)
	if err != nil {
		file, id, preexisting, failure := service.failTask(ctx, task.ID, "preid_failed", "source preID range failed", service.reportProviderFailure(ctx, source, failureOperationHashSourcePreID, err))
		service.rememberSourceFailure(ctx, failureKey, err, failure, source, sourceFile)
		return file, id, preexisting, failure
	}
	preID, err := validateRangeHash(preIDHash, preIDRange)
	if err != nil {
		return service.failTask(ctx, task.ID, "preid_invalid", "source preID range invalid", withFailureContext(err, FailureContext{ProviderOperation: failureOperationHashSourcePreID}))
	}

	uploadRequest := p115integration.RapidUploadRequest{
		FileName: sourceFile.Name, SHA1: query.SHA1, Size: query.Size,
		TargetParentID: playback.TargetParentID, PreID: preID,
	}
	// preID 和挑战读取可能耗时，实际写入车主网盘前分别核对权限。
	if err := service.checkUploadRoute(ctx, quota); err != nil {
		return service.failRouteCheck(ctx, task.ID, err)
	}
	finishUpload := measureStage(ctx, "rapidUpload")
	result, err := service.provider.InitRapidUpload(ctx, playback.Credential, uploadRequest)
	finishUpload()
	if err != nil {
		return service.failTask(ctx, task.ID, providerFailureCode(err), "rapid upload initialization failed", service.reportProviderFailure(ctx, playback, failureOperationRapidUpload, err))
	}
	if result.Status == p115integration.RapidUploadRangeChallenge {
		if !validChallenge(result.Challenge, sourceFile.Size) {
			return service.failTask(ctx, task.ID, "challenge_invalid", "rapid upload challenge invalid", ErrProviderProtocol)
		}
		if err := service.markStatus(ctx, task.ID, models.PlaybackTransferTaskStatusChallenging); err != nil {
			return p115integration.File{}, "", false, err
		}
		finishChallenge := measureStage(ctx, "challenge")
		challengeHash, hashErr := service.provider.HashFileRange(ctx, source.Credential, p115integration.FileRangeRequest{
			File: sourceFile, Range: result.Challenge.Range,
		})
		hashErr = sourceReadResult(ctx, ctx, hashErr)
		finishChallenge()
		if hashErr != nil {
			return service.failTask(ctx, task.ID, "challenge_failed", "rapid upload challenge range failed", service.reportProviderFailure(ctx, source, failureOperationHashSourceChallenge, hashErr))
		}
		signValue, hashErr := validateRangeHash(challengeHash, result.Challenge.Range)
		if hashErr != nil {
			return service.failTask(ctx, task.ID, "challenge_invalid", "rapid upload challenge range invalid", withFailureContext(hashErr, FailureContext{ProviderOperation: failureOperationHashSourceChallenge}))
		}
		uploadRequest.SignKey = result.Challenge.SignKey
		uploadRequest.SignValue = signValue
		if err := service.store.IncrementAttempt(ctx, task.ID, service.now().UTC()); err != nil {
			return p115integration.File{}, "", false, fmt.Errorf("%w: increment_attempt", ErrStoreUnavailable)
		}
		if err := service.markStatus(ctx, task.ID, models.PlaybackTransferTaskStatusInitializing); err != nil {
			return p115integration.File{}, "", false, err
		}
		if err := service.checkUploadRoute(ctx, quota); err != nil {
			return service.failRouteCheck(ctx, task.ID, err)
		}
		finishUpload = measureStage(ctx, "rapidUpload")
		result, err = service.provider.InitRapidUpload(ctx, playback.Credential, uploadRequest)
		finishUpload()
		if err != nil {
			return service.failTask(ctx, task.ID, providerFailureCode(err), "rapid upload retry failed", service.reportProviderFailure(ctx, playback, failureOperationRapidUploadRetry, err))
		}
		if result.Status == p115integration.RapidUploadRangeChallenge {
			return service.failTask(ctx, task.ID, "repeated_challenge", "rapid upload repeated challenge", ErrProviderProtocol)
		}
	}

	switch result.Status {
	case p115integration.RapidUploadReused:
	case p115integration.RapidUploadOrdinaryUploadRequired:
		return service.failTask(ctx, task.ID, "ordinary_upload_required", "ordinary upload is disabled", ErrRapidUploadUnavailable)
	default:
		// 秒传业务拒绝通过结果状态返回，仍需传递脱敏诊断并归还探测租约。
		operation := failureOperationRapidUpload
		if uploadRequest.SignKey != "" {
			operation = failureOperationRapidUploadRetry
		}
		failure := withFailureContext(ErrRapidUploadUnavailable, FailureContext{
			ProviderOperation: operation, ProviderDetail: result.RejectionDetail, probeInconclusive: true,
		})
		return service.failTask(ctx, task.ID, "provider_rejected", "rapid upload rejected", failure)
	}
	// 115 has already retained the file once rapid upload reports reuse. From
	// here on, client cancellation or lease loss must not abort verification:
	// aborting would refund pending quota while later requests reuse the file
	// as preexisting, so the transfer would never be charged.
	verifyCtx, cancelVerify := context.WithTimeout(context.WithoutCancel(ctx), providerReusedVerifyTimeout)
	defer cancelVerify()
	if err := service.markStatus(verifyCtx, task.ID, models.PlaybackTransferTaskStatusVerifying); err != nil {
		return p115integration.File{}, "", false, err
	}
	finishVerify := measureStage(verifyCtx, "targetVerify")
	target, err = service.provider.FindTargetFile(verifyCtx, playback.Credential, query)
	finishVerify()
	if err != nil {
		return service.failTask(verifyCtx, task.ID, "target_verify_failed", "target verification failed", service.reportProviderFailure(verifyCtx, playback, failureOperationVerifyPlaybackTarget, err))
	}
	if !validTargetFile(target, query) {
		return service.failTask(verifyCtx, task.ID, "target_invalid", "target verification invalid", ErrTargetUnavailable)
	}
	service.targetGenerations.bump(targetGenKey)
	if quota != nil {
		// After Provider success, preserve pending on bookkeeping failure so its
		// original five-minute TTL remains the only automatic release path.
		releasePending = false
		finishCommit := measureStage(ctx, "transferCommit")
		commit, commitErr := service.commitTransferWithRetry(ctx, quota.UserID, transferAttemptID, quota.AdditionalScopes...)
		finishCommit()
		if commitErr != nil {
			logging.InfoCtx(ctx, "[DirectPlay] level=warn code=transfer_quota_commit_failed userId=%q taskId=%q playbackAccountId=%q usageAvailable=false errorType=%T",
				quota.UserID, task.ID, playback.Credential.AccountID, commitErr)
			return service.failTask(ctx, task.ID, "transfer_quota_commit_failed", "transfer quota success bookkeeping failed", ErrTransferQuotaCommitFailed)
		}
		logging.InfoCtx(ctx, "[DirectPlay] level=info code=transfer_quota_committed userId=%q taskId=%q playbackAccountId=%q added=%t pendingExpiredBeforeCommit=%t transferPending=%d transferHourlyUsed=%d transferDailyUsed=%d",
			quota.UserID, task.ID, playback.Credential.AccountID, commit.Added, commit.PendingExpiredBeforeCommit,
			commit.Usage.Pending, commit.Usage.HourlyUsed, commit.Usage.DailyUsed)
		if commit.PendingExpiredBeforeCommit {
			logging.InfoCtx(ctx, "[DirectPlay] code=transfer_pending_expired_before_commit userId=%s", quota.UserID)
		}
		quota.Usage = commit.Usage
	}
	completedAt := service.now().UTC()
	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), taskTerminalWriteTimeout)
	defer cancelPersist()
	if err := service.store.MarkSucceeded(persistCtx, task.ID, *target, completedAt); err != nil {
		return p115integration.File{}, "", false, fmt.Errorf("%w: mark_succeeded", ErrStoreUnavailable)
	}
	logging.InfoCtx(ctx, "[DirectPlay] transfer task 成功 taskId=%s playbackAccountId=%s size=%d", task.ID, playback.Credential.AccountID, sourceFile.Size)
	return *target, task.ID, false, nil
}

func newTransferAttemptID() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return hex.EncodeToString(random), nil
}

// releaseTransferReservation refunds failed attempts independently of request
// cancellation; Redis failures leave the original pending TTL to reclaim usage.
func (service *Service) releaseTransferReservation(ctx context.Context, userID, scopeID, attemptID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reservationReleaseTimeout)
	defer cancel()
	if _, err := service.transferQuotas.ReleaseTransfer(ctx, scopeID, attemptID, service.now().UTC()); err != nil {
		logging.InfoCtx(ctx, "[DirectPlay] level=warn code=transfer_quota_release_failed userId=%q errorType=%T", userID, err)
	}
}

// commitTransferWithRetry commits total and sublimit successes atomically under
// the same independent bounded budget, preserving late Provider success.
func (service *Service) commitTransferWithRetry(ctx context.Context, userID, attemptID string, scopes ...p115quota.TransferQuotaScope) (p115quota.TransferCommitResult, error) {
	budget := service.transferCommitBudget
	if budget <= 0 {
		budget = transferCommitTimeout
	}
	retryInterval := service.transferRetryInterval
	if retryInterval <= 0 {
		retryInterval = transferCommitRetryInterval
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()
	for {
		now := service.now().UTC()
		dayStart, dayEnd := p115quota.DayWindow(now, service.businessTimezone)
		result, err := service.transferQuotas.CommitTransfer(ctx, p115quota.TransferCommitRequest{
			UserID: userID, AttemptID: attemptID, DayStart: dayStart, DayEnd: dayEnd,
			AdditionalScopes: scopes,
		}, now)
		if err == nil {
			return result, nil
		}
		if ctx.Err() != nil {
			return p115quota.TransferCommitResult{}, ErrTransferQuotaCommitFailed
		}
		timer := time.NewTimer(retryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return p115quota.TransferCommitResult{}, ErrTransferQuotaCommitFailed
		case <-timer.C:
		}
	}
}

func mapTransferQuotaError(err error) error {
	if errors.Is(err, p115quota.ErrCompatibilityQuotaExceeded) {
		return ErrCompatibilityQuotaExceeded
	}
	if errors.Is(err, p115quota.ErrTransferQuotaExceeded) {
		return ErrTransferQuotaExceeded
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return ErrRedisUnavailable
}

// searchTarget accepts only one exact file in the configured playback parent.
func (service *Service) searchTarget(ctx context.Context, account p115account.ActiveAccountCredential, query p115integration.FileQuery) (*p115integration.File, bool, error) {
	finishSearch := measureStage(ctx, "targetSearch")
	files, err := service.provider.SearchBySHA1(ctx, account.Credential, query)
	finishSearch()
	if err != nil {
		return nil, false, service.reportProviderFailure(ctx, account, failureOperationSearchPlaybackTarget, err)
	}
	if len(files) > 1 {
		return nil, false, ErrProviderProtocol
	}
	if len(files) == 0 {
		return nil, false, nil
	}
	if !validTargetFile(&files[0], query) {
		return nil, false, ErrProviderProtocol
	}
	return &files[0], true, nil
}

// fetchDownloadCandidate validates the client-visible HeaderMode before returning
// the short-lived URL; it never persists or logs that URL.
func (service *Service) fetchDownloadCandidate(
	ctx context.Context,
	account p115account.ActiveAccountCredential,
	target p115integration.File,
	userAgent, taskID string,
	preexisting bool,
) (RedirectCandidate, error) {
	finishDownload := measureStage(ctx, "downloadURL")
	download, err := service.provider.GetDownloadURL(ctx, account.Credential, p115integration.DownloadURLRequest{
		PickCode: target.PickCode, UserAgent: userAgent,
	})
	finishDownload()
	if err != nil {
		return RedirectCandidate{}, service.reportProviderFailure(ctx, account, failureOperationGetDownloadURL, err)
	}
	if download.URL == "" || !download.ExpiresAt.After(service.now().UTC()) || download.ConcurrentOpenLimit < 0 {
		return RedirectCandidate{}, withFailureContext(ErrFileUnavailable, FailureContext{ProviderOperation: failureOperationGetDownloadURL})
	}
	if download.HeaderMode != p115integration.DownloadHeadersNone &&
		download.HeaderMode != p115integration.DownloadHeadersSameUserAgent {
		return RedirectCandidate{}, ErrDownloadIncompatible
	}
	return RedirectCandidate{
		URL: download.URL, ExpiresAt: download.ExpiresAt, HeaderMode: download.HeaderMode,
		ConcurrentOpenLimit: download.ConcurrentOpenLimit, TaskID: taskID, Preexisting: preexisting,
	}, nil
}

// reportProviderFailure 记录脱敏故障与被拒主机名，仅将账号级失败交给健康状态机。
func (service *Service) reportProviderFailure(
	ctx context.Context,
	account p115account.ActiveAccountCredential,
	operation string,
	providerErr error,
) error {
	providerDetail := p115integration.InspectFailureDetail(providerErr)
	if fields := providerDetail.LogFields(); len(fields) > 0 {
		logging.InfoCtx(ctx, "[DirectPlay] code=provider_operation_failed accountId=%s operation=%s %s", account.Credential.AccountID, operation, strings.Join(fields, " "))
	}
	// Request budgets and lease cancellation do not diagnose Provider health.
	if ctx.Err() != nil {
		providerErr = ctx.Err()
	}
	mapped := mapProviderFailure(operation, providerErr)
	detail := InspectFailure(mapped)
	detail.ProviderDetail = p115integration.InspectFailureDetail(providerErr)
	outcome, report := runtimeHealthOutcome(operation, providerErr)
	detail.probeInconclusive = !report && (errors.Is(providerErr, p115integration.ErrProviderUnavailable) ||
		errors.Is(providerErr, p115integration.ErrProviderRejected))
	// 源片段中断或拒绝后，不能用先前的路径解析成功判定账号已恢复。
	detail.sourceHealthFailed = account.Role == models.P115AccountRoleSource && (report || detail.probeInconclusive)
	if report {
		service.reportRuntimeHealth(ctx, account, outcome)
	}
	return withFailureContext(mapped, detail)
}

// reportPlaybackSuccess recovers playback accounts only after a fresh download
// endpoint call; a cached URL cannot prove that the account has recovered.
func (service *Service) reportPlaybackSuccess(ctx context.Context, playback p115account.ActiveAccountCredential, playbackObserved bool) {
	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), accountHealthWriteTimeout)
	defer cancelPersist()
	if playbackObserved {
		service.reportRuntimeHealthWithContext(persistCtx, playback, p115account.RuntimeHealthSucceeded)
	}
}

// reportRuntimeHealth persists a bounded account outcome without changing the
// redirect/fallback result when the health side effect is stale or unavailable.
func (service *Service) reportRuntimeHealth(ctx context.Context, account p115account.ActiveAccountCredential, outcome p115account.RuntimeHealthOutcome) {
	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), accountHealthWriteTimeout)
	defer cancelPersist()
	service.reportRuntimeHealthWithContext(persistCtx, account, outcome)
}

// reportRuntimeHealthWithContext shares one bounded write budget across all
// account outcomes emitted by the same DirectPlay result.
func (service *Service) reportRuntimeHealthWithContext(
	persistCtx context.Context,
	account p115account.ActiveAccountCredential,
	outcome p115account.RuntimeHealthOutcome,
) {
	if err := service.accounts.ReportRuntimeHealth(persistCtx, account, outcome); err != nil {
		if errors.Is(err, p115account.ErrRuntimeStateChanged) {
			logging.InfoCtx(persistCtx, "[DirectPlay] 账号运行期健康结果已过期 accountId=%s role=%s outcome=%s",
				account.Credential.AccountID, account.Role, outcome)
			return
		}
		logging.InfoCtx(persistCtx, "[DirectPlay] 账号运行期健康回写失败 accountId=%s role=%s outcome=%s errorType=%T",
			account.Credential.AccountID, account.Role, outcome, err)
	}
}

// 仅明确的账号级信号影响运行期健康。普通传输故障与业务拒绝仍按请求回退。
func runtimeHealthOutcome(operation string, err error) (p115account.RuntimeHealthOutcome, bool) {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "", false
	case errors.Is(err, p115integration.ErrFileUnavailable):
		return "", false
	case errors.Is(err, p115integration.ErrSourceDirectoryTimeout), errors.Is(err, ErrSourceReadTimeout),
		errors.Is(err, p115integration.ErrSourceRangeTimeout),
		errors.Is(err, p115integration.ErrDataPlaneQueueLimited),
		errors.Is(err, p115integration.ErrProxyConfigUnavailable):
		return "", false
	case errors.Is(err, p115integration.ErrCredentialRejected):
		return p115account.RuntimeHealthCredentialRejected, true
	case errors.Is(err, p115integration.ErrProviderRateLimited):
		return p115account.RuntimeHealthProviderRateLimited, true
	case errors.Is(err, p115integration.ErrProviderRiskControl):
		return p115account.RuntimeHealthProviderRiskControl, true
	case errors.Is(err, p115integration.ErrProviderProtocol):
		if operation == failureOperationResolveSourcePath || operation == failureOperationHashSourcePreID || operation == failureOperationHashSourceChallenge {
			return "", false
		}
		return p115account.RuntimeHealthProviderProtocol, true
	default:
		return "", false
	}
}

// markStatus persists one non-terminal task transition using the request context.
func (service *Service) markStatus(ctx context.Context, taskID string, status models.PlaybackTransferTaskStatus) error {
	if err := service.store.MarkStatus(ctx, taskID, status, service.now().UTC()); err != nil {
		return fmt.Errorf("%w: mark_status", ErrStoreUnavailable)
	}
	return nil
}

func (service *Service) touchSucceeded(ctx context.Context, playback p115account.ActiveAccountCredential, fileID string) error {
	finish := observeStep(ctx, "accessTouch")
	defer finish()
	if err := service.store.TouchSucceeded(ctx, playback.Credential.AccountID, playback.TargetParentID, fileID, service.now().UTC()); err != nil {
		if errors.Is(err, ErrTargetUnavailable) {
			return ErrTargetUnavailable
		}
		return fmt.Errorf("%w: touch", ErrStoreUnavailable)
	}
	return nil
}

// failTask uses an independent bounded context so request cancellation does
// not leave an avoidable active task behind.
func (service *Service) failTask(
	ctx context.Context,
	taskID, code, message string,
	cause error,
) (p115integration.File, string, bool, error) {
	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), taskTerminalWriteTimeout)
	defer cancelPersist()
	if err := service.store.MarkFailed(persistCtx, taskID, code, message, service.now().UTC()); err != nil {
		// Preserve the failed provider operation: a persistence failure must
		// not turn a failed source probe into a successful health observation.
		return p115integration.File{}, "", false, withFailureContext(fmt.Errorf("%w: mark_failed", ErrStoreUnavailable), InspectFailure(cause))
	}
	logging.InfoCtx(ctx, "[DirectPlay] transfer task 失败 taskId=%s code=%s", taskID, code)
	return p115integration.File{}, "", false, cause
}

func validateResolveRequest(request ResolveRequest) error {
	if strings.TrimSpace(request.SourceFile.RootID) == "" ||
		strings.TrimSpace(request.SourceFile.RelativePath) == "" || !validClientUserAgent(request.ClientUserAgent) {
		return ErrInvalidRequest
	}
	return nil
}

func validClientUserAgent(value string) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed != "" && trimmed == value && utf8.ValidString(value) &&
		len(value) <= maxDirectPlayClientUserAgent && !strings.ContainsAny(value, "\r\n")
}

func mapMediaPath(embyPathPrefix, sourceRootID, mediaPath string) (p115integration.FilePathQuery, error) {
	if !validAbsoluteMediaPath(embyPathPrefix, maxDirectPlayMediaPath) ||
		!validAbsoluteMediaPath(mediaPath, maxDirectPlayMediaPath) ||
		!validSourceRootID(sourceRootID) || !strings.HasPrefix(mediaPath, embyPathPrefix+"/") {
		return p115integration.FilePathQuery{}, ErrPathNotMapped
	}
	relativePath := strings.TrimPrefix(mediaPath, embyPathPrefix+"/")
	if !validRelativeMediaPath(relativePath) {
		return p115integration.FilePathQuery{}, ErrPathNotMapped
	}
	return p115integration.FilePathQuery{RootID: sourceRootID, RelativePath: relativePath}, nil
}

func validRelativeMediaPath(value string) bool {
	if value == "" || len(value) > maxMappedRelativePath || strings.HasPrefix(value, "/") {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "" || segment == "." || segment == ".." || len(segment) > maxMappedPathSegment {
			return false
		}
	}
	return true
}

func validSourceRootID(value string) bool {
	parsed, err := strconv.ParseUint(value, 10, 64)
	return err == nil && strconv.FormatUint(parsed, 10) == value && len(value) <= 64
}

func validAbsoluteMediaPath(value string, maxLength int) bool {
	if !utf8.ValidString(value) || value == "/" || len(value) > maxLength ||
		!strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") ||
		strings.ContainsAny(value, "\\\x00\r\n") {
		return false
	}
	for _, segment := range strings.Split(strings.TrimPrefix(value, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func validateSourceFile(file *p115integration.File) (string, error) {
	if file == nil || file.IsDirectory || file.Size <= 0 ||
		strings.TrimSpace(file.ID) == "" || strings.TrimSpace(file.PickCode) == "" ||
		strings.TrimSpace(file.ParentID) == "" || strings.TrimSpace(file.Name) == "" {
		return "", ErrProviderProtocol
	}
	sha1Value, err := normalizeSHA1(file.SHA1)
	if err != nil {
		return "", ErrProviderProtocol
	}
	return sha1Value, nil
}

func validTargetFile(file *p115integration.File, query p115integration.FileQuery) bool {
	if file == nil || file.IsDirectory || file.Size != query.Size || file.ParentID != query.ParentID ||
		strings.TrimSpace(file.ID) == "" || strings.TrimSpace(file.PickCode) == "" {
		return false
	}
	sha1Value, err := normalizeSHA1(file.SHA1)
	return err == nil && sha1Value == query.SHA1
}

func validChallenge(challenge *p115integration.RapidUploadChallenge, fileSize int64) bool {
	if challenge == nil || challenge.Range.Start < 0 || challenge.Range.End < challenge.Range.Start ||
		challenge.Range.End >= fileSize {
		return false
	}
	signKey := strings.TrimSpace(challenge.SignKey)
	return signKey != "" && len(signKey) <= 4096 && !strings.ContainsAny(signKey, "\r\n")
}

func boundedRange(size int64) p115integration.ByteRange {
	end := size - 1
	if end >= directPlayPreIDBytes {
		end = directPlayPreIDBytes - 1
	}
	return p115integration.ByteRange{Start: 0, End: end}
}

func validateRangeHash(result p115integration.FileRangeHash, byteRange p115integration.ByteRange) (string, error) {
	expectedBytes := byteRange.End - byteRange.Start + 1
	sha1Value, err := normalizeSHA1(result.SHA1)
	if err != nil || result.BytesRead != expectedBytes {
		return "", ErrProviderProtocol
	}
	return sha1Value, nil
}

func normalizeSHA1(value string) (string, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if len(value) != 40 {
		return "", ErrProviderProtocol
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", ErrProviderProtocol
	}
	return value, nil
}

// mapProviderFailure exposes a stable fallback category while preserving the
// failed operation. Known file sentinels map separately; a protocol fallback
// reason alone does not imply that runtimeHealthOutcome reports account error.
func mapProviderFailure(operation string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case errors.Is(err, p115integration.ErrFileUnavailable), errors.Is(err, p115integration.ErrDownloadURLExpired):
		return withFailureContext(ErrFileUnavailable, FailureContext{ProviderOperation: operation})
	case errors.Is(err, ErrSourceReadTimeout), errors.Is(err, p115integration.ErrSourceDirectoryTimeout), errors.Is(err, p115integration.ErrSourceRangeTimeout):
		return withFailureContext(ErrSourceReadTimeout, FailureContext{ProviderOperation: operation})
	case errors.Is(err, p115integration.ErrCredentialRejected):
		return withFailureContext(ErrAccountUnavailable, FailureContext{ProviderOperation: operation})
	case errors.Is(err, p115integration.ErrProviderUnavailable),
		errors.Is(err, p115integration.ErrProviderRateLimited),
		errors.Is(err, p115integration.ErrProviderRiskControl),
		errors.Is(err, p115integration.ErrDataPlaneQueueLimited):
		return withFailureContext(ErrProviderUnavailable, FailureContext{ProviderOperation: operation})
	case errors.Is(err, p115integration.ErrDownloadURLIncompatible):
		return withFailureContext(ErrDownloadIncompatible, FailureContext{ProviderOperation: operation})
	case errors.Is(err, p115integration.ErrTargetFileNotVisible), errors.Is(err, p115integration.ErrTargetFileAmbiguous):
		return withFailureContext(ErrTargetUnavailable, FailureContext{ProviderOperation: operation})
	default:
		return withFailureContext(ErrProviderProtocol, FailureContext{ProviderOperation: operation})
	}
}

// providerFailureCode stores only fixed failure labels in transfer task history.
func providerFailureCode(err error) string {
	switch {
	case errors.Is(err, p115integration.ErrFileUnavailable):
		return "file_unavailable"
	case errors.Is(err, p115integration.ErrCredentialRejected):
		return "credential_rejected"
	case errors.Is(err, p115integration.ErrProviderUnavailable):
		return "provider_unavailable"
	case errors.Is(err, p115integration.ErrProviderRateLimited):
		return "provider_rate_limited"
	case errors.Is(err, p115integration.ErrProviderRiskControl):
		return "provider_risk_control"
	case errors.Is(err, p115integration.ErrDataPlaneQueueLimited):
		return "data_plane_queue_limited"
	case errors.Is(err, p115integration.ErrSourceRangeTimeout):
		return "source_range_timeout"
	case errors.Is(err, p115integration.ErrSourceDirectoryTimeout), errors.Is(err, ErrSourceReadTimeout):
		return "source_directory_timeout"
	default:
		return "provider_protocol"
	}
}
