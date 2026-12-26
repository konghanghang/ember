package p115account

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormlogger "gorm.io/gorm/logger"
)

var errStoreOperation = errors.New("115 账号存储操作失败")

const (
	enabledRoleConstraint         = "uq_p115_accounts_enabled_shared_source"
	enabledProviderUserConstraint = "uq_p115_accounts_non_revoked_provider_user"
	currentOwnerConstraint        = "uq_p115_accounts_current_owner"
)

type gormAccountStore struct {
	db *gorm.DB
}

func (s *gormAccountStore) Create(ctx context.Context, account *models.P115Account) error {
	err := s.database(ctx).Create(account).Error
	if err != nil {
		err = mapP115AccountConstraintError(err)
	}
	return safeP115AccountStoreError(ctx, "create", err)
}

func (s *gormAccountStore) List(ctx context.Context) ([]models.P115Account, error) {
	var accounts []models.P115Account
	err := s.database(ctx).
		Where("owner_user_id IS NULL AND status <> ?", models.P115AccountStatusRevoked).
		Order("role ASC").
		Order("created_at ASC").
		Order("id ASC").
		Find(&accounts).Error
	return accounts, safeP115AccountStoreError(ctx, "list", err)
}

// ListBoundPlanGroups 按账号 ID 返回绑定它的套餐分组，顺序与套餐分组列表一致。
func (s *gormAccountStore) ListBoundPlanGroups(ctx context.Context) (map[string][]BoundPlanGroup, error) {
	var groups []models.PlanGroup
	err := s.database(ctx).
		Select("key", "name", "p115_playback_account_id").
		Where("p115_playback_account_id IS NOT NULL").
		Order("sort_order ASC").
		Order("key ASC").
		Find(&groups).Error
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "list_bound_plan_groups", err)
	}
	bound := make(map[string][]BoundPlanGroup)
	for i := range groups {
		accountID := *groups[i].P115PlaybackAccountID
		bound[accountID] = append(bound[accountID], BoundPlanGroup{Key: groups[i].Key, Name: groups[i].Name})
	}
	return bound, nil
}

func (s *gormAccountStore) GetByID(ctx context.Context, id string) (*models.P115Account, error) {
	var account models.P115Account
	err := s.database(ctx).Where("id = ?", id).First(&account).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "get", err)
	}
	return &account, nil
}

// GetByOwner returns the user's single current non-revoked personal account.
func (s *gormAccountStore) GetByOwner(ctx context.Context, ownerUserID string) (*models.P115Account, error) {
	var account models.P115Account
	err := s.database(ctx).
		Where("owner_user_id = ? AND role = ? AND status <> ?", ownerUserID, models.P115AccountRolePlayback, models.P115AccountStatusRevoked).
		First(&account).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "get_by_owner", err)
	}
	return &account, nil
}

// UpdatePlaybackConfig conditionally stores the resolved directory and limit
// for the exact administrator playback credential generation that was resolved.
func (s *gormAccountStore) UpdatePlaybackConfig(
	ctx context.Context,
	id, expectedCiphertext string,
	expectedConfigVersion int64,
	targetParentPath, targetParentID string,
	maxConcurrentStreams int,
) (*models.P115Account, error) {
	result := s.database(ctx).Model(&models.P115Account{}).
		Where("id = ? AND owner_user_id IS NULL AND role = ? AND status = ? AND cookie_ciphertext = ? AND config_version = ?",
			id, models.P115AccountRolePlayback, models.P115AccountStatusActive, expectedCiphertext, expectedConfigVersion).
		Updates(map[string]interface{}{
			"target_parent_path":     targetParentPath,
			"target_parent_id":       targetParentID,
			"max_concurrent_streams": maxConcurrentStreams,
			"updated_at":             gorm.Expr("CURRENT_TIMESTAMP"),
			"config_version":         gorm.Expr("config_version + 1"),
		})
	if result.Error != nil {
		return nil, safeP115AccountStoreError(ctx, "update_playback_config", result.Error)
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := s.database(ctx).Model(&models.P115Account{}).
			Where("id = ? AND owner_user_id IS NULL AND status <> ?", id, models.P115AccountStatusRevoked).
			Count(&count).Error; err != nil {
			return nil, safeP115AccountStoreError(ctx, "update_playback_config", err)
		}
		if count == 0 {
			return nil, ErrAccountNotFound
		}
		return nil, ErrRuntimeStateChanged
	}
	var account models.P115Account
	if err := s.database(ctx).Where("id = ?", id).First(&account).Error; err != nil {
		return nil, safeP115AccountStoreError(ctx, "update_playback_config", err)
	}
	return &account, nil
}

