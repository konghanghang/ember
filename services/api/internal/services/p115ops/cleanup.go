package p115ops

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/konghang/ember/backend/internal/db"
	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
)

const (
	// cleanupRecentAccessGuard 内保护窗口：最近 24 小时访问过的文件不删，防止删掉长时间 CDN 直连播放中的文件。
	cleanupRecentAccessGuard = 24 * time.Hour
	cleanupCandidateLimit    = 500
	// 取锁与账号复核、限流排队最长一分钟、一次 HTTP 调用，另给事务收尾留出时间。
	cleanupDeleteBudget   = 10*time.Second + time.Minute + 10*time.Second
	cleanupFinalizeBudget = cleanupDeleteBudget + 10*time.Second
	bytesPerGB            = int64(1) << 30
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
	Finalize(ctx context.Context, ref CleanupAccountRef, candidate CleanupCandidate, at time.Time, remove func(context.Context) error) (bool, error)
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
		if ctx.Err() != nil {
			return
		}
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
		freed, removed, err := s.cleanCandidate(ctx, account, ref, candidate)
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
	ref CleanupAccountRef,
	candidate CleanupCandidate,
) (int64, bool, error) {
	parentID := strings.TrimSpace(account.TargetParentID)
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
	var remove func(context.Context) error
	var providerErr error
	for _, file := range files {
		if file.ID != candidate.TargetFileID {
			continue
		}
		if file.ParentID != parentID || file.IsDirectory || file.Size != candidate.Size || (file.SHA1 != "" && !strings.EqualFold(file.SHA1, candidate.SHA1)) {
			logging.InfoCtx(ctx, "[P115Cleanup] 跳过目标信息不一致的文件 taskId=%s", candidate.TaskID)
			return 0, false, nil
		}
		if stop, err := s.accountBusy(ctx, account); err != nil || stop {
			if err == nil {
				err = errStopAccount
			}
			return 0, false, err
		}
		remove = func(deleteCtx context.Context) error {
			providerErr = s.provider.DeleteFile(deleteCtx, account.Credential, candidate.TargetFileID)
			return providerErr
		}
		break
	}
	// 仅在目标仍存在时调用删除，缺失或已替换的旧记录只收口本地状态。
	done, err := s.store.Finalize(ctx, ref, candidate, s.now().UTC(), remove)
	if ctx.Err() != nil {
		return 0, false, errStopRun
	}
	// 单文件等待或删除超时不能耗尽其他账号的任务预算。
	if errors.Is(providerErr, context.DeadlineExceeded) {
		logging.InfoCtx(ctx, "[P115Cleanup] 删除超时，停止当前账号 accountId=%s taskId=%s", ref.AccountID, candidate.TaskID)
		return 0, false, errStopAccount
	}
	if providerErr != nil {
		// 先释放文件行锁，再回写账号健康，避免事务内嵌套取连接。
		return 0, false, s.handleProviderError(ctx, account, candidate, "delete", providerErr)
	}
	if err != nil {
		logging.InfoCtx(ctx, "[P115Cleanup] 目标核验或清理记录更新失败 accountId=%s taskId=%s errorType=%T", ref.AccountID, candidate.TaskID, err)
		return 0, false, errStopAccount
	}
	if !done {
		return 0, false, nil
	}
	logging.InfoCtx(ctx, "[P115Cleanup] 已清理 taskId=%s sizeBytes=%d deleted=%t", candidate.TaskID, candidate.Size, remove != nil)
	return candidate.Size, remove != nil, nil
}

// errStopAccount 表示播放占用或请求故障要求结束当前账号的清理。
var errStopAccount = errors.New("p115 cleanup account busy")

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
	// 多条任务可复用同一物理文件，容量只计一次。
	files := cleanableScope(s.database(ctx), accountID, targetParentID).Select("MAX(size) AS size").Group("target_file_id")
	err := s.database(ctx).Table("(?) AS files", files).Select("COALESCE(SUM(size), 0)").Scan(&total).Error
	return total, err
}

func (s gormCleanupStore) Candidates(ctx context.Context, accountID, targetParentID string, accessedBefore time.Time, limit int) ([]CleanupCandidate, error) {
	var tasks []models.PlaybackTransferTask
	err := cleanableScope(s.database(ctx), accountID, targetParentID).
		Select("MIN(id) AS id, MIN(sha1) AS sha1, MAX(size) AS size, target_file_id, target_parent_id").
		Group("target_file_id, target_parent_id").
		Having("MAX(COALESCE(last_accessed_at, completed_at, started_at)) < ?", accessedBefore).
		Order("MAX(COALESCE(last_accessed_at, completed_at, started_at)) ASC, MIN(id) ASC").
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

// Finalize 与取链前访问更新按同一顺序锁定目标文件的全部有效记录，防止核验后、删除前被重新使用。
func (s gormCleanupStore) Finalize(ctx context.Context, ref CleanupAccountRef, c CleanupCandidate, at time.Time, remove func(context.Context) error) (bool, error) {
	deleteDeadline := time.Now().Add(cleanupDeleteBudget)
	ctx, cancel := context.WithTimeout(ctx, cleanupFinalizeBudget)
	defer cancel()
	done := false
	err := s.database(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []models.PlaybackTransferTask
		err := cleanableScope(tx, ref.AccountID, c.TargetParentID).
			Select("id,sha1,size,COALESCE(last_accessed_at,completed_at,started_at) AS last_accessed_at").
			Where("target_file_id = ?", c.TargetFileID).Order("id ASC").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&rows).Error
		if err != nil || len(rows) == 0 {
			return err
		}
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			if row.SHA1 != c.SHA1 || row.Size != c.Size || row.LastAccessedAt == nil || !row.LastAccessedAt.Before(at.Add(-cleanupRecentAccessGuard)) {
				return nil
			}
			ids = append(ids, row.ID)
		}
		if ids[0] != c.TaskID {
			return nil
		}
		var count int64
		err = tx.Model(&models.P115Account{}).Where("id = ? AND role = 'playback' AND enabled AND status = 'active'", ref.AccountID).
			Where("target_parent_id = ? AND cleanup_capacity_gb = ?", c.TargetParentID, ref.CapacityGB).Count(&count).Error
		if err != nil || count == 0 {
			return err
		}
		if remove != nil {
			deleteCtx, stop := context.WithDeadline(ctx, deleteDeadline)
			defer stop()
			if err := remove(deleteCtx); err != nil {
				return err
			}
		}
		result := tx.Model(&models.PlaybackTransferTask{}).Where("id IN ? AND cleaned_at IS NULL", ids).
			UpdateColumns(map[string]interface{}{"cleaned_at": at, "updated_at": at})
		done = result.RowsAffected == int64(len(ids))
		return result.Error
	})
	return done && err == nil, err
}

// RecordResult 不改 p115_accounts.updated_at，避免打断运行期健康 CAS。
func (s gormCleanupStore) RecordResult(ctx context.Context, accountID string, at time.Time, deleted int) error {
	return s.database(ctx).Model(&models.P115Account{}).Where("id = ?", accountID).
		UpdateColumns(map[string]interface{}{"last_cleanup_at": at, "last_cleanup_deleted_count": deleted}).Error
}

func cleanableScope(tx *gorm.DB, accountID, targetParentID string) *gorm.DB {
	return tx.Model(&models.PlaybackTransferTask{}).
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
