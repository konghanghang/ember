// Package p115seat 管理按 Ember 用户持有的私家车队和成员关系。
package p115seat

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/p115quota"
	"github.com/konghang/ember/backend/internal/services/p115seatnotice"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrHostDisabled  = errors.New("当前套餐未开放 115 车主资格")
	ErrConflict      = errors.New("车队身份冲突或名额已满")
	ErrInvalidInvite = errors.New("邀请码无效或已失效")
	ErrRateLimited   = errors.New("尝试次数过多，请稍后再试")
	ErrUnavailable   = errors.New("请检查套餐、个人 115 账号状态、清理容量及可用路数")
	ErrRiskRequired  = errors.New("请先确认共享风险")
	ErrStale         = errors.New("车队或车位已变更，请刷新后再试")
	ErrNotFound      = errors.New("车队、成员或邀请不存在")
)

type Service struct {
	businessTimezone string
	leases           p115quota.LeaseStore
	keys             *p115quota.KeyDeriver
	dispatch         func(context.Context, string, ...models.P115Seat)
	closed           func(context.Context, string, time.Time)
	observe          func(context.Context, bool, ...models.P115Seat)
}

func NewService(businessTimezone string) *Service {
	return &Service{businessTimezone: businessTimezone, dispatch: p115seatnotice.Dispatch, observe: p115seatnotice.Observe, closed: p115seatnotice.DispatchClosed}
}

// WithUsage 复用 API 进程既有的租约存储，不可用时用量保留为空。
func (s *Service) WithUsage(leases p115quota.LeaseStore, key string) *Service {
	keys, err := p115quota.NewKeyDeriver(key)
	if err == nil {
		s.leases, s.keys = leases, keys
	}
	return s
}

const memberColumns = "id, username, role, is_operator, plan_group, is_active, resource_access_granted, emby_disabled, emby_access_disabled"
const accountColumns = "id, owner_user_id, role, provider_user_id, target_parent_id, target_parent_path, max_concurrent_streams, cleanup_capacity_gb, enabled, status, cooldown_until"

func eligible(u *models.User) bool {
	return u != nil && u.Role == "user" && u.IsActive && u.ResourceAccessGranted && !u.EmbyDisabled && !u.EmbyAccessDisabled
}

// 先锁用户再锁个人账号。即使尚无车队行，开启、上车和调整并发也能按同一用户串行执行。
func lockMembers(tx *gorm.DB, ids ...string) (map[string]*models.User, error) {
	return members(tx.Clauses(clause.Locking{Strength: "UPDATE"}).Order("id"), ids)
}

func hosting(tx *gorm.DB, id string) (bool, error) {
	var count int64
	err := tx.Model(&models.P115SeatHost{}).Where("host_user_id = ? AND sharing_enabled", id).Count(&count).Error
	return count != 0, err
}

func active(tx *gorm.DB) *gorm.DB {
	return tx.Model(&models.P115Seat{}).Where("status = ?", "active")
}

func isPassenger(tx *gorm.DB, userID string) (bool, error) {
	var n int64
	err := active(tx).Where("passenger_user_id = ?", userID).Count(&n).Error
	return n > 0, err
}

// 签发与兑换时校验分配名额，不以播放中的临时租约阻挡上车。
func checkCapacity(tx *gorm.DB, host *models.User, opening bool) error {
	if !eligible(host) {
		return ErrUnavailable
	}
	// 用户行已锁定，再共享锁住生效分组，避免管理员撤权时仍创建或核销邀请。
	group := tx.Select("p115_seat_host_enabled").Clauses(clause.Locking{Strength: "SHARE"})
	if host.PlanGroup != nil {
		group = group.Where("key = ?", *host.PlanGroup)
	} else {
		group = group.Where("is_default").Order("key")
	}
	var plan models.PlanGroup
	if err := group.Limit(1).Find(&plan).Error; err != nil {
		return err
	}
	if !plan.P115SeatHostEnabled {
		return ErrHostDisabled
	}
	var account models.P115Account
	result := tx.Select(accountColumns).Where("owner_user_id = ? AND role = ? AND status <> ?", host.ID, models.P115AccountRolePlayback, models.P115AccountStatusRevoked).
		Clauses(clause.Locking{Strength: "UPDATE"}).Limit(1).Find(&account)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 || !p115account.SeatAccountReady(&account, time.Now()) || *account.MaxConcurrentStreams < 2 {
		return ErrUnavailable
	}
	if opening {
		return nil
	}
	on, err := hosting(tx, host.ID)
	if err != nil {
		return err
	}
	if !on {
		return ErrUnavailable
	}
	var count int64
	if err := active(tx).Where("host_user_id = ?", host.ID).Count(&count).Error; err != nil {
		return err
	}
	if int(count) >= *account.MaxConcurrentStreams-1 {
		return ErrConflict
	}
	return nil
}

