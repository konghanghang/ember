package p115seat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Invite struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type CreatedInvite struct {
	BusinessTimezone string `json:"businessTimezone"`
	Invite
	InviteCode string `json:"inviteCode"`
}

func inviteHash(value string) string {
	hash := sha256.Sum256([]byte(strings.ToUpper(strings.TrimSpace(value))))
	return hex.EncodeToString(hash[:])
}

func openInvites(tx *gorm.DB, hostID string) *gorm.DB {
	return tx.Model(&models.P115SeatInvite{}).Where("host_user_id = ? AND used_at IS NULL AND revoked_at IS NULL", hostID)
}

const hourlyInviteLimit = 100

// 未使用的过期码不再需要保留。已核销记录继续作为上车凭据。
func pruneInvites(tx *gorm.DB, hostID string, now time.Time) error {
	return tx.Where("host_user_id = ? AND used_at IS NULL AND expires_at <= ?", hostID, now).Delete(&models.P115SeatInvite{}).Error
}

func (s *Service) CreateInvite(ctx context.Context, userID string) (CreatedInvite, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return CreatedInvite{}, err
	}
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(random[:])
	invite := models.P115SeatInvite{HostUserID: userID, CodeHash: inviteHash(code)}
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		users, err := lockMembers(tx, userID)
		if err != nil {
			return err
		}
		if err := checkCapacity(tx, users[userID], false); err != nil {
			return err
		}
		// 与兑换共用车主锁，按滚动一小时计入已撤销或已核销的邀请码。
		invite.CreatedAt = time.Now()
		var issued int64
		if err := tx.Model(&models.P115SeatInvite{}).Where("host_user_id = ? AND created_at > ?", userID, invite.CreatedAt.Add(-time.Hour)).Count(&issued).Error; err != nil {
			return err
		}
		if issued >= hourlyInviteLimit {
			return ErrRateLimited
		}
		if err := pruneInvites(tx, userID, invite.CreatedAt); err != nil {
			return err
		}
		invite.ExpiresAt = invite.CreatedAt.Add(24 * time.Hour)
		return tx.Create(&invite).Error
	})
	if err != nil {
		return CreatedInvite{}, err
	}
	return CreatedInvite{BusinessTimezone: s.businessTimezone, Invite: Invite{ID: invite.ID, ExpiresAt: invite.ExpiresAt}, InviteCode: code}, nil
}

func (s *Service) RevokeInvite(ctx context.Context, userID, inviteID string) error {
	result := openInvites(db.DB.WithContext(ctx), userID).Where("id = ?", inviteID).Update("revoked_at", time.Now())
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func allowAttempt(a *models.P115SeatJoinAttempt, now time.Time) bool {
	if a.LockedUntil != nil {
		if now.Before(*a.LockedUntil) {
			return false
		}
		a.ConsecutiveFailures = 0
		a.LockedUntil = nil
	}
	if a.WindowStartedAt.IsZero() || !now.Before(a.WindowStartedAt.Add(time.Hour)) {
		a.WindowStartedAt = now
		a.Attempts = 0
	}
	return a.Attempts < 10
}

func recordAttempt(a *models.P115SeatJoinAttempt, now time.Time, success bool) {
	a.Attempts++
	if success {
		a.ConsecutiveFailures = 0
		return
	}
	a.ConsecutiveFailures++
	if a.ConsecutiveFailures >= 5 {
		until := now.Add(time.Hour)
		a.LockedUntil = &until
	}
}

// 兑换失败也须提交尝试次数；数据库错误则回滚整个事务，避免消耗未成功上车的邀请码。
func (s *Service) Join(ctx context.Context, userID, code string) error {
	var seat models.P115Seat
	var rejected error
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var invite models.P115SeatInvite
		if err := tx.Select("id", "host_user_id").Where("code_hash = ?", inviteHash(code)).Limit(1).Find(&invite).Error; err != nil {
			return err
		}
		ids := []string{userID}
		if invite.HostUserID != "" {
			ids = append(ids, invite.HostUserID)
		}
		users, err := lockMembers(tx, ids...)
		if err != nil {
			return err
		}
		if !eligible(users[userID]) {
			return ErrUnavailable
		}
		attempt := models.P115SeatJoinAttempt{UserID: userID}
		if err := tx.Where("user_id = ?", userID).Limit(1).Find(&attempt).Error; err != nil {
			return err
		}
		now := time.Now()
		if !allowAttempt(&attempt, now) {
			return ErrRateLimited
		}
		rejected = redeem(tx, userID, users[invite.HostUserID], invite, &seat)
		if rejected != nil && !errors.Is(rejected, ErrConflict) && !errors.Is(rejected, ErrInvalidInvite) && !errors.Is(rejected, ErrUnavailable) {
			return rejected
		}
		recordAttempt(&attempt, now, rejected == nil)
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"window_started_at", "attempts", "consecutive_failures", "locked_until"})}).Create(&attempt).Error
	})
	if err != nil {
		return err
	}
	if rejected != nil {
		return rejected
	}
	logging.InfoCtx(ctx, "[P115Seat] 上车成功 seatId=%s userId=%s", seat.ID, userID)
	s.dispatch(ctx, "joined", seat)
	return nil
}

func redeem(tx *gorm.DB, userID string, host *models.User, invite models.P115SeatInvite, seat *models.P115Seat) error {
	if host == nil {
		return ErrInvalidInvite
	}
	// 先锁双方用户再确认码状态。竞争同一码与最后一席时，已核销优先返回无效码。
	var valid int64
	if err := openInvites(tx, host.ID).Where("id = ? AND expires_at > ?", invite.ID, time.Now()).Count(&valid).Error; err != nil {
		return err
	}
	if valid == 0 {
		return ErrInvalidInvite
	}
	on, err := hosting(tx, userID)
	if err != nil {
		return err
	}
	if on || host.ID == userID {
		return ErrConflict
	}
	joined, err := isPassenger(tx, userID)
	if err != nil {
		return err
	}
	if joined {
		return ErrConflict
	}
	if err := checkCapacity(tx, host, false); err != nil {
		// 乘客无需知道车主的套餐配置，暂停时保留未核销邀请。
		if errors.Is(err, ErrHostDisabled) {
			return ErrUnavailable
		}
		return err
	}
	// 等待车主行锁时邀请可能已被撤销、过期或核销，条件更新决定唯一赢家。
	now := time.Now()
	result := openInvites(tx, host.ID).Where("id = ? AND expires_at > ?", invite.ID, now).
		Updates(map[string]any{"used_at": now, "used_by_user_id": userID})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrInvalidInvite
	}
	*seat = models.P115Seat{HostUserID: &host.ID, PassengerUserID: &userID, Status: "active", JoinedAt: now}
	return tx.Create(seat).Error
}
