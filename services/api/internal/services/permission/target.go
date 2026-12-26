package permission

import (
	"context"
	"errors"
	"strings"

	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrProtectedTarget = errors.New("无权操作此目标")
var ErrReasonRequired = errors.New("请填写操作原因")

type actorKey struct{}
type actor struct{ ID, Reason string }

// WithOperator 标识以运营身份执行的请求，避免将会员权限或 Telegram ID 作为管理凭证。
func WithOperator(ctx context.Context, actorID, reason string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor{actorID, strings.TrimSpace(reason)})
}

func Operator(ctx context.Context) (string, string) {
	if ctx == nil {
		return "", ""
	}
	a, _ := ctx.Value(actorKey{}).(actor)
	return a.ID, a.Reason
}

// CanManageUser 运营仅能修改本人以外的普通会员。
func CanManageUser(actorID string, target *models.User) bool {
	return actorID != "" && target.ID != "" && target.ID != actorID && target.Role == "user" && !target.IsOperator
}

// LockTarget 与任免共用用户行锁，在状态变更和令牌撤销前核对实际目标。
func LockTarget(ctx context.Context, tx *gorm.DB, userID string) (*models.User, error) {
	var user models.User
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).First(&user).Error; err != nil {
		return nil, err
	}
	actorID, _ := Operator(ctx)
	if !CanManageUser(actorID, &user) {
		return nil, ErrProtectedTarget
	}
	return &user, nil
}

// CheckTelegramTarget 已关联 Ember 账号的群成员遵守相同的身份保护。
func CheckTelegramTarget(ctx context.Context, database *gorm.DB, telegramID int64) error {
	actorID, _ := Operator(ctx)
	if actorID == "" {
		return nil
	}
	if telegramID <= 0 {
		return ErrProtectedTarget
	}
	var user models.User
	err := database.WithContext(ctx).Select("id", "role", "is_operator").Where("telegram_id = ?", telegramID).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !CanManageUser(actorID, &user) {
		return ErrProtectedTarget
	}
	return nil
}