// GetEnabledSourceLocation reads only the non-sensitive columns required for
// local path mapping. Runtime status and Provider credential state are
// intentionally excluded from this query.
func (s *gormAccountStore) GetEnabledSourceLocation(ctx context.Context) (*models.P115Account, error) {
	var account models.P115Account
	err := s.database(ctx).
		Select("id", "role", "enabled", "emby_path_prefix", "source_root_id").
		Where("owner_user_id IS NULL AND role = ? AND status <> ? AND enabled = ?",
			models.P115AccountRoleSource, models.P115AccountStatusRevoked, true).
		First(&account).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountUnavailable
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "get_enabled_source_location", err)
	}
	return &account, nil
}

// AcquireRuntimeByRole returns an active account or leases one expired
// cooldown probe while holding the account row lock. The probe lease keeps
// concurrent Gateway replicas from retrying the same Provider account.
//
// Active accounts need no mutation, so they are served by a plain read; only
// non-active rows take the transaction and row lock. This keeps every video
// request from serializing on the single global source row.
func (s *gormAccountStore) AcquireRuntimeByRole(
	ctx context.Context,
	role models.P115AccountRole,
	now time.Time,
	probeUntil time.Time,
) (*models.P115Account, error) {
	scope := func(db *gorm.DB) *gorm.DB {
		return db.Where("owner_user_id IS NULL AND role = ? AND status <> ? AND enabled = ?",
			role, models.P115AccountStatusRevoked, true)
	}
	var account models.P115Account
	err := scope(s.database(ctx)).First(&account).Error
	if err == nil && account.Status == models.P115AccountStatusActive {
		return &account, nil
	}
	if err == nil {
		account = models.P115Account{}
		err = s.database(ctx).Transaction(func(tx *gorm.DB) error {
			if err := scope(tx.Clauses(clause.Locking{Strength: "UPDATE"})).First(&account).Error; err != nil {
				return err
			}
			return leaseRuntimeProbe(tx, &account, now, probeUntil)
		})
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountUnavailable
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "acquire_runtime_by_role", err)
	}
	return &account, nil
}

// GetActiveRuntimeByRole 以普通读取返回唯一 active 的系统账号，不加行锁也不修改冷却状态。
func (s *gormAccountStore) GetActiveRuntimeByRole(ctx context.Context, role models.P115AccountRole) (*models.P115Account, error) {
	var account models.P115Account
	err := s.database(ctx).
		Where("owner_user_id IS NULL AND role = ? AND status = ? AND enabled = ?",
			role, models.P115AccountStatusActive, true).
		First(&account).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountUnavailable
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "get_active_runtime_by_role", err)
	}
	return &account, nil
}

// leaseRuntimeProbe runs under the account row lock: active rows pass,
// unexpired cooldown rejects, and an expired cooldown is leased to exactly one
// caller by moving cooldown_until forward with an updated_at CAS.
func leaseRuntimeProbe(tx *gorm.DB, account *models.P115Account, now, probeUntil time.Time) error {
	switch account.Status {
	case models.P115AccountStatusActive:
		return nil
	case models.P115AccountStatusCoolingDown:
		if account.CooldownUntil == nil || account.CooldownUntil.After(now) {
			return ErrAccountCoolingDown
		}
		result := tx.Model(&models.P115Account{}).
			Where("id = ? AND status = ? AND updated_at = ?", account.ID, models.P115AccountStatusCoolingDown, account.UpdatedAt).
			Updates(map[string]interface{}{
				"cooldown_until": probeUntil,
				"updated_at":     now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrRuntimeStateChanged
		}
		return tx.Where("id = ?", account.ID).First(account).Error
	default:
		return ErrAccountUnavailable
	}
}

// UpdateSourceLocation changes only a source account while holding its row lock.
func (s *gormAccountStore) UpdateSourceLocation(ctx context.Context, id, embyPathPrefix, sourceRootID string, expectedVersion int64) (*models.P115Account, error) {
	var account models.P115Account
	err := s.database(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&account).Error; err != nil {
			return err
		}
		if account.ConfigVersion != expectedVersion || account.OwnerUserID != nil || account.Status == models.P115AccountStatusRevoked {
			return ErrRuntimeStateChanged
		}
		if account.Role != models.P115AccountRoleSource {
			return ErrSourceLocationOnly
		}
		if err := tx.Model(&models.P115Account{}).Where("id = ?", id).Updates(map[string]interface{}{
			"emby_path_prefix": embyPathPrefix,
			"source_root_id":   sourceRootID,
			"updated_at":       gorm.Expr("CURRENT_TIMESTAMP"),
			"config_version":   gorm.Expr("config_version + 1"),
		}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).First(&account).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "update_source_location", err)
	}
	return &account, nil
}

