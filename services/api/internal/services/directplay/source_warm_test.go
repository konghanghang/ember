package directplay

import (
	"context"
	"sync"
	"testing"
	"time"

	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

const warmFixturePath = "/mnt/cloudNAS/115lifetime/Media/fixture.mkv"

// warmAccounts 在 preID 夹具账号之上补充只读 Peek，并统计是否误用了会租用探测的加载入口。
type warmAccounts struct {
	*preIDAccounts
	mu         sync.Mutex
	peekErr    error
	peeks      int
	acquires   int
	peekSource *p115account.ActiveAccountCredential
}

// PeekActiveCredentialByRole 返回源账号快照或预设错误，不经过半开探测。
func (accounts *warmAccounts) PeekActiveCredentialByRole(ctx context.Context, role models.P115AccountRole) (p115account.ActiveAccountCredential, error) {
	accounts.mu.Lock()
	accounts.peeks++
	peekErr, peekSource := accounts.peekErr, accounts.peekSource
	accounts.mu.Unlock()
	if peekErr != nil {
		return p115account.ActiveAccountCredential{}, peekErr
	}
	if peekSource != nil {
		return *peekSource, nil
	}
	return accounts.preIDAccounts.LoadActiveCredentialByRole(ctx, role)
}

// LoadActiveCredentialByRole 统计起播链路的账号加载次数，预热不得调用。
func (accounts *warmAccounts) LoadActiveCredentialByRole(ctx context.Context, role models.P115AccountRole) (p115account.ActiveAccountCredential, error) {
	accounts.mu.Lock()
	accounts.acquires++
	accounts.mu.Unlock()
	return accounts.preIDAccounts.LoadActiveCredentialByRole(ctx, role)
}

func (accounts *warmAccounts) counts() (int, int) {
	accounts.mu.Lock()
	defer accounts.mu.Unlock()
	return accounts.peeks, accounts.acquires
}

type warmFixture struct {
	*preIDFixture
	accounts *warmAccounts
	finished chan sourceWarmOutcome
	mu       sync.Mutex
	now      time.Time
}

// newWarmFixture 复用 preID 夹具的 Provider、任务表与配额，并提供可推进的时钟和预热完成通知。
func newWarmFixture(t *testing.T) *warmFixture {
	t.Helper()
	base := newPreIDFixture(t)
	fixture := &warmFixture{
		preIDFixture: base,
		accounts:     &warmAccounts{preIDAccounts: base.accounts},
		finished:     make(chan sourceWarmOutcome, 16),
		now:          base.service.now(),
	}
	base.service.accounts = fixture.accounts
	base.service.now = func() time.Time {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		return fixture.now
	}
	base.service.sourceWarmFinished = func(outcome sourceWarmOutcome) { fixture.finished <- outcome }
	return fixture
}

func (fixture *warmFixture) advance(duration time.Duration) {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	fixture.now = fixture.now.Add(duration)
}

func (fixture *warmFixture) await(t *testing.T) sourceWarmOutcome {
	t.Helper()
	select {
	case outcome := <-fixture.finished:
		return outcome
	case <-time.After(5 * time.Second):
		t.Fatal("source warm did not finish")
		return sourceWarmOutcome{}
	}
}

// TestWarmSourceFillsPreIDCacheWithoutPlaybackSideEffects 锁定预热只做源账号只读操作，
// 且随后的真实起播命中预热写入的 preIDCache，不再重复读取源文件前缀。
func TestWarmSourceFillsPreIDCacheWithoutPlaybackSideEffects(t *testing.T) {
	fixture := newWarmFixture(t)

	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected a mapped path")
	}
	outcome := fixture.await(t)
	if outcome.result != "warmed" || outcome.reason != "none" {
		t.Fatalf("outcome = %+v", outcome)
	}
	counts := fixture.provider.snapshot()
	if counts.resolves != 1 || counts.hashes != 1 || counts.searches != 0 || counts.uploads != 0 || counts.verifies != 0 || counts.downloads != 0 {
		t.Fatalf("warm Provider calls = %+v, want only source resolve and preID", counts)
	}
	if peeks, acquires := fixture.accounts.counts(); peeks != 1 || acquires != 0 {
		t.Fatalf("warm account loads peeks=%d acquires=%d", peeks, acquires)
	}
	fixture.accounts.preIDAccounts.mu.Lock()
	health := len(fixture.accounts.preIDAccounts.health)
	fixture.accounts.preIDAccounts.mu.Unlock()
	if health != 0 {
		t.Fatalf("warm reported %d runtime health events", health)
	}
	fixture.store.mu.Lock()
	tasks := len(fixture.store.tasks)
	fixture.store.mu.Unlock()
	if tasks != 0 {
		t.Fatalf("warm created %d transfer tasks", tasks)
	}

	candidate, err := fixture.service.ResolveMediaPath(context.Background(), preIDRequest("user-1"))
	if err != nil || candidate.URL == "" {
		t.Fatalf("ResolveMediaPath() candidate=%t err=%v", candidate.URL != "", err)
	}
	if candidate.Timing.preIDCache != "hit" || fixture.provider.snapshot().hashes != 1 {
		t.Fatalf("playback after warm preIDCache=%q hashes=%d", candidate.Timing.preIDCache, fixture.provider.snapshot().hashes)
	}
}

