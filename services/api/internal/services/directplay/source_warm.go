package directplay

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

const (
	sourceWarmConcurrency    = 2
	sourceWarmBudget         = 20 * time.Second
	sourceWarmSuccessWindow  = preIDCacheTTL
	sourceWarmFailureWindow  = time.Minute
	sourceWarmRecentCapacity = 1024
)

// SourceWarmRequest 只携带 PlaybackInfo 中已接受凭证的 Emby 媒体路径，不含用户、会话或播放账号身份。
type SourceWarmRequest struct {
	Path string
}

// sourceWarmAccountPeeker 只读取 active 源账号，预热不得租用冷却期半开探测。
type sourceWarmAccountPeeker interface {
	PeekActiveCredentialByRole(ctx context.Context, role models.P115AccountRole) (p115account.ActiveAccountCredential, error)
}

// sourceWarmDataPlane 报告源账号数据面是否空闲；源账号由所有用户共享限流令牌，预热只在空闲时执行。
type sourceWarmDataPlane interface {
	DataPlaneIdle(credential p115integration.Credential) bool
}

// sourceWarmOutcome 是一次预热的固定结果标签与耗时，只用于日志与去重。
type sourceWarmOutcome struct {
	result        string
	reason        string
	failureFields []string
	sourceResolve time.Duration
	preID         time.Duration
	preIDExpires  time.Time
}

// dedupDeadline 决定同一路径再次受理的时间：预热或命中的 preID 以缓存条目实际过期时间为准，
// 未映射路径用长窗口，其余跳过与失败用短窗口。
func (outcome sourceWarmOutcome) dedupDeadline(now time.Time) time.Time {
	switch {
	case !outcome.preIDExpires.IsZero():
		return outcome.preIDExpires
	case outcome.reason == "path_not_mapped":
		return now.Add(sourceWarmSuccessWindow)
	default:
		return now.Add(sourceWarmFailureWindow)
	}
}

// providerFailureOutcome 将预热中的 Provider 失败归类；后台让路属于本地限流，按跳过处理。
func providerFailureOutcome(outcome sourceWarmOutcome, reason string, err error) sourceWarmOutcome {
	if errors.Is(err, p115integration.ErrDataPlaneBusy) {
		outcome.result, outcome.reason = "skipped", "data_plane_busy"
		return outcome
	}
	outcome.result, outcome.reason = "failed", reason
	outcome.failureFields = p115integration.InspectFailureDetail(err).LogFields()
	return outcome
}

// sourceWarmer 约束预热的全局并发与按路径去重；零值可用，不持有任何凭证、URL 或哈希。
type sourceWarmer struct {
	mu       sync.Mutex
	running  int
	inflight map[string]struct{}
	recent   map[string]time.Time
}

// admit 在并发未满且路径不在执行中或去重窗口内时登记执行，返回空字符串；否则返回丢弃原因。
func (warmer *sourceWarmer) admit(path string, now time.Time) string {
	warmer.mu.Lock()
	defer warmer.mu.Unlock()
	if warmer.inflight == nil {
		warmer.inflight = make(map[string]struct{})
		warmer.recent = make(map[string]time.Time)
	}
	if _, running := warmer.inflight[path]; running {
		return "in_flight"
	}
	if until, found := warmer.recent[path]; found {
		if now.Before(until) {
			return "recent"
		}
		delete(warmer.recent, path)
	}
	if warmer.running >= sourceWarmConcurrency {
		return "busy"
	}
	warmer.inflight[path] = struct{}{}
	warmer.running++
	return ""
}

// finish 释放并发名额并记录去重截止时间；超过容量时先清理过期项，仍超限则随机淘汰。
func (warmer *sourceWarmer) finish(path string, until, now time.Time) {
	warmer.mu.Lock()
	defer warmer.mu.Unlock()
	delete(warmer.inflight, path)
	warmer.running--
	warmer.recent[path] = until
	if len(warmer.recent) <= sourceWarmRecentCapacity {
		return
	}
	for key, until := range warmer.recent {
		if !now.Before(until) {
			delete(warmer.recent, key)
		}
	}
	for key := range warmer.recent {
		if len(warmer.recent) <= sourceWarmRecentCapacity {
			break
		}
		delete(warmer.recent, key)
	}
}