func (s *gormAccountStore) ReplaceCredential(ctx context.Context, id string, replacement credentialReplacement) (*models.P115Account, error) {
	var account models.P115Account
	err := s.database(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.P115Account{}).
			Where("id = ? AND owner_user_id IS NULL AND status <> ?", id, models.P115AccountStatusRevoked).
			Updates(map[string]interface{}{
				"cookie_ciphertext":  replacement.CookieCiphertext,
				"app_type":           replacement.AppType,
				"provider_user_id":   nil,
				"status":             replacement.Status,
				"enabled":            replacement.Enabled,
				"last_validated_at":  nil,
				"last_succeeded_at":  nil,
				"cooldown_until":     nil,
				"last_error_code":    nil,
				"last_error_message": nil,
				"updated_at":         gorm.Expr("CURRENT_TIMESTAMP"),
				"config_version":     gorm.Expr("config_version + 1"),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrAccountNotFound
		}
		return tx.Where("id = ?", id).First(&account).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "replace_credential", err)
	}
	return &account, nil
}

// ReplacePersonalCredential 锁定当前绑定，在同一事务复核共享状态并重置凭证相关配置。
func (s *gormAccountStore) ReplacePersonalCredential(ctx context.Context, ownerUserID string, replacement credentialReplacement, sameProvider func(*models.P115Account) bool) (*models.P115Account, error) {
	var account models.P115Account
	err := s.database(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("owner_user_id = ? AND role = ? AND status <> ?", ownerUserID, models.P115AccountRolePlayback, models.P115AccountStatusRevoked).
			First(&account).Error; err != nil {
			return err
		}
		updates := map[string]interface{}{
			"cookie_ciphertext":  replacement.CookieCiphertext,
			"app_type":           replacement.AppType,
			"user_agent":         personalProviderUserAgent,
			"provider_user_id":   nil,
			"target_parent_id":   nil,
			"target_parent_path": nil,
			"status":             replacement.Status,
			"enabled":            replacement.Enabled,
			"last_validated_at":  nil,
			"last_succeeded_at":  nil,
			"cooldown_until":     nil,
			"last_error_code":    nil,
			"last_error_message": nil,
			"updated_at":         gorm.Expr("CURRENT_TIMESTAMP"),
			"config_version":     gorm.Expr("config_version + 1"),
		}
		if account.MaxConcurrentStreams != nil {
			shared, err := sharingEnabled(tx, ownerUserID)
			if err != nil {
				return err
			}
			if shared && !sameProvider(&account) {
				updates["max_concurrent_streams"] = nil
			}
		}
		if err := tx.Model(&models.P115Account{}).Where("id = ?", account.ID).Updates(updates).Error; err != nil {
			return mapP115AccountConstraintError(err)
		}
		return tx.Where("id = ?", account.ID).First(&account).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "replace_personal_credential", err)
	}
	return &account, nil
}

