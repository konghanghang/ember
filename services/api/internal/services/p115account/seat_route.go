package p115account

import (
	"context"
	"fmt"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
)

// HostStreamLimit 扣除全部在车乘客的专属路数。换绑后容量不足时全车暂停，车主仍可自用。
func HostStreamLimit(configured, passengerCount, simultaneous int) int {
	if configured > passengerCount {
		configured -= passengerCount
	}
	if simultaneous > 0 {
		return min(configured, simultaneous)
	}
	return configured
}

// SeatAccountReady 仅检查个人账号及清理配置，用户资格和名额由车队事务另行复核。
func SeatAccountReady(account *models.P115Account, now time.Time) bool {
	if account == nil || account.OwnerUserID == nil || account.CleanupCapacityGB == nil || *account.CleanupCapacityGB < MinCleanupCapacityGB {
		return false
	}
	return validatePlaybackRouteAccount(account, PersonalPlanPolicy{PlaybackMode: models.P115PlaybackModePersonal}, *account.OwnerUserID, now) == nil
}

func checkSeatReduction(previous *int, next, passengers int) error {
	if previous != nil && next < *previous && next <= passengers {
		return fmt.Errorf("%w，当前车队至少需要 %d 路", ErrSeatCapacityConflict, passengers+1)
	}
	return nil
}

// seatMembership 使用当前关系而非历史账号 ID，即使车主无法服务也保留成员身份。
type seatMembership struct {
	HostUserID     string
	SeatID         string
	PassengerCount int
	Eligible       bool
}

func (m seatMembership) role() string {
	if m.SeatID != "" {
		return "passenger"
	}
	if m.HostUserID != "" {
		return "host"
	}
	return ""
}

func (m seatMembership) limit(configured, simultaneous int) int {
	if m.SeatID != "" {
		return 1
	}
	return HostStreamLimit(configured, m.PassengerCount, simultaneous)
}

func (m seatMembership) allowed(requester string, capacity int, cleanup bool) bool {
	if !m.Eligible || m.HostUserID == "" {
		return false
	}
	if m.SeatID != "" {
		return requester != m.HostUserID && cleanup && capacity > m.PassengerCount
	}
	return requester == m.HostUserID
}

// 仅查询关系与授权字段，不读取车主凭证。无效车主或已停用车队不得让在车乘客回到套餐路由。
// 只有乘客借用账号时校验车主分组开关，关闭后仍保留车主自用路数与在车名额。
func membershipQuery(db *gorm.DB, requester string) *gorm.DB {
	return db.Table("users AS u").
		Select(`COALESCE(s.host_user_id, h.host_user_id, '') AS host_user_id, COALESCE(s.id, '') AS seat_id,
            (SELECT COUNT(*) FROM p115_seats occupied
             WHERE occupied.host_user_id = h.host_user_id AND occupied.status = 'active') AS passenger_count,
            (u.role = 'user' AND u.is_active AND u.resource_access_granted AND NOT u.emby_disabled AND NOT u.emby_access_disabled
             AND owner.role = 'user' AND owner.is_active AND owner.resource_access_granted
             AND NOT owner.emby_disabled AND NOT owner.emby_access_disabled
             AND (s.id IS NULL OR EXISTS (
                 SELECT 1 FROM plan_groups host_group
                 WHERE host_group.key = COALESCE(owner.plan_group, (SELECT key FROM plan_groups WHERE is_default ORDER BY key LIMIT 1))
                   AND host_group.p115_seat_host_enabled
             ))) AS eligible`).
		Joins("LEFT JOIN p115_seats s ON s.passenger_user_id=u.id AND s.status='active'").
		Joins("LEFT JOIN p115_seat_hosts h ON h.host_user_id=COALESCE(s.host_user_id,u.id) AND h.sharing_enabled").
		Joins("LEFT JOIN users owner ON owner.id=h.host_user_id").
		Where("u.id = ?", requester)
}

// CheckPlaybackRoute 单次快照复核关系、套餐和账号版本，避免重复加锁或重新取得冷却探测权。
func (s *gormAccountStore) CheckPlaybackRoute(ctx context.Context, route PlaybackRoute) error {
	q := membershipQuery(s.database(ctx), route.RequesterUserID).
		Joins("JOIN plan_groups g ON g.key=COALESCE(u.plan_group,(SELECT key FROM plan_groups WHERE is_default ORDER BY key LIMIT 1))").
		Joins("JOIN plan_group_emby_policy_templates template ON template.plan_group_key=g.key").
		Joins("JOIN p115_accounts a ON a.id=? AND a.enabled AND a.role='playback' AND a.config_version=?", route.AccountID, route.ConfigVersion).
		Where("g.p115_playback_mode=? AND template.simultaneous_stream_limit=? AND g.p115_transfer_hourly_limit=? AND g.p115_transfer_daily_limit=?", route.PlaybackMode, route.SimultaneousStreamLimit, route.TransferHourlyLimit, route.TransferDailyLimit).
		Where("u.is_active AND (u.role='admin' OR (u.resource_access_granted AND NOT u.emby_disabled AND NOT u.emby_access_disabled))")
	if route.OwnerUserID == "" {
		q = q.Where("a.owner_user_id IS NULL AND a.id=g.p115_playback_account_id")
	} else {
		q = q.Where("a.owner_user_id=?", route.OwnerUserID)
	}
	if route.SeatRole == "passenger" {
		q = q.Where("a.cleanup_capacity_gb IS NOT NULL")
	}
	if route.Status == models.P115AccountStatusCoolingDown {
		q = q.Where("a.status IN ?", []string{"active", "cooling_down"})
	} else {
		q = q.Where("a.status='active'")
	}
	var snapshot seatMembership
	result := q.Scan(&snapshot)
	if result.Error != nil {
		return safeP115AccountStoreError(ctx, "revalidate_playback_route", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrRuntimeStateChanged
	}
	return snapshot.checkCurrent(route)
}

func (m seatMembership) checkCurrent(route PlaybackRoute) error {
	if route.SeatRole != m.role() || route.SeatID != m.SeatID {
		return ErrRuntimeStateChanged
	}
	if route.SeatRole == "" {
		return nil
	}
	if m.HostUserID != route.OwnerUserID || !m.allowed(route.RequesterUserID, route.ConfiguredMaxConcurrentStreams, true) ||
		m.limit(route.ConfiguredMaxConcurrentStreams, route.SimultaneousStreamLimit) != route.UserStreamLimit {
		return ErrRuntimeStateChanged
	}
	return nil
}

func (s *gormAccountStore) SharingEnabled(ctx context.Context, ownerUserID string) (bool, error) {
	enabled, err := sharingEnabled(s.database(ctx), ownerUserID)
	return enabled, safeP115AccountStoreError(ctx, "sharing_enabled", err)
}

func sharingEnabled(tx *gorm.DB, ownerUserID string) (bool, error) {
	var count int64
	err := tx.Model(&models.P115SeatHost{}).Where("host_user_id = ? AND sharing_enabled", ownerUserID).Count(&count).Error
	return count > 0, err
}
