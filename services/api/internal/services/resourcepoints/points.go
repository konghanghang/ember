package resourcepoints

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrBalance         = errors.New("积分余额不足或超出范围")
	ErrRequestConflict = errors.New("重复请求的参数不一致")
	requestKeyPattern  = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,100}$`)
)

type ApproveInput struct {
	ExpectedReview
	BonusPoints int    `json:"bonusPoints"`
	ReviewNote  string `json:"reviewNote"`
}
type Award struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	BasePoints    int    `json:"basePoints"`
	BonusPoints   int    `json:"bonusPoints,omitempty"`
	AwardedPoints int    `json:"awardedPoints"`
}

type Adjustment struct {
	Delta  int64  `json:"delta"`
	Reason string `json:"reason"`
	Key    string `json:"idempotencyKey"`
}

type PointsPage struct {
	Data             []models.PointLedger `json:"data"`
	UserID           string               `json:"userId"`
	Balance          int64                `json:"balance"`
	Total            int64                `json:"total"`
	Page             int                  `json:"page"`
	PageSize         int                  `json:"pageSize"`
	TotalPages       int                  `json:"totalPages"`
	BusinessTimezone string               `json:"businessTimezone"`
}

func nextBalance(balance, delta int64) (int64, error) {
	if delta == 0 || balance < 0 || delta < -balance || delta > math.MaxInt64-balance {
		return 0, ErrBalance
	}
	return balance + delta, nil
}

func digest(parts ...any) string {
	h := sha256.New()
	for _, part := range parts {
		v := fmt.Sprint(part)
		fmt.Fprintf(h, "%d:", len(v))
		h.Write([]byte(v))
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// replayLedger 在余额变动前按操作和请求串行化，重放必须与原始交易参数一致。
func replayLedger(tx *gorm.DB, l *models.PointLedger) (bool, error) {
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "points:"+l.IdempotencyKey).Error; err != nil {
		return false, err
	}
	return existingLedger(tx, l)
}

func existingLedger(tx *gorm.DB, l *models.PointLedger) (bool, error) {
	var old models.PointLedger
	err := tx.Where("idempotency_key=?", l.IdempotencyKey).Take(&old).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if old.RequestHash != l.RequestHash || old.UserID != l.UserID {
		return false, ErrRequestConflict
	}
	*l = old
	return true, nil
}

// postLedger 余额行创建、加锁、记账及余额更新都在调用方的事务内完成。
func postLedger(tx *gorm.DB, l *models.PointLedger) error {
	b := models.UserPointBalance{UserID: l.UserID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&b).Error; err != nil {
		return err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&b).Error; err != nil {
		return err
	}
	next, err := nextBalance(b.Balance, l.Delta)
	if err != nil {
		return err
	}
	l.BalanceAfter = next
	if err = tx.Create(l).Error; err != nil {
		return err
	}
	return tx.Model(&b).Update("balance", next).Error
}

// Approve 仅在接收完成并且人工确认入库后，按受理时的基础分一次性发放。
func (s *Service) Approve(ctx context.Context, actorID, id string, in ApproveInput) (Award, error) {
	var result Award
	in.ReviewNote = strings.TrimSpace(in.ReviewNote)
	if in.Status != "awaiting_import" || in.AttemptID == "" {
		return result, ErrConflict
	}
	if in.BonusPoints < 0 || in.ReviewNote != "" && !validReviewNote(in.ReviewNote) {
		return result, ErrInvalid
	}
	cfg, err := s.settings(ctx)
	if err != nil {
		return result, ErrUnavailable
	}
	if in.BonusPoints > cfg.BonusLimit {
		return result, ErrInvalid
	}
	var owner string
	var notice notifier.ResourceSubmissionNotification
	err = s.reviewTransaction(ctx, actorID, id, in.ExpectedReview, func(tx *gorm.DB, row *models.ResourceSubmission) error {
		sum := row.BasePoints + in.BonusPoints
		l := models.PointLedger{UserID: row.UserID, ReasonType: "submission_approved", RefID: id, Delta: int64(sum), BasePoints: row.BasePoints, BonusPoints: in.BonusPoints, IdempotencyKey: digest("approve", id), RequestHash: digest(id, actorID, sum)}
		if err := postLedger(tx, &l); err != nil {
			return err
		}
		if err := tx.Model(row).Updates(map[string]any{"status": "approved", "reviewer_id": actorID, "review_note": in.ReviewNote, "reviewed_at": time.Now(), "bonus_points": in.BonusPoints, "awarded_points": sum}).Error; err != nil {
			return err
		}
		result = Award{ID: id, Status: "approved", BasePoints: row.BasePoints, BonusPoints: in.BonusPoints, AwardedPoints: sum}
		owner = row.UserID
		notice = notifier.ResourceSubmissionNotification{SubmissionID: id, Status: result.Status, Title: row.Title, AwardedPoints: sum, BonusPoints: in.BonusPoints, Balance: l.BalanceAfter}
		return audit.CommitPoints(ctx, tx, &l, in.ReviewNote, false)
	})
	if err == nil {
		s.notifyReview(ctx, owner, notice)
	}
	return result, err
}

func pointMember(tx *gorm.DB, id string) error {
	var u models.User
	err := tx.Select("id").Where("id=? AND role='user'", id).Take(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

func (s *Service) Adjust(ctx context.Context, actor *models.User, id string, in Adjustment) (models.PointLedger, error) {
	var l models.PointLedger
	if actor == nil || !actor.IsAdmin() || !actor.IsActive || actor.ID == id {
		return l, ErrForbidden
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if !validReviewNote(in.Reason) || !requestKeyPattern.MatchString(in.Key) || in.Delta == 0 || in.Delta > 1000000 || in.Delta < -1000000 {
		return l, ErrInvalid
	}
	l = models.PointLedger{UserID: id, ReasonType: "admin_adjust", Delta: in.Delta, IdempotencyKey: digest("adjust", actor.ID, in.Key), RequestHash: digest(id, in.Delta, in.Reason)}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		replay, err := replayLedger(tx, &l)
		if err != nil {
			return err
		}
		if !replay {
			if err = pointMember(tx.Clauses(clause.Locking{Strength: "SHARE"}), id); err != nil {
				return err
			}
			if err = postLedger(tx, &l); err != nil {
				return err
			}
		}
		return audit.CommitPoints(ctx, tx, &l, in.Reason, replay)
	})
	return l, err
}

func (s *Service) Points(ctx context.Context, q Query, m Member, actor *models.User) (PointsPage, error) {
	page := PointsPage{Page: max(q.Page, 1), PageSize: q.PageSize, BusinessTimezone: s.loc.String(), Data: []models.PointLedger{}}
	if page.PageSize <= 0 {
		page.PageSize = 10
	}
	db := s.db.WithContext(ctx)
	if actor == nil {
		id, err := memberID(db, m)
		if err != nil {
			return page, err
		}
		page.UserID = id
	} else {
		if !canReview(actor, m.UserID) {
			return page, ErrForbidden
		}
		if err := pointMember(db, m.UserID); err != nil {
			return page, err
		}
		page.UserID = m.UserID
	}
	// 并发入账时余额、总数和本页明细必须来自同一快照。
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.UserPointBalance{}).Select("balance").Where("user_id=?", page.UserID).Scan(&page.Balance).Error; err != nil {
			return err
		}
		ledger := tx.Model(&models.PointLedger{}).Where("user_id=?", page.UserID)
		if err := ledger.Count(&page.Total).Error; err != nil {
			return err
		}
		page.TotalPages = int((page.Total + int64(page.PageSize) - 1) / int64(page.PageSize))
		// 运营可核对扣分，个人授权详情仅本人和超级管理员可查。
		if actor != nil && !actor.IsAdmin() {
			ledger = ledger.Omit("Redemption")
		}
		return ledger.Order("created_at DESC,id DESC").Limit(page.PageSize).Offset((page.Page - 1) * page.PageSize).Find(&page.Data).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return page, err
}
