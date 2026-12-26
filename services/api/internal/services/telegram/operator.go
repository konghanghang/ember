package telegram

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
)

type approvalConfigReader interface {
	ResolveString(string) (string, string, error)
}

// ConfiguredApprovers 仅返回独立审批授权，未设置名单时沿用管理员回退。
func ConfiguredApprovers(cfg approvalConfigReader) []int64 {
	ids, _ := configuredApprovers(cfg)
	return ids
}

// 读取失败不能视作空名单，避免将回退管理员误授权为审批人。
func configuredApprovers(cfg approvalConfigReader) ([]int64, error) {
	raw, _, err := cfg.ResolveString("telegram_approval_admin_ids")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		raw, _, err = cfg.ResolveString("TELEGRAM_ADMIN_CHAT_ID")
		if err != nil {
			return nil, err
		}
	}
	ids := []int64{}
	for _, token := range strings.Split(raw, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(token), 10, 64)
		if err == nil && id > 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func boundOperators(ctx context.Context) *gorm.DB {
	return db.DB.WithContext(ctx).Model(&models.User{}).Where("role = 'user' AND is_operator AND is_active AND NOT password_reset_required AND telegram_id > 0")
}

// LookupOperator 按当前绑定和账号状态验证授权，不受会员到期影响。
func LookupOperator(ctx context.Context, telegramID int64) (string, error) {
	var id string
	err := boundOperators(ctx).Where("telegram_id = ?", telegramID).Limit(1).Pluck("id", &id).Error
	return id, err
}

// ApprovalRecipients 按显式名单顺序合并已绑定运营人员。
func ApprovalRecipients(ctx context.Context, cfg approvalConfigReader) ([]int64, error) {
	ids, err := configuredApprovers(cfg)
	if err != nil {
		return nil, err
	}
	var bound []int64
	if err := boundOperators(ctx).Order("telegram_id").Pluck("telegram_id", &bound).Error; err != nil {
		return nil, err
	}
	for _, id := range bound {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