// RevokePersonal erases the current user's credential and runtime fields while
// preserving the account row for transfer provenance. The returned UID belongs
// to the row locked by this transaction; failed commits and misses return none.
func (s *gormAccountStore) RevokePersonal(ctx context.Context, ownerUserID string) (string, error) {
	var providerUserID string
	err := s.database(ctx).Transaction(func(tx *gorm.DB) error {
		var account models.P115Account
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("owner_user_id = ? AND role = ? AND status <> ?", ownerUserID, models.P115AccountRolePlayback, models.P115AccountStatusRevoked).
			First(&account).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if err := tx.Model(&models.P115Account{}).Where("id = ?", account.ID).Updates(map[string]interface{}{
			"owner_user_id":          nil,
			"provider_user_id":       nil,
			"cookie_ciphertext":      nil,
			"app_type":               nil,
			"user_agent":             nil,
			"emby_path_prefix":       nil,
			"source_root_id":         nil,
			"target_parent_id":       nil,
			"target_parent_path":     nil,
			"max_concurrent_streams": nil,
			"status":                 models.P115AccountStatusRevoked,
			"enabled":                false,
			"enable_requested":       false,
			"last_validated_at":      nil,
			"last_succeeded_at":      nil,
			"cooldown_until":         nil,
			"last_error_code":        nil,
			"last_error_message":     nil,
			"updated_at":             gorm.Expr("CURRENT_TIMESTAMP"),
			"config_version":         gorm.Expr("config_version + 1"),
		}).Error; err != nil {
			return err
		}
		if account.ProviderUserID != nil {
			providerUserID = *account.ProviderUserID
		}
		return nil
	})
	if err != nil {
		return "", safeP115AccountStoreError(ctx, "revoke_personal", err)
	}
	return providerUserID, nil
}

func (s *gormAccountStore) CompleteValidationSuccess(
	ctx context.Context,
	id, expectedCiphertext, providerUserID string,
	at time.Time,
) (*models.P115Account, error) {
	return s.completeValidation(ctx, id, expectedCiphertext, map[string]interface{}{
		"provider_user_id":   providerUserID,
		"status":             models.P115AccountStatusActive,
		"last_validated_at":  at,
		"last_succeeded_at":  at,
		"cooldown_until":     nil,
		"last_error_code":    nil,
		"last_error_message": nil,
		"updated_at":         at,
	})
}

func (s *gormAccountStore) CompleteValidationRejected(
	ctx context.Context,
	id, expectedCiphertext string,
	at time.Time,
) (*models.P115Account, error) {
	code := validationCodeRejected
	message := "115 Cookie 已失效"
	return s.completeValidation(ctx, id, expectedCiphertext, map[string]interface{}{
		"status":             models.P115AccountStatusExpired,
		"enabled":            false,
		"last_validated_at":  at,
		"cooldown_until":     nil,
		"last_error_code":    code,
		"last_error_message": message,
		"updated_at":         at,
	})
}

func (s *gormAccountStore) CompleteValidationError(
	ctx context.Context,
	id, expectedCiphertext, code, message string,
	at time.Time,
) (*models.P115Account, error) {
	return s.completeValidation(ctx, id, expectedCiphertext, map[string]interface{}{
		"status":             models.P115AccountStatusError,
		"last_validated_at":  at,
		"last_error_code":    code,
		"last_error_message": message,
		"updated_at":         at,
	})
}

// CompleteRuntimeHealth applies a fixed state transition only to the exact
// credential and account generation used by the finished playback request.
func (s *gormAccountStore) CompleteRuntimeHealth(
	ctx context.Context,
	ref runtimeCredentialRef,
	mutation runtimeHealthMutation,
) error {
	updates := map[string]interface{}{
		"cooldown_until": mutation.CooldownUntil,
		"updated_at":     mutation.At,
	}
	// 无结论的探测仅归还租约，保留上次冷却原因，允许下一请求重新探测。
	if !mutation.ReleaseProbe {
		updates["status"] = mutation.Status
		updates["last_error_code"] = nil
		updates["last_error_message"] = nil
	}
	if mutation.Disable {
		updates["enabled"] = false
	}
	if mutation.Succeeded {
		updates["last_succeeded_at"] = mutation.At
	}
	if mutation.Code != "" {
		updates["last_error_code"] = mutation.Code
		updates["last_error_message"] = mutation.Message
	}

	result := s.database(ctx).Model(&models.P115Account{}).
		Where("id = ? AND cookie_ciphertext = ? AND config_version = ? AND updated_at = ?", ref.accountID, ref.expectedCiphertext, ref.expectedConfigVersion, ref.expectedUpdatedAt).
		Updates(updates)
	if result.Error != nil {
		return safeP115AccountStoreError(ctx, "complete_runtime_health", result.Error)
	}
	if result.RowsAffected == 0 {
		var count int64
		if err := s.database(ctx).Model(&models.P115Account{}).Where("id = ?", ref.accountID).Count(&count).Error; err != nil {
			return safeP115AccountStoreError(ctx, "complete_runtime_health", err)
		}
		if count == 0 {
			return ErrAccountNotFound
		}
		return ErrRuntimeStateChanged
	}
	return nil
}