func (s *Service) SetSharing(ctx context.Context, userID string, enabled, acknowledged bool, version string) error {
	if !enabled {
		return s.close(ctx, userID, version)
	}
	if !acknowledged {
		return ErrRiskRequired
	}
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		users, err := lockMembers(tx, userID)
		if err != nil {
			return err
		}
		joined, err := isPassenger(tx, userID)
		if err != nil {
			return err
		}
		if joined {
			return ErrConflict
		}
		if err := checkCapacity(tx, users[userID], true); err != nil {
			return err
		}
		now := time.Now()
		host := models.P115SeatHost{HostUserID: userID, SharingEnabled: true, RiskAcknowledgedAt: &now}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "host_user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"sharing_enabled", "risk_acknowledged_at", "updated_at"}), Where: clause.Where{Exprs: []clause.Expression{gorm.Expr("NOT p115_seat_hosts.sharing_enabled")}}}).Create(&host).Error
	})
}

func (s *Service) Close(ctx context.Context, hostID, version string) error {
	if actor, _ := permission.Operator(ctx); actor != "" {
		return permission.ErrProtectedTarget
	}
	return s.close(ctx, hostID, version)
}

func (s *Service) close(ctx context.Context, hostID, version string) error {
	// 版本绑定车主和本次分享的确认时间，重复开启不刷新版本。
	value, ok := strings.CutPrefix(version, hostID+":")
	stamp, err := time.Parse(time.RFC3339Nano, value)
	if !ok || err != nil || stamp.Nanosecond()%1000 != 0 {
		return ErrStale
	}
	var now time.Time
	var seats []models.P115Seat
	err = db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockMembers(tx, hostID); err != nil {
			return err
		}
		result := tx.Model(&models.P115SeatHost{}).Where("host_user_id = ? AND sharing_enabled AND risk_acknowledged_at = ?", hostID, stamp).Update("sharing_enabled", false)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrStale
		}
		now = time.Now()
		if err := pruneInvites(tx, hostID, now); err != nil {
			return err
		}
		if err := openInvites(tx, hostID).Update("revoked_at", now).Error; err != nil {
			return err
		}
		return finish(active(tx).Where("host_user_id = ?", hostID), "closed", now, &seats)
	})
	if err != nil {
		return err
	}
	logging.InfoCtx(ctx, "[P115Seat] 车队已关闭 hostUserId=%s count=%d", hostID, len(seats))
	if len(seats) == 0 {
		s.closed(ctx, hostID, now)
	} else {
		s.dispatch(ctx, "closed", seats...)
	}
	return nil
}

// 单条 UPDATE 返回实际结束的关系，避免重复通知或误操作同一乘客重新加入后的新车位。
func finish(query *gorm.DB, reason string, now time.Time, seats *[]models.P115Seat) error {
	return query.Model(seats).Clauses(clause.Returning{}).Updates(map[string]any{"status": "ended", "end_reason": reason, "ended_at": now}).Error
}

// EndForDeletion 只在用户物理删除的事务内调用。解绑个人 115 账号不会经过此处。
func EndForDeletion(tx *gorm.DB, userID string) ([]models.P115Seat, error) {
	if _, err := lockMembers(tx, userID); err != nil {
		return nil, err
	}
	var seats []models.P115Seat
	if err := finish(active(tx).Where("(host_user_id = ? OR passenger_user_id = ?)", userID, userID), "deleted", time.Now(), &seats); err != nil {
		return nil, err
	}
	for i := range seats {
		if *seats[i].HostUserID == userID {
			seats[i].HostUserID = nil
		} else {
			seats[i].PassengerUserID = nil
		}
	}
	return seats, nil
}
