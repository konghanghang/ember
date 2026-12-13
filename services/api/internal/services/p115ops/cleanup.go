package p115ops

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
	"gorm.io/gorm"

	"github.com/konghang/ember/backend/internal/db"
	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

const (
	// cleanupRecentAccessGuard 内保护窗口：最近 24 小时访问过的文件不删，防止删掉长时间 CDN 直连播放中的文件。
	cleanupRecentAccessGuard = 24 * time.Hour
	cleanupCandidateLimit    = 500
	bytesPerGB               = int64(1) << 30
)

// CleanupAccountRef 是设置了容量上限的 playback 账号。
type CleanupAccountRef struct {
	AccountID  string
	CapacityGB int
}

// CleanupCandidate 是一条可能被清理的 Ember 成功转存记录。
type CleanupCandidate struct {
	TaskID         string
	SHA1           string
	Size           int64
	TargetFileID   string
	TargetParentID string
}

type cleanupAccounts interface {
	LoadCleanupCredential(ctx context.Context, accountID string) (p115account.ActiveAccountCredential, error)
	PlaybackAccountBusy(ctx context.Context, account p115account.ActiveAccountCredential) (bool, error)
	ReportRuntimeHealth(ctx context.Context, account p115account.ActiveAccountCredential, outcome p115account.RuntimeHealthOutcome) error
}

type cleanupProvider interface {
	SearchBySHA1(ctx context.Context, credential p115integration.Credential, query p115integration.FileQuery) ([]p115integration.File, error)
	DeleteFile(ctx context.Context, credential p115integration.Credential, fileID string) error
}

type cleanupStore interface {
	ListCleanupAccounts(ctx context.Context) ([]CleanupAccountRef, error)
	TransferUsage(ctx context.Context, accountID, targetParentID string) (int64, error)
	Candidates(ctx context.Context, accountID, targetParentID string, accessedBefore time.Time, limit int) ([]CleanupCandidate, error)
	MarkCleaned(ctx context.Context, taskID string, at time.Time) error
	RecordResult(ctx context.Context, accountID string, at time.Time, deleted int) error
}

// CleanupService 按账号容量上限删除 Ember 转存的最久未访问文件，每日由 cron 串行执行。
type CleanupService struct {
	accounts cleanupAccounts
	provider cleanupProvider
	store    cleanupStore
	now      func() time.Time
}

// NewCleanupService 组装生产清理服务；accounts 需带 Redis 租约，provider 需支持查找与删除。
func NewCleanupService(accounts cleanupAccounts, provider cleanupProvider) *CleanupService {
	return &CleanupService{accounts: accounts, provider: provider, store: &gormCleanupStore{}, now: time.Now}
}

// errStopRun 表示遇到账号级 115 故障或 Redis 不可用，本轮剩余账号全部跳过。
var errStopRun = errors.New("p115 cleanup stopped")

// Run 依次处理所有设置了上限的账号；Redis 不可用或遇到限流/风控等账号级故障时立即结束本轮。
func (s *CleanupService) Run(ctx context.Context) {
	refs, err := s.store.ListCleanupAccounts(ctx)
	if err != nil {
		logging.InfoCtx(ctx, "[P115Cleanup] 读取清理账号失败 errorType=%T", err)
		return
	}
	logging.InfoCtx(ctx, "[P115Cleanup] 开始清理 accounts=%d", len(refs))
	for _, ref := range refs {
		if err := s.cleanAccount(ctx, ref); errors.Is(err, errStopRun) {
			logging.InfoCtx(ctx, "[P115Cleanup] 本轮提前结束 accountId=%s", ref.AccountID)
			return
		}
	}
}

