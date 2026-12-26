package resourcepoints

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/policy"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type RedeemInput struct {
	ConfigVersion int64  `json:"configVersion"`
	Points        int64  `json:"pointsPerMonth"`
	Days          int    `json:"durationDays"`
	Version       *int64 `json:"version"`
	Key           string `json:"idempotencyKey"`
}

type GrantResult struct {
	models.LibraryReceipt
	BalanceAfter int64  `json:"balanceAfter"`
	SyncStatus   string `json:"syncStatus"`
}

func grantExpiry(g models.UserHiddenLibraryGrant, now time.Time, days int, loc *time.Location) time.Time {
	from := now
	if g.Status == "active" && g.ExpiresAt.After(now) {
		from = g.ExpiresAt
	}
	return from.In(loc).AddDate(0, 0, days)
}

// syncState 同步任务可能合并到现有批次，须包含批次状态，不按函数返回 nil 推定成功。
func syncState(db *gorm.DB, userID string) string {
	var state string
	err := db.Model(&models.EmbyPolicySyncTask{}).Select("status").Where("user_id=?", userID).
		Order("CASE WHEN status IN ('pending','processing') THEN 0 ELSE 1 END, created_at DESC,id DESC").Limit(1).Scan(&state).Error
	if err != nil || state == "" {
		return "unknown"
	}
	return state
}

func (s *Service) processSync(ctx context.Context, userID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := s.libraries.ProcessPendingUserPolicySync(ctx, userID); err != nil {
		logging.InfoCtx(ctx, "[HiddenLibrary] 同步未完成 userId=%s errorType=%T", userID, err)
	}
}

func (s *Service) dispatch(ctx context.Context, userID string) string {
	s.processSync(ctx, userID)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return syncState(s.db.WithContext(ctx), userID)
}

func lockedUser(tx *gorm.DB, userID string) (models.User, error) {
	var user models.User
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", userID).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return user, ErrNotFound
	}
	return user, err
}

func checkLibraryPrice(db *gorm.DB, id string, in RedeemInput) (models.HiddenLibraryConfig, error) {
	var offer models.HiddenLibraryConfig
	err := db.Where("library_id=?", id).Take(&offer).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return offer, ErrNotFound
	}
	if err != nil {
		return offer, err
	}
	if !matchesConfigVersion(offer, in.ConfigVersion) || !offer.Enabled || offer.Unavailable || offer.PointsPerMonth != in.Points {
		return offer, ErrOfferChanged
	}
	return offer, nil
}

// Redeem 先重放已完成的请求，再查真实库清单，事务内重新验证会员、分组、价格和授权版本。
func (s *Service) Redeem(ctx context.Context, userID, id string, in RedeemInput) (GrantResult, error) {
	var result GrantResult
	if in.ConfigVersion < 0 || in.Version == nil || *in.Version < 0 || in.Days < 1 || in.Points <= 0 || !requestKeyPattern.MatchString(in.Key) {
		return result, ErrInvalid
	}
	db := s.db.WithContext(ctx)
	l := models.PointLedger{UserID: userID, ReasonType: "hidden_library_redeem", Delta: -in.Points, IdempotencyKey: digest("redeem", userID, in.Key), RequestHash: digest(id, in.Points, in.Days, *in.Version)}
	// 原单库请求按历史摘要重放，带版本的新请求不能跨配置复用同一键。
	if in.ConfigVersion > 0 {
		l.RequestHash = digest(id, in.Points, in.Days, *in.Version, in.ConfigVersion)
	}
	done, err := existingLedger(db, &l)
	if err != nil {
		return result, err
	}
	if !done {
		if err = s.verifyExchange(ctx, db, userID, id, in); err != nil {
			return result, err
		}
		inventory, err := s.inventory()
		if err != nil {
			return result, err
		}
		err = db.Transaction(func(tx *gorm.DB) error {
			var err error
			done, err = replayLedger(tx, &l)
			if err != nil || done {
				return err
			}
			return s.purchase(ctx, tx, id, in, &l, inventory)
		})
		if err != nil {
			return result, err
		}
	}
	if l.Redemption == nil {
		return result, ErrConflict
	}
	result.LibraryReceipt = *l.Redemption
	result.BalanceAfter = l.BalanceAfter
	if done {
		result.SyncStatus = syncState(db, userID)
	} else {
		result.SyncStatus = s.dispatch(ctx, userID)
		logging.InfoCtx(ctx, "[HiddenLibrary] 兑换完成 userId=%s libraryId=%s version=%d sync=%s", userID, id, result.Version, result.SyncStatus)
	}
	return result, nil
}

func (s *Service) verifyExchange(ctx context.Context, db *gorm.DB, userID, id string, in RedeemInput) error {
	var user models.User
	if err := db.Where("id=?", userID).Take(&user).Error; err != nil {
		return err
	}
	if !eligible(&user) {
		return ErrMemberRequired
	}
	if _, err := checkLibraryPrice(db, id, in); err != nil {
		return err
	}
	return checkExchangeTerms(ctx, in)
}

func checkExchangeTerms(ctx context.Context, in RedeemInput) error {
	cfg, err := config.NewConfigService().HiddenLibrary(ctx)
	if err != nil {
		return ErrUnavailable
	}
	if !cfg.Enabled {
		return ErrDisabled
	}
	if cfg.DurationDays != in.Days {
		return ErrOfferChanged
	}
	return nil
}