// TestWarmSourceDeduplicatesRecentPath 锁定成功后的去重窗口：窗口内同一路径不再访问 115，窗口过后才重新受理。
func TestWarmSourceDeduplicatesRecentPath(t *testing.T) {
	fixture := newWarmFixture(t)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("first WarmSource() rejected")
	}
	fixture.await(t)

	if fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() accepted a path inside the success window")
	}
	fixture.advance(sourceWarmSuccessWindow + time.Second)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected a path after the success window")
	}
	if outcome := fixture.await(t); outcome.result != "warmed" {
		t.Fatalf("expired preID cache rewarm outcome = %+v", outcome)
	}
	if counts := fixture.provider.snapshot(); counts.resolves != 2 || counts.hashes != 2 {
		t.Fatalf("Provider calls = %+v, want two warm rounds", counts)
	}
}

// TestWarmSourceReportsCachedPreIDWithoutRead 锁定 preIDCache 已命中时只解析源文件，不再读取源文件前缀。
func TestWarmSourceReportsCachedPreIDWithoutRead(t *testing.T) {
	fixture := newWarmFixture(t)
	if _, err := fixture.service.ResolveMediaPath(context.Background(), preIDRequest("user-1")); err != nil {
		t.Fatalf("ResolveMediaPath() error = %v", err)
	}

	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected")
	}
	if outcome := fixture.await(t); outcome.result != "cached" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if counts := fixture.provider.snapshot(); counts.hashes != 1 || counts.resolves != 2 {
		t.Fatalf("Provider calls = %+v", counts)
	}
}

// TestWarmSourceDropsWhenBusyOrInFlight 锁定全局并发上限与执行中去重：满额时丢弃而不排队。
func TestWarmSourceDropsWhenBusyOrInFlight(t *testing.T) {
	fixture := newWarmFixture(t)
	entered, release := make(chan struct{}, sourceWarmConcurrency), make(chan struct{})
	fixture.provider.hash = func(ctx context.Context, _ int, request p115.FileRangeRequest) (p115.FileRangeHash, error) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return p115.FileRangeHash{}, ctx.Err()
		}
		return preIDHash(request), nil
	}
	paths := []string{warmFixturePath, "/mnt/cloudNAS/115lifetime/Media/second.mkv"}
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: paths[0]}) {
		t.Fatal("first WarmSource() rejected")
	}
	awaitPreIDSignal(t, entered)
	if fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: paths[0]}) {
		t.Fatal("WarmSource() accepted an in-flight path")
	}
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: paths[1]}) {
		t.Fatal("second distinct WarmSource() rejected below the limit")
	}
	if fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: "/mnt/cloudNAS/115lifetime/Media/third.mkv"}) {
		t.Fatal("WarmSource() accepted beyond the concurrency limit")
	}
	close(release)
	fixture.await(t)
	fixture.await(t)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: "/mnt/cloudNAS/115lifetime/Media/third.mkv"}) {
		t.Fatal("WarmSource() still busy after both warms finished")
	}
	fixture.await(t)
}

// TestWarmSourceSkipsInactiveSourceAndRetriesAfterShortWindow 锁定源账号非 active 时不访问 115，
// 只使用短去重窗口。
func TestWarmSourceSkipsInactiveSourceAndRetriesAfterShortWindow(t *testing.T) {
	fixture := newWarmFixture(t)
	fixture.accounts.peekErr = p115account.ErrAccountUnavailable

	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected")
	}
	if outcome := fixture.await(t); outcome.result != "skipped" || outcome.reason != "account_not_active" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if counts := fixture.provider.snapshot(); counts.resolves != 0 || counts.hashes != 0 {
		t.Fatalf("inactive source reached Provider: %+v", counts)
	}
	if _, acquires := fixture.accounts.counts(); acquires != 0 {
		t.Fatalf("inactive warm used probe-leasing loader %d times", acquires)
	}
	if fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() accepted inside the failure window")
	}
	fixture.advance(sourceWarmFailureWindow + time.Second)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected after the failure window")
	}
	fixture.await(t)
}