// cleanAccount 处理单个账号；返回 errStopRun 时调用方必须结束本轮。
func (s *CleanupService) cleanAccount(ctx context.Context, ref CleanupAccountRef) error {
	account, err := s.accounts.LoadCleanupCredential(ctx, ref.AccountID)
	if err != nil {
		logging.InfoCtx(ctx, "[P115Cleanup] 跳过不可用账号 accountId=%s errorType=%T", ref.AccountID, err)
		return nil
	}
	parentID := strings.TrimSpace(account.TargetParentID)
	if parentID == "" {
		return nil
	}
	if stop, err := s.accountBusy(ctx, account); err != nil || stop {
		return err
	}

	usage, err := s.store.TransferUsage(ctx, ref.AccountID, parentID)
	if err != nil {
		logging.InfoCtx(ctx, "[P115Cleanup] 读取转存占用失败 accountId=%s errorType=%T", ref.AccountID, err)
		return nil
	}
	capacity := int64(ref.CapacityGB) * bytesPerGB
	deleted := 0
	defer func() {
		if err := s.store.RecordResult(ctx, ref.AccountID, s.now().UTC(), deleted); err != nil {
			logging.InfoCtx(ctx, "[P115Cleanup] 记录清理结果失败 accountId=%s errorType=%T", ref.AccountID, err)
		}
	}()
	if usage <= capacity {
		return nil
	}

	candidates, err := s.store.Candidates(ctx, ref.AccountID, parentID, s.now().UTC().Add(-cleanupRecentAccessGuard), cleanupCandidateLimit)
	if err != nil {
		logging.InfoCtx(ctx, "[P115Cleanup] 读取清理候选失败 accountId=%s errorType=%T", ref.AccountID, err)
		return nil
	}
	logging.InfoCtx(ctx, "[P115Cleanup] 超出上限 accountId=%s usageBytes=%d capacityBytes=%d candidates=%d", ref.AccountID, usage, capacity, len(candidates))

	for _, candidate := range candidates {
		if usage <= capacity {
			break
		}
		freed, removed, err := s.cleanCandidate(ctx, account, parentID, candidate)
		if errors.Is(err, errStopAccount) {
			logging.InfoCtx(ctx, "[P115Cleanup] 结束当前账号 accountId=%s deleted=%d", ref.AccountID, deleted)
			return nil
		}
		if err != nil {
			return err
		}
		usage -= freed
		if removed {
			deleted++
		}
	}
	if usage > capacity {
		logging.InfoCtx(ctx, "[P115Cleanup] 清理后仍超出上限 accountId=%s usageBytes=%d capacityBytes=%d", ref.AccountID, usage, capacity)
	}
	logging.InfoCtx(ctx, "[P115Cleanup] 账号清理完成 accountId=%s deleted=%d", ref.AccountID, deleted)
	return nil
}

// cleanCandidate 实时核对文件后删除；返回释放的字节数、是否真正调用删除成功，以及是否需要停止本轮。
func (s *CleanupService) cleanCandidate(
	ctx context.Context,
	account p115account.ActiveAccountCredential,
	parentID string,
	candidate CleanupCandidate,
) (int64, bool, error) {
	if candidate.TargetParentID != parentID || candidate.TargetFileID == "" {
		logging.InfoCtx(ctx, "[P115Cleanup] 跳过目录不一致的记录 taskId=%s", candidate.TaskID)
		return 0, false, nil
	}
	files, err := s.provider.SearchBySHA1(ctx, account.Credential, p115integration.FileQuery{
		SHA1: candidate.SHA1, Size: candidate.Size, ParentID: parentID,
	})
	if err != nil {
		return 0, false, s.handleProviderError(ctx, account, candidate, "search", err)
	}
	if len(files) == 0 {
		// 文件已不在转存目录（如被手动删除），只收口本地记录
		return s.markCleaned(ctx, candidate, false)
	}
	if !containsFileID(files, candidate.TargetFileID) {
		// 目标目录按 SHA1+size 最多唯一匹配；ID 不同说明记录里的文件已不在，只收口记录、不删除现存文件
		logging.InfoCtx(ctx, "[P115Cleanup] 记录文件已被替换，标记已清理 taskId=%s", candidate.TaskID)
		return s.markCleaned(ctx, candidate, false)
	}
	if stop, err := s.accountBusy(ctx, account); err != nil || stop {
		if err == nil {
			err = errStopAccount
		}
		return 0, false, err
	}
	if err := s.provider.DeleteFile(ctx, account.Credential, candidate.TargetFileID); err != nil {
		return 0, false, s.handleProviderError(ctx, account, candidate, "delete", err)
	}
	return s.markCleaned(ctx, candidate, true)
}