func (s *Service) purchase(ctx context.Context, tx *gorm.DB, id string, in RedeemInput, l *models.PointLedger, inventory map[string]policy.MediaLibraryOption) error {
	// 与管理员修改成员遵守相同锁顺序，先锁包再锁用户，保证新兑换不会漏掉批量同步。
	offer, err := checkLibraryPrice(tx.Clauses(clause.Locking{Strength: "SHARE"}), id, in)
	if err != nil {
		return err
	}
	members, err := packageMembers(tx, id)
	if err != nil {
		return err
	}
	if !membersAvailable(members, inventory) {
		logging.InfoCtx(ctx, "[HiddenLibrary] 成员库不可用 packageId=%s", id)
		return ErrLibraryMissing
	}
	user, err := lockedUser(tx, l.UserID)
	if err != nil {
		return err
	}
	if !eligible(&user) {
		return ErrMemberRequired
	}
	if err = checkExchangeTerms(ctx, in); err != nil {
		return err
	}
	allowed, err := templateSet(tx, &user)
	if err != nil {
		return err
	}
	if fullyIncluded(members, allowed) {
		return ErrOfferChanged
	}
	var g models.UserHiddenLibraryGrant
	err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id=? AND library_id=?", user.ID, id).Take(&g).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if g.Version != *in.Version {
		return ErrOfferChanged
	}
	now := time.Now()
	var previous *time.Time
	if g.ID != "" {
		old := g.ExpiresAt
		previous = &old
	}
	g.UserID, g.LibraryID = user.ID, id
	g.ExpiresAt = grantExpiry(g, now, in.Days, s.loc)
	g.Status, g.LastRedeemedAt, g.RevokedAt, g.RevokeReason, g.ExpiryNotifiedFor = "active", now, nil, "", nil
	g.Version++
	if err = tx.Save(&g).Error; err != nil {
		return err
	}
	if err = rememberMembers(tx, user.ID, members); err != nil {
		return err
	}
	l.RefID = g.ID
	l.Redemption = &models.LibraryReceipt{Members: members, ConfigVersion: offer.ConfigVersion, PointsPerMonth: offer.PointsPerMonth, ID: g.ID, LibraryID: id, LibraryName: offer.LibraryName, ExpiresAt: g.ExpiresAt, Version: g.Version, PreviousExpiry: previous, DurationDays: in.Days}
	if err = postLedger(tx, l); err != nil {
		return err
	}
	return policy.EnqueueUserPolicySyncTx(ctx, tx, &user, "hidden_library_redeem")
}

// endGrant 与兑换共用用户锁，过期扫描和旧撤销按钮不得结束已续期的授权。
func (s *Service) endGrant(ctx context.Context, g models.UserHiddenLibraryGrant, status, reason string) (GrantResult, error) {
	result := GrantResult{}
	var linked bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		user, err := lockedUser(tx, g.UserID)
		if err != nil {
			return err
		}
		now := time.Now()
		updates := map[string]any{"status": status, "version": g.Version + 1}
		q := tx.Model(&models.UserHiddenLibraryGrant{}).Where("id=? AND user_id=? AND version=? AND status='active' AND expires_at=?", g.ID, g.UserID, g.Version, g.ExpiresAt)
		if status == "expired" {
			q = q.Where("expires_at<=?", now)
		} else {
			q = q.Where("expires_at>?", now)
			updates["revoked_at"], updates["revoke_reason"] = now, reason
		}
		changed := q.Updates(updates)
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrConflict
		}
		linked = strings.TrimSpace(user.EmbyID) != ""
		return policy.EnqueueUserPolicySyncTx(ctx, tx, &user, "hidden_library_"+status)
	})
	if err != nil {
		return result, err
	}
	result.LibraryReceipt = models.LibraryReceipt{ID: g.ID, LibraryID: g.LibraryID, ExpiresAt: g.ExpiresAt, Version: g.Version + 1}
	result.SyncStatus = "unknown"
	if linked {
		result.SyncStatus = s.dispatch(ctx, g.UserID)
	}
	logging.InfoCtx(ctx, "[HiddenLibrary] 授权结束 grantId=%s status=%s sync=%s", g.ID, status, result.SyncStatus)
	return result, nil
}

func (s *Service) Revoke(ctx context.Context, id string, version int64, reason string) (GrantResult, error) {
	reason = strings.TrimSpace(reason)
	if !validReviewNote(reason) || version <= 0 {
		return GrantResult{}, ErrInvalid
	}
	var g models.UserHiddenLibraryGrant
	err := s.db.WithContext(ctx).Where("id=?", id).Take(&g).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return GrantResult{}, ErrNotFound
	}
	if err != nil {
		return GrantResult{}, err
	}
	if version != g.Version {
		return GrantResult{}, ErrConflict
	}
	audit.Reason(ctx, reason)
	return s.endGrant(ctx, g, "revoked", reason)
}

func (s *Service) ExpireGrants(ctx context.Context) error {
	var rows []models.UserHiddenLibraryGrant
	var failures []error
	err := s.db.WithContext(ctx).Where("status='active' AND expires_at<=?", time.Now()).FindInBatches(&rows, 100, func(_ *gorm.DB, _ int) error {
		for _, g := range rows {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_, err := s.endGrant(ctx, g, "expired", "")
			if err != nil && !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) {
				logging.InfoCtx(ctx, "[HiddenLibrary] 回收失败 grantId=%s errorType=%T", g.ID, err)
				failures = append(failures, err)
			}
		}
		return nil
	}).Error
	return errors.Join(append(failures, err)...)
}

func ExpireHiddenLibraries(ctx context.Context, db *gorm.DB, client LibraryPolicy) error {
	s := Service{db: db, libraries: client}
	return s.ExpireGrants(ctx)
}
