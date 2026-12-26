package p115account

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

const (
	// MinCleanupCapacityGB 是容量上限的最小值，避免上限过小导致转存后立即被清理。
	MinCleanupCapacityGB = 200
	maxCleanupCapacityGB = 1_000_000
)

var (
	ErrCleanupCapacityInvalid   = errors.New("容量上限必须留空或不小于 200GB")
	ErrCleanupPlaybackOnly      = errors.New("只有播放账号可以设置容量上限")
	ErrPlaybackUsageUnavailable = errors.New("播放账号占用暂时无法读取")
)

// TransferUsageReader 返回账号当前转存目录下 Ember 转存且未清理的文件总字节数。
type TransferUsageReader func(ctx context.Context, accountID, targetParentID string) (int64, error)

// SetTransferUsageReader 注入转存占用读取函数；未注入时账号概要不返回占用。
func (s *Service) SetTransferUsageReader(reader TransferUsageReader) {
	s.transferUsage = reader
}

// SetCleanupCapacity 设置管理员 playback 账号的容量上限；nil 表示不清理。
func (s *Service) SetCleanupCapacity(ctx context.Context, accountID string, capacityGB *int) (*AccountSummary, error) {
	if err := validateCleanupCapacity(capacityGB); err != nil {
		return nil, err
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return nil, ErrAccountIDRequired
	}
	account, err := s.getAdminAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if account.Role != models.P115AccountRolePlayback {
		return nil, ErrCleanupPlaybackOnly
	}
	updated, err := s.store.UpdateCleanupCapacity(ctx, account.ID, "", capacityGB)
	if err != nil {
		return nil, err
	}
	logging.InfoCtx(ctx, "[P115Account] 容量上限已更新 accountId=%s capacityGb=%s", account.ID, capacityLogValue(capacityGB))
	return s.accountSummary(ctx, updated), nil
}

// SetPersonalCleanupCapacity 设置当前用户个人 playback 账号的容量上限；nil 表示不清理。
func (s *Service) SetPersonalCleanupCapacity(ctx context.Context, ownerUserID string, capacityGB *int) (*PersonalAccountSummary, error) {
	if err := validateCleanupCapacity(capacityGB); err != nil {
		return nil, err
	}
	ownerUserID = strings.TrimSpace(ownerUserID)
	if ownerUserID == "" {
		return nil, ErrOwnerUserIDRequired
	}
	account, err := s.store.GetByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	updated, err := s.store.UpdateCleanupCapacity(ctx, account.ID, ownerUserID, capacityGB)
	if err != nil {
		return nil, err
	}
	logging.InfoCtx(ctx, "[P115Account] 个人容量上限已更新 accountId=%s ownerUserId=%s capacityGb=%s", account.ID, ownerUserID, capacityLogValue(capacityGB))
	summary := personalAccountSummary(updated)
	summary.TransferUsageBytes = s.readTransferUsage(ctx, updated)
	return summary, nil
}

// LoadCleanupCredential 为容量清理加载已启用且 active 的 playback 账号运行期凭证。
func (s *Service) LoadCleanupCredential(ctx context.Context, accountID string) (ActiveAccountCredential, error) {
	account, err := s.store.GetByID(ctx, strings.TrimSpace(accountID))
	if err != nil {
		return ActiveAccountCredential{}, err
	}
	if account.Role != models.P115AccountRolePlayback || !account.Enabled ||
		account.Status != models.P115AccountStatusActive {
		return ActiveAccountCredential{}, ErrAccountUnavailable
	}
	return s.activeCredentialFromAccount(ctx, models.P115AccountRolePlayback, account)
}

// PlaybackAccountBusy 读取 Redis 租约判断账号当前是否有预留或活跃播放；读取失败返回 ErrPlaybackUsageUnavailable。
func (s *Service) PlaybackAccountBusy(ctx context.Context, account ActiveAccountCredential) (bool, error) {
	if s.leases == nil || s.keyDeriver == nil || strings.TrimSpace(account.ProviderUserID) == "" {
		return false, ErrPlaybackUsageUnavailable
	}
	accountKey, err := s.keyDeriver.PlaybackAccountKey(account.ProviderUserID)
	if err != nil {
		return false, fmt.Errorf("%w: key", ErrPlaybackUsageUnavailable)
	}
	usage, err := s.leases.AccountUsage(ctx, accountKey, s.now().UTC())
	if err != nil {
		return false, fmt.Errorf("%w: %T", ErrPlaybackUsageUnavailable, err)
	}
	if usage.OccupiedStreams == 0 {
		return false, nil
	}
	// 准备中的会话仍可能尚未写入目标访问记录，此时共享账号也禁止删除。
	if usage.ReservedStreams > 0 || account.runtimeRef.ownerUserID == "" {
		return true, nil
	}
	// 共享账号可能持续有播放，交由清理任务按单文件近期访问保护。
	shared, err := s.store.SharingEnabled(ctx, account.runtimeRef.ownerUserID)
	if err != nil {
		return false, err
	}
	return !shared, nil
}

// readTransferUsage 读取转存占用；未注入读取器、非 playback、无目录或读取失败时返回 nil。
func (s *Service) readTransferUsage(ctx context.Context, account *models.P115Account) *int64 {
	if s.transferUsage == nil || account == nil || account.Role != models.P115AccountRolePlayback ||
		account.TargetParentID == nil || strings.TrimSpace(*account.TargetParentID) == "" {
		return nil
	}
	bytes, err := s.transferUsage(ctx, account.ID, strings.TrimSpace(*account.TargetParentID))
	if err != nil {
		logging.InfoCtx(ctx, "[P115Account] 转存占用读取失败 accountId=%s errorType=%T", account.ID, err)
		return nil
	}
	return &bytes
}

func validateCleanupCapacity(capacityGB *int) error {
	if capacityGB == nil {
		return nil
	}
	if *capacityGB < MinCleanupCapacityGB || *capacityGB > maxCleanupCapacityGB {
		return ErrCleanupCapacityInvalid
	}
	return nil
}

func capacityLogValue(capacityGB *int) string {
	if capacityGB == nil {
		return "none"
	}
	return fmt.Sprintf("%d", *capacityGB)
}