// errStopAccount 表示播放占用或请求故障要求结束当前账号的清理。
var errStopAccount = errors.New("p115 cleanup account busy")

func (s *CleanupService) markCleaned(ctx context.Context, candidate CleanupCandidate, deleted bool) (int64, bool, error) {
	if err := s.store.MarkCleaned(ctx, candidate.TaskID, s.now().UTC()); err != nil {
		logging.InfoCtx(ctx, "[P115Cleanup] 标记已清理失败 taskId=%s deleted=%t errorType=%T", candidate.TaskID, deleted, err)
		return 0, false, nil
	}
	logging.InfoCtx(ctx, "[P115Cleanup] 已清理 taskId=%s sizeBytes=%d deleted=%t", candidate.TaskID, candidate.Size, deleted)
	return candidate.Size, deleted, nil
}

// accountBusy 检查账号是否有预留或活跃播放；Redis 不可用返回 errStopRun。
func (s *CleanupService) accountBusy(ctx context.Context, account p115account.ActiveAccountCredential) (bool, error) {
	busy, err := s.accounts.PlaybackAccountBusy(ctx, account)
	if err != nil {
		logging.InfoCtx(ctx, "[P115Cleanup] 播放占用不可读，结束本轮 accountId=%s errorType=%T", account.Credential.AccountID, err)
		return false, errStopRun
	}
	if busy {
		logging.InfoCtx(ctx, "[P115Cleanup] 账号有播放，跳过 accountId=%s", account.Credential.AccountID)
	}
	return busy, nil
}

// cleanupStopScope 表示一次 115 错误影响的范围。
type cleanupStopScope int

const (
	skipItem    cleanupStopScope = iota // 只跳过当前文件
	stopAccount                         // 结束当前账号，继续处理后续账号
	stopRun                             // 结束整轮
)

// handleProviderError 回写账号级健康结果并按影响范围返回：限流/风控/取消结束整轮，凭证失效与 115 不可用只结束当前账号。
func (s *CleanupService) handleProviderError(
	ctx context.Context,
	account p115account.ActiveAccountCredential,
	candidate CleanupCandidate,
	stage string,
	err error,
) error {
	scope, outcome := classifyCleanupProviderError(err)
	detail := ""
	if fields := p115integration.InspectFailureDetail(err).LogFields(); len(fields) > 0 {
		detail = " " + strings.Join(fields, " ")
	}
	logging.InfoCtx(ctx, "[P115Cleanup] 115 请求失败 stage=%s taskId=%s scope=%d errorType=%T%s", stage, candidate.TaskID, scope, err, detail)
	if outcome != "" {
		if reportErr := s.accounts.ReportRuntimeHealth(ctx, account, outcome); reportErr != nil {
			logging.InfoCtx(ctx, "[P115Cleanup] 回写运行期健康失败 accountId=%s outcome=%s errorType=%T", account.Credential.AccountID, outcome, reportErr)
		}
	}
	switch scope {
	case stopRun:
		return errStopRun
	case stopAccount:
		return errStopAccount
	default:
		return nil
	}
}

// classifyCleanupProviderError 把 115 错误映射为影响范围与需要回写的运行期健康结果。
func classifyCleanupProviderError(err error) (cleanupStopScope, p115account.RuntimeHealthOutcome) {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return stopRun, ""
	case errors.Is(err, p115integration.ErrProviderRateLimited):
		return stopRun, p115account.RuntimeHealthProviderRateLimited
	case errors.Is(err, p115integration.ErrProviderRiskControl):
		return stopRun, p115account.RuntimeHealthProviderRiskControl
	case errors.Is(err, p115integration.ErrCredentialRejected):
		return stopAccount, p115account.RuntimeHealthCredentialRejected
	case errors.Is(err, p115integration.ErrProviderUnavailable):
		// 请求失败时暂停该账号的删除，不能据此判断账号健康。
		return stopAccount, ""
	default:
		return skipItem, ""
	}
}