func (s *gormAccountStore) completeValidation(
	ctx context.Context,
	id, expectedCiphertext string,
	updates map[string]interface{},
) (*models.P115Account, error) {
	updates["config_version"] = gorm.Expr("config_version + 1")
	var account models.P115Account
	err := s.database(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.P115Account{}).
			Where("id = ? AND cookie_ciphertext = ?", id, expectedCiphertext).
			Updates(updates)
		if result.Error != nil {
			return mapP115AccountConstraintError(result.Error)
		}
		if result.RowsAffected == 0 {
			var count int64
			if err := tx.Model(&models.P115Account{}).Where("id = ?", id).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return ErrAccountNotFound
			}
			return ErrCredentialChanged
		}
		return tx.Where("id = ?", id).First(&account).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "complete_validation", err)
	}
	return &account, nil
}

func (s *gormAccountStore) SetEnabled(ctx context.Context, id string, enabled bool, restore *models.P115Account) (*models.P115Account, error) {
	var account models.P115Account
	err := s.database(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&account).Error; err != nil {
			return err
		}
		if account.OwnerUserID != nil || account.Status == models.P115AccountStatusRevoked {
			return ErrAccountNotFound
		}
		return applyLockedEnablement(tx, &account, enabled, restore, nil)
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, safeP115AccountStoreError(ctx, "set_enabled", err)
	}
	return &account, nil
}

// 自动恢复只消费发起时的账号代次，手工停用也必须取消尚未生效的启用意愿。
func applyLockedEnablement(tx *gorm.DB, account *models.P115Account, enabled bool, restore *models.P115Account, policy *PersonalPlanPolicy) error {
	if restore != nil && (!account.EnableRequested || account.ID != restore.ID || account.ConfigVersion != restore.ConfigVersion) {
		return ErrRuntimeStateChanged
	}
	if enabled {
		if err := validateP115AccountEnableState(account); err != nil {
			return err
		}
		if policy != nil {
			if _, err := effectivePersonalConcurrentLimit(*account.MaxConcurrentStreams, policy.SimultaneousStreamLimit); err != nil {
				return err
			}
		}
	}
	if account.Enabled == enabled && account.EnableRequested == enabled {
		return nil
	}
	if err := tx.Model(&models.P115Account{}).Where("id = ?", account.ID).Updates(map[string]interface{}{
		"enabled": enabled, "enable_requested": enabled, "updated_at": gorm.Expr("CURRENT_TIMESTAMP"), "config_version": gorm.Expr("config_version + 1"),
	}).Error; err != nil {
		return mapP115AccountConstraintError(err)
	}
	return tx.Where("id = ?", account.ID).First(account).Error
}

func (s *gormAccountStore) database(ctx context.Context) *gorm.DB {
	// PostgreSQL error Detail may contain the full failed row, including Cookie ciphertext.
	// This store emits its own redacted diagnostics after each operation instead.
	return s.db.Session(&gorm.Session{Logger: gormlogger.Default.LogMode(gormlogger.Silent)}).WithContext(ctx)
}

