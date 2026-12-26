package user

import (
	"context"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SetOperator 与审计原子提交，重复请求不切换状态或触碰会员资料。
func (s *UserService) SetOperator(ctx context.Context, userID string, enabled bool) error {
	return db.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).First(&user).Error; err != nil {
			return normalizeUserLookupError(err)
		}
		audit.Target(ctx, "users", user.ID, user.Username)
		if user.Role != "user" {
			return permission.ErrProtectedTarget
		}
		before := user.IsOperator
		if before != enabled {
			if err := tx.Model(&user).UpdateColumn("is_operator", enabled).Error; err != nil {
				return err
			}
		}
		return audit.Commit(ctx, tx, before, enabled)
	})
}

// OperatorView 显式选择运营可见字段，避免用户模型新增敏感信息时自动暴露。
func (u UserView) OperatorView() map[string]any {
	v := map[string]any{
		"id": u.ID, "username": u.Username, "email": permission.MaskEmail(u.Email),
		"role": u.Role, "isOperator": u.IsOperator, "isActive": u.IsActive, "expiresAt": u.ExpiresAt, "isExpired": u.IsExpired,
		"createdAt": u.CreatedAt, "updatedAt": u.UpdatedAt,
		"resourceAccessGranted": u.ResourceAccessGranted, "embyBound": u.EmbyID != "", "embyAccessDisabled": u.EmbyAccessDisabled, "embyDisabled": u.EmbyDisabled,
		"planGroup": u.PlanGroup, "planGroupName": u.PlanGroupName, "effectivePlanGroup": u.EffectivePlanGroup, "effectivePlanGroupName": u.EffectivePlanGroupName,
		"isUsingDefaultPlanGroup": u.IsUsingDefaultPlanGroup, "isPlanGroupMissing": u.IsPlanGroupMissing,
		"mediaLibraryTemplateCount": u.MediaLibraryTemplateCount, "mediaLibraryPreferenceCustomized": u.MediaLibraryPreferenceCustomized, "mediaLibraryEnabledCount": u.MediaLibraryEnabledCount,
		"policySyncStatus": u.PolicySyncStatus, "policySyncBatchStatus": u.PolicySyncBatchStatus,
	}
	if u.TelegramID != nil {
		v["telegramIdMasked"] = permission.MaskTelegramID(*u.TelegramID)
	}
	return v
}