func containsFileID(files []p115integration.File, fileID string) bool {
	for _, file := range files {
		if file.ID == fileID {
			return true
		}
	}
	return false
}

// gormCleanupStore 读取清理账号与候选记录，只统计未清理且有目标文件 ID 的成功转存。
type gormCleanupStore struct{}

func (gormCleanupStore) database(ctx context.Context) *gorm.DB { return db.DB.WithContext(ctx) }

func (s gormCleanupStore) ListCleanupAccounts(ctx context.Context) ([]CleanupAccountRef, error) {
	var rows []struct {
		ID                string
		CleanupCapacityGB int
	}
	err := s.database(ctx).Model(&models.P115Account{}).
		Select("id, cleanup_capacity_gb").
		Where("role = ? AND enabled = ? AND status = ? AND cleanup_capacity_gb IS NOT NULL",
			models.P115AccountRolePlayback, true, models.P115AccountStatusActive).
		Order("id ASC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	refs := make([]CleanupAccountRef, 0, len(rows))
	for _, row := range rows {
		refs = append(refs, CleanupAccountRef{AccountID: row.ID, CapacityGB: row.CleanupCapacityGB})
	}
	return refs, nil
}

// TransferUsage 也供账号概要展示「Ember 转存占用」。
func (s gormCleanupStore) TransferUsage(ctx context.Context, accountID, targetParentID string) (int64, error) {
	var total int64
	err := s.cleanableScope(ctx, accountID, targetParentID).
		Select("COALESCE(SUM(size), 0)").Scan(&total).Error
	return total, err
}

func (s gormCleanupStore) Candidates(ctx context.Context, accountID, targetParentID string, accessedBefore time.Time, limit int) ([]CleanupCandidate, error) {
	var tasks []models.PlaybackTransferTask
	err := s.cleanableScope(ctx, accountID, targetParentID).
		Where("COALESCE(last_accessed_at, completed_at, started_at) < ?", accessedBefore).
		Order("COALESCE(last_accessed_at, completed_at, started_at) ASC, id ASC").
		Limit(limit).Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	out := make([]CleanupCandidate, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, CleanupCandidate{
			TaskID: task.ID, SHA1: task.SHA1, Size: task.Size,
			TargetFileID: stringValue(task.TargetFileID), TargetParentID: task.TargetParentID,
		})
	}
	return out, nil
}

// MarkCleaned 只更新尚未清理的记录，重复执行不覆盖首次清理时间。
func (s gormCleanupStore) MarkCleaned(ctx context.Context, taskID string, at time.Time) error {
	return s.database(ctx).Model(&models.PlaybackTransferTask{}).
		Where("id = ? AND cleaned_at IS NULL", taskID).
		UpdateColumns(map[string]interface{}{"cleaned_at": at, "updated_at": at}).Error
}

// RecordResult 不改 p115_accounts.updated_at，避免打断运行期健康 CAS。
func (s gormCleanupStore) RecordResult(ctx context.Context, accountID string, at time.Time, deleted int) error {
	return s.database(ctx).Model(&models.P115Account{}).Where("id = ?", accountID).
		UpdateColumns(map[string]interface{}{"last_cleanup_at": at, "last_cleanup_deleted_count": deleted}).Error
}

func (s gormCleanupStore) cleanableScope(ctx context.Context, accountID, targetParentID string) *gorm.DB {
	return s.database(ctx).Model(&models.PlaybackTransferTask{}).
		// status 用字面量以匹配部分索引 idx_playback_transfer_tasks_cleanup 的谓词
		Where("playback_account_id = ? AND target_parent_id = ? AND status = 'succeeded' AND cleaned_at IS NULL AND target_file_id IS NOT NULL",
			accountID, targetParentID)
}

// TransferUsageReader 返回供账号概要使用的转存占用读取函数。
func TransferUsageReader() p115account.TransferUsageReader {
	return gormCleanupStore{}.TransferUsage
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