// WarmSource 在后台对源账号执行只读的源文件解析与 preID 读取，填充 preIDCache 并建好 115 接口与 CDN 连接。
// 调用不阻塞；并发满额、路径重复或依赖不支持时直接丢弃并返回 false。预热不访问播放账号、
// 不查目标、不转存、不占用配额与租约，也不回写账号运行期健康。
func (service *Service) WarmSource(ctx context.Context, request SourceWarmRequest) bool {
	if service == nil || service.provider == nil || service.preIDCache == nil ||
		!validAbsoluteMediaPath(request.Path, maxDirectPlayMediaPath) {
		return false
	}
	peeker, ok := service.accounts.(sourceWarmAccountPeeker)
	if !ok {
		return false
	}
	if reason := service.sourceWarms.admit(request.Path, service.now()); reason != "" {
		logging.DebugCtx(ctx, "[DirectPlay] code=source_warm_dropped reason=%s", reason)
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	go service.runSourceWarm(ctx, peeker, request.Path)
	return true
}

// runSourceWarm 以脱离客户端请求的独立预算执行一次预热，并输出唯一的结束日志。
// 每次数据面请求都按后台优先级准入，源账号繁忙时立即让路而不排在正式起播之前。
func (service *Service) runSourceWarm(ctx context.Context, peeker sourceWarmAccountPeeker, path string) {
	ctx, cancel := context.WithTimeout(p115integration.WithBackgroundDataPlane(context.WithoutCancel(ctx)), sourceWarmBudget)
	defer cancel()
	started := time.Now()
	outcome := service.warmSourcePath(ctx, peeker, path)
	now := service.now()
	service.sourceWarms.finish(path, outcome.dedupDeadline(now), now)
	fields := ""
	if len(outcome.failureFields) > 0 {
		fields = " " + strings.Join(outcome.failureFields, " ")
	}
	logging.InfoCtx(ctx, "[DirectPlay] code=source_warm_finished result=%s reason=%s sourceResolveMs=%d preIDMs=%d durationMs=%d%s",
		outcome.result, outcome.reason, outcome.sourceResolve.Milliseconds(), outcome.preID.Milliseconds(),
		time.Since(started).Milliseconds(), fields)
	if service.sourceWarmFinished != nil {
		service.sourceWarmFinished(outcome)
	}
}

// warmSourcePath 按映射、active 源账号、数据面空闲、源文件解析、preID 的顺序执行只读预热。
// 失败只返回固定原因，不调用 reportProviderFailure，因此不会改变账号健康或源失败退避。
func (service *Service) warmSourcePath(ctx context.Context, peeker sourceWarmAccountPeeker, path string) sourceWarmOutcome {
	location, err := service.accounts.LoadEnabledSourceLocation(ctx)
	if err != nil {
		return sourceWarmOutcome{result: "skipped", reason: "source_unavailable"}
	}
	fileQuery, err := mapMediaPath(location.EmbyPathPrefix, location.SourceRootID, path)
	if err != nil {
		return sourceWarmOutcome{result: "skipped", reason: "path_not_mapped"}
	}
	source, err := peeker.PeekActiveCredentialByRole(ctx, models.P115AccountRoleSource)
	if err != nil {
		return sourceWarmOutcome{result: "skipped", reason: "account_not_active"}
	}
	if source.Credential.AccountID != location.AccountID || source.EmbyPathPrefix != location.EmbyPathPrefix ||
		source.SourceRootID != location.SourceRootID {
		return sourceWarmOutcome{result: "skipped", reason: "source_changed"}
	}
	if dataPlane, ok := service.provider.(sourceWarmDataPlane); ok && !dataPlane.DataPlaneIdle(source.Credential) {
		return sourceWarmOutcome{result: "skipped", reason: "data_plane_busy"}
	}

	outcome := sourceWarmOutcome{}
	resolveStarted := time.Now()
	readCtx, cancelRead := service.sourcePathContext(ctx)
	file, err := service.provider.ResolveFileByPath(readCtx, source.Credential, fileQuery)
	cancelRead()
	outcome.sourceResolve = time.Since(resolveStarted)
	if err != nil {
		return providerFailureOutcome(outcome, "source_resolve_failed", err)
	}
	if _, err := validateSourceFile(file); err != nil {
		outcome.result, outcome.reason = "failed", "source_invalid"
		return outcome
	}
	key := preIDKey(source, *file, boundedRange(file.Size))
	if key == "" {
		outcome.result, outcome.reason = "skipped", "cache_unavailable"
		return outcome
	}
	if expiresAt, found := service.preIDCache.expiry(key, service.now()); found {
		outcome.result, outcome.reason, outcome.preIDExpires = "cached", "none", expiresAt
		return outcome
	}
	preIDStarted := time.Now()
	_, err = service.sourcePreID(ctx, source, *file)
	outcome.preID = time.Since(preIDStarted)
	if err != nil {
		return providerFailureOutcome(outcome, "preid_failed", err)
	}
	outcome.result, outcome.reason = "warmed", "none"
	outcome.preIDExpires, _ = service.preIDCache.expiry(key, service.now())
	return outcome
}