// TestWarmSourceSkipsUnmappedPathWithoutAccountRead 锁定非 115 映射路径只读取源目录配置，不加载凭证。
func TestWarmSourceSkipsUnmappedPathWithoutAccountRead(t *testing.T) {
	fixture := newWarmFixture(t)

	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: "/mnt/local/Media/fixture.mkv"}) {
		t.Fatal("WarmSource() rejected a valid absolute path")
	}
	if outcome := fixture.await(t); outcome.result != "skipped" || outcome.reason != "path_not_mapped" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if peeks, _ := fixture.accounts.counts(); peeks != 0 {
		t.Fatalf("unmapped path loaded source credential %d times", peeks)
	}
	if fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: "relative/path.mkv"}) {
		t.Fatal("WarmSource() accepted a relative path")
	}
}

// TestWarmSourceFailureLeavesHealthAndCacheUntouched 锁定预热失败不回写账号健康、不写 preIDCache，
// 真实起播仍按原链路重新读取源文件前缀。
func TestWarmSourceFailureLeavesHealthAndCacheUntouched(t *testing.T) {
	fixture := newWarmFixture(t)
	fixture.provider.hash = func(_ context.Context, call int, request p115.FileRangeRequest) (p115.FileRangeHash, error) {
		if call == 1 {
			return p115.FileRangeHash{}, p115.ErrProviderUnavailable
		}
		return preIDHash(request), nil
	}

	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected")
	}
	if outcome := fixture.await(t); outcome.result != "failed" || outcome.reason != "preid_failed" {
		t.Fatalf("outcome = %+v", outcome)
	}
	fixture.accounts.preIDAccounts.mu.Lock()
	health := len(fixture.accounts.preIDAccounts.health)
	fixture.accounts.preIDAccounts.mu.Unlock()
	if health != 0 {
		t.Fatalf("failed warm reported %d runtime health events", health)
	}

	candidate, err := fixture.service.ResolveMediaPath(context.Background(), preIDRequest("user-1"))
	if err != nil || candidate.URL == "" {
		t.Fatalf("ResolveMediaPath() candidate=%t err=%v", candidate.URL != "", err)
	}
	if candidate.Timing.preIDCache != "miss" || fixture.provider.snapshot().hashes != 2 {
		t.Fatalf("playback after failed warm preIDCache=%q hashes=%d", candidate.Timing.preIDCache, fixture.provider.snapshot().hashes)
	}
}

// TestWarmSourceSkipsChangedSourceSnapshot 锁定源目录配置与 active 账号不一致时不访问 115。
func TestWarmSourceSkipsChangedSourceSnapshot(t *testing.T) {
	fixture := newWarmFixture(t)
	changed := fixture.accounts.preIDAccounts.source
	changed.Credential.AccountID = "another-source"
	fixture.accounts.peekSource = &changed

	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected")
	}
	if outcome := fixture.await(t); outcome.result != "skipped" || outcome.reason != "source_changed" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if counts := fixture.provider.snapshot(); counts.resolves != 0 {
		t.Fatalf("changed source reached Provider: %+v", counts)
	}
}

// TestWarmSourceRequiresReadOnlyAccountPeek 锁定账号依赖不支持只读 Peek 时直接不受理，避免退回探测加载。
func TestWarmSourceRequiresReadOnlyAccountPeek(t *testing.T) {
	fixture := newPreIDFixture(t)
	if fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() accepted without a read-only account peek")
	}
	if counts := fixture.provider.snapshot(); counts.resolves != 0 {
		t.Fatalf("Provider calls = %+v", counts)
	}
}

// TestSourceWarmerBoundsRecentEntries 锁定去重表容量上限，防止大量不同路径无限增长。
func TestSourceWarmerBoundsRecentEntries(t *testing.T) {
	var warmer sourceWarmer
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	for i := 0; i < sourceWarmRecentCapacity+10; i++ {
		path := "/media/" + time.Duration(i).String()
		if reason := warmer.admit(path, now); reason != "" {
			t.Fatalf("admit(%d) = %s", i, reason)
		}
		warmer.finish(path, now.Add(sourceWarmSuccessWindow), now)
	}
	if len(warmer.recent) > sourceWarmRecentCapacity || warmer.running != 0 {
		t.Fatalf("recent=%d running=%d", len(warmer.recent), warmer.running)
	}
}

// 生产账号服务必须实现只读 Peek，否则 WarmSource 会静默不受理。
var _ sourceWarmAccountPeeker = (*p115account.Service)(nil)

// busyDataPlaneProvider 模拟源账号令牌桶非空闲，其余操作沿用 preID 夹具。
type busyDataPlaneProvider struct {
	*preIDProvider
	idle bool
}

// DataPlaneIdle 返回预设的源账号数据面空闲状态。
func (provider *busyDataPlaneProvider) DataPlaneIdle(p115.Credential) bool { return provider.idle }

