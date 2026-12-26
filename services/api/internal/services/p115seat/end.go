package p115seat

import (
	"context"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
)

func (s *Service) Leave(ctx context.Context, userID, seatID string) error {
	if userID == "" || seatID == "" {
		return ErrStale
	}
	return s.end(ctx, seatID, userID, "", false)
}

func (s *Service) Remove(ctx context.Context, userID, seatID string) error {
	if userID == "" || seatID == "" {
		return ErrNotFound
	}
	return s.end(ctx, seatID, "", userID, false)
}

func (s *Service) End(ctx context.Context, seatID string) error {
	if seatID == "" {
		return ErrNotFound
	}
	return s.end(ctx, seatID, "", "", true)
}

func (s *Service) end(ctx context.Context, seatID, passengerID, hostID string, admin bool) error {
	event := "removed"
	if passengerID != "" {
		event = "left"
	}
	var seats []models.P115Seat
	err := db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.P115Seat
		q := active(tx).Where("id = ?", seatID)
		if passengerID != "" {
			q = q.Where("passenger_user_id = ?", passengerID)
		}
		if hostID != "" {
			q = q.Where("host_user_id = ?", hostID)
		}
		result := q.Limit(1).Find(&current)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			if passengerID != "" {
				return ErrStale
			}
			return ErrNotFound
		}
		ids := []string{*current.HostUserID, *current.PassengerUserID}
		actor, reason := permission.Operator(ctx)
		if admin && actor != "" {
			ids = append(ids, actor)
		}
		users, err := lockMembers(tx, ids...)
		if err != nil {
			return err
		}
		if admin && actor != "" {
			if err := checkOperator(tx, actor, reason, &current, users); err != nil {
				return err
			}
		}
		if err := finish(active(tx).Where("id = ?", current.ID), event, time.Now(), &seats); err != nil {
			return err
		}
		if len(seats) == 0 {
			if passengerID != "" {
				return ErrStale
			}
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	logging.InfoCtx(ctx, "[P115Seat] 车位已结束 seatId=%s event=%s admin=%t", seats[0].ID, event, admin)
	s.dispatch(ctx, event, seats[0])
	return nil
}

// 运营不能借后台入口管理自己所在车队，也不能处置其他管理人员。
func checkOperator(tx *gorm.DB, actor, reason string, seat *models.P115Seat, users map[string]*models.User) error {
	op, target := users[actor], users[*seat.PassengerUserID]
	if op == nil || !op.IsActive || !op.IsOperator || op.Role != "user" || target == nil || *seat.HostUserID == actor || !permission.CanManageUser(actor, target) {
		return permission.ErrProtectedTarget
	}
	var count int64
	if err := active(tx).Where("host_user_id = ? AND passenger_user_id = ?", *seat.HostUserID, actor).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return permission.ErrProtectedTarget
	}
	if reason == "" {
		return permission.ErrReasonRequired
	}
	return nil
}