func validateP115AccountEnableState(account *models.P115Account) error {
	if account == nil || account.Status != models.P115AccountStatusActive ||
		account.ProviderUserID == nil || strings.TrimSpace(*account.ProviderUserID) == "" ||
		account.LastValidatedAt == nil {
		return ErrAccountUnavailable
	}
	if _, _, _, err := requiredCredentialFields(account); err != nil {
		return ErrAccountUnavailable
	}
	if account.Role == models.P115AccountRoleSource &&
		(account.TargetParentID != nil || account.EmbyPathPrefix == nil || strings.TrimSpace(*account.EmbyPathPrefix) == "" ||
			account.SourceRootID == nil || strings.TrimSpace(*account.SourceRootID) == "") {
		return ErrAccountUnavailable
	}
	if account.Role == models.P115AccountRolePlayback &&
		(account.TargetParentID == nil || strings.TrimSpace(*account.TargetParentID) == "" ||
			account.TargetParentPath == nil || strings.TrimSpace(*account.TargetParentPath) == "" ||
			account.MaxConcurrentStreams == nil || *account.MaxConcurrentStreams <= 0 ||
			account.EmbyPathPrefix != nil || account.SourceRootID != nil) {
		return ErrAccountUnavailable
	}
	return nil
}

func safeP115AccountStoreError(ctx context.Context, operation string, err error) error {
	if err == nil || errors.Is(err, ErrAccountNotFound) || errors.Is(err, ErrCredentialChanged) ||
		errors.Is(err, ErrAccountCoolingDown) || errors.Is(err, ErrRuntimeStateChanged) ||
		errors.Is(err, ErrAccountUnavailable) || errors.Is(err, ErrRoleAlreadyEnabled) ||
		errors.Is(err, ErrProviderUserAlreadyEnabled) || errors.Is(err, ErrPersonalAccountAlreadyExists) ||
		errors.Is(err, ErrSourceLocationOnly) || errors.Is(err, ErrPersonalPlanPolicyUnavailable) ||
		errors.Is(err, ErrMaxConcurrentStreamsInvalid) || errors.Is(err, ErrSeatCapacityConflict) || errors.Is(err, ErrSeatCleanupRequired) {
		return err
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		logging.InfoCtx(ctx, "[P115AccountStore] 数据库操作失败 operation=%s code=%s constraint=%s",
			operation, pgErr.Code, pgErr.ConstraintName)
	} else {
		logging.InfoCtx(ctx, "[P115AccountStore] 存储操作失败 operation=%s errorType=%T", operation, err)
	}
	return fmt.Errorf("%w: %s", errStoreOperation, operation)
}

func mapP115AccountConstraintError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return err
	}
	switch strings.ToLower(pgErr.ConstraintName) {
	case enabledRoleConstraint:
		return ErrRoleAlreadyEnabled
	case enabledProviderUserConstraint:
		return ErrProviderUserAlreadyEnabled
	case currentOwnerConstraint:
		return ErrPersonalAccountAlreadyExists
	default:
		return err
	}
}

// UpdateCleanupCapacity 只写容量上限列，不改 updated_at 与 config_version，避免打断进行中的运行期健康 CAS。
func (s *gormAccountStore) UpdateCleanupCapacity(ctx context.Context, id, ownerUserID string, capacityGB *int) (*models.P115Account, error) {
	db := s.database(ctx)
	if ownerUserID == "" || capacityGB != nil {
		return s.writeCapacity(ctx, db, id, capacityGB)
	}
	var account *models.P115Account
	err := db.Transaction(func(tx *gorm.DB) error {
		// 和开启共享使用同一用户锁，避免先读到未开启、后清空配置。
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id=?", ownerUserID).First(&user).Error; err != nil {
			return err
		}
		enabled, err := sharingEnabled(tx, ownerUserID)
		if err != nil {
			return err
		}
		if enabled {
			return ErrSeatCleanupRequired
		}
		account, err = s.writeCapacity(ctx, tx, id, nil)
		return err
	})
	return account, safeP115AccountStoreError(ctx, "clear_personal_cleanup_capacity", err)
}

func (s *gormAccountStore) writeCapacity(ctx context.Context, tx *gorm.DB, id string, capacityGB *int) (*models.P115Account, error) {
	result := tx.Model(&models.P115Account{}).
		Where("id = ? AND status <> ?", id, models.P115AccountStatusRevoked).
		UpdateColumn("cleanup_capacity_gb", capacityGB)
	if result.Error != nil {
		return nil, safeP115AccountStoreError(ctx, "update_cleanup_capacity", result.Error)
	}
	if result.RowsAffected == 0 {
		return nil, ErrAccountNotFound
	}
	return (&gormAccountStore{db: tx}).GetByID(ctx, id)
}