// TestWarmSourceYieldsWhenSourceDataPlaneBusy 锁定源账号数据面繁忙时预热让路，
// 不消耗共享源账号的限流令牌，避免挤占真实起播。
func TestWarmSourceYieldsWhenSourceDataPlaneBusy(t *testing.T) {
	fixture := newWarmFixture(t)
	provider := &busyDataPlaneProvider{preIDProvider: fixture.provider}
	fixture.service.provider = provider

	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected")
	}
	if outcome := fixture.await(t); outcome.result != "skipped" || outcome.reason != "data_plane_busy" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if counts := fixture.provider.snapshot(); counts.resolves != 0 || counts.hashes != 0 {
		t.Fatalf("busy source reached Provider: %+v", counts)
	}

	provider.idle = true
	fixture.advance(sourceWarmFailureWindow + time.Second)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected after the failure window")
	}
	if outcome := fixture.await(t); outcome.result != "warmed" {
		t.Fatalf("idle outcome = %+v", outcome)
	}
}

// 生产 Provider 必须实现数据面空闲检查，否则预热会在源账号繁忙时继续消耗令牌。
var _ sourceWarmDataPlane = (*p115.CookieProvider)(nil)

// backgroundRecordingProvider 记录预热请求是否带后台数据面优先级，并可模拟后台让路。
type backgroundRecordingProvider struct {
	*preIDProvider
	mu          sync.Mutex
	background  []bool
	warmTraceID string
	warmErr     error
	yield       bool
}

// ResolveFileByPath 记录调用方优先级；yield 时按后台让路返回 ErrDataPlaneBusy。
func (provider *backgroundRecordingProvider) ResolveFileByPath(ctx context.Context, credential p115.Credential, query p115.FilePathQuery) (*p115.File, error) {
	provider.mu.Lock()
	provider.background = append(provider.background, p115.BackgroundDataPlane(ctx))
	if p115.BackgroundDataPlane(ctx) {
		provider.warmTraceID = logging.TraceID(ctx)
		provider.warmErr = ctx.Err()
	}
	yield := provider.yield
	provider.mu.Unlock()
	if yield && p115.BackgroundDataPlane(ctx) {
		return nil, p115.ErrDataPlaneBusy
	}
	return provider.preIDProvider.ResolveFileByPath(ctx, credential, query)
}

// TestWarmSourceUsesBackgroundDataPlaneAndYields 锁定预热的每次数据面请求都带后台优先级，
// 让路时记为 data_plane_busy 并只用短去重窗口，正式起播仍按普通优先级执行。
func TestWarmSourceUsesBackgroundDataPlaneAndYields(t *testing.T) {
	fixture := newWarmFixture(t)
	provider := &backgroundRecordingProvider{preIDProvider: fixture.provider, yield: true}
	fixture.service.provider = provider

	ctx, cancel := context.WithCancel(logging.WithTraceID(t.Context(), "warm-test"))
	cancel()
	if !fixture.service.WarmSource(ctx, SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected")
	}
	if outcome := fixture.await(t); outcome.result != "skipped" || outcome.reason != "data_plane_busy" {
		t.Fatalf("outcome = %+v", outcome)
	}
	if provider.warmTraceID != "warm-test" || provider.warmErr != nil {
		t.Fatalf("warm traceId=%q err=%v", provider.warmTraceID, provider.warmErr)
	}
	if _, err := fixture.service.ResolveMediaPath(context.Background(), preIDRequest("user-1")); err != nil {
		t.Fatalf("ResolveMediaPath() error = %v", err)
	}
	provider.mu.Lock()
	background := append([]bool(nil), provider.background...)
	provider.mu.Unlock()
	if len(background) != 2 || !background[0] || background[1] {
		t.Fatalf("background priorities = %v, want warm=true playback=false", background)
	}
	fixture.advance(sourceWarmFailureWindow + time.Second)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected after the failure window")
	}
	fixture.await(t)
}

// TestWarmSourceDedupDoesNotOutliveCachedPreID 锁定命中缓存时去重截止不晚于该 preID 的实际过期时间，
// 缓存过期后预热可重新受理。
func TestWarmSourceDedupDoesNotOutliveCachedPreID(t *testing.T) {
	fixture := newWarmFixture(t)
	if _, err := fixture.service.ResolveMediaPath(context.Background(), preIDRequest("user-1")); err != nil {
		t.Fatalf("ResolveMediaPath() error = %v", err)
	}
	fixture.advance(9 * time.Minute)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected")
	}
	if outcome := fixture.await(t); outcome.result != "cached" {
		t.Fatalf("outcome = %+v", outcome)
	}
	fixture.advance(preIDCacheTTL - 9*time.Minute)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() still deduplicated after the cached preID expired")
	}
	if outcome := fixture.await(t); outcome.result != "warmed" {
		t.Fatalf("rewarm outcome = %+v", outcome)
	}
}
