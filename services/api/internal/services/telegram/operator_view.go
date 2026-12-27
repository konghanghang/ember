package telegram

import (
	"strconv"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/permission"
)

// Bot 缺少可用昵称时会把 Telegram ID 写入展示名，运营视图仍需脱敏。
func operatorDisplayName(name string) string {
	if id, err := strconv.ParseInt(name, 10, 64); err == nil && id > 0 {
		return permission.MaskTelegramID(id)
	}
	return name
}

type OperatorMember struct {
	ID                   string    `json:"id"`
	TelegramUserIDMasked string    `json:"telegramUserIdMasked"`
	TelegramUsername     string    `json:"telegramUsername"`
	TelegramDisplayName  string    `json:"telegramDisplayName"`
	Status               string    `json:"status"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

type OperatorVerification struct {
	Source string `json:"source"`
	OperatorMember
	ExpiresAt  time.Time  `json:"expiresAt"`
	ResolvedAt *time.Time `json:"resolvedAt"`
}

func OperatorVerificationViews(rows []models.TelegramGroupVerification) []OperatorVerification {
	out := make([]OperatorVerification, 0, len(rows))
	for _, r := range rows {
		out = append(out, OperatorVerification{
			Source: r.Source,
			OperatorMember: OperatorMember{
				ID:                   r.ID,
				TelegramUserIDMasked: permission.MaskTelegramID(r.TelegramUserID),
				TelegramUsername:     r.TelegramUsername,
				TelegramDisplayName:  operatorDisplayName(r.TelegramDisplayName),
				Status:               r.Status,
				CreatedAt:            r.CreatedAt,
				UpdatedAt:            r.UpdatedAt,
			},
			ExpiresAt: r.ExpiresAt, ResolvedAt: r.ResolvedAt,
		})
	}
	return out
}

type OperatorBan struct {
	OperatorMember
	Source       string     `json:"source"`
	Reason       string     `json:"reason"`
	OperatorName string     `json:"operatorName"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	UnbannedAt   *time.Time `json:"unbannedAt"`
	UnbannedBy   string     `json:"unbannedBy"`
	CanUnban     bool       `json:"canUnban"`
}

func OperatorBanView(r models.TelegramGroupBan, allowed bool) OperatorBan {
	return OperatorBan{
		OperatorMember: OperatorMember{
			ID:                   r.ID,
			TelegramUserIDMasked: permission.MaskTelegramID(r.TelegramUserID),
			TelegramUsername:     r.TelegramUsername,
			TelegramDisplayName:  operatorDisplayName(r.TelegramDisplayName),
			Status:               r.Status,
			CreatedAt:            r.CreatedAt,
			UpdatedAt:            r.UpdatedAt,
		},
		Source:       r.Source,
		Reason:       r.Reason,
		OperatorName: operatorDisplayName(r.OperatorName),
		ExpiresAt:    r.ExpiresAt,
		UnbannedAt:   r.UnbannedAt,
		UnbannedBy:   operatorDisplayName(r.UnbannedBy),
		CanUnban:     allowed && r.Status == models.TelegramGroupBanStatusActive && r.TelegramUserID > 0,
	}
}

// OperatorBanViews 批量识别受保护的关联账号，未绑定成员仍可按群管规则解封。
func (s *GroupModerationService) OperatorBanViews(rows []models.TelegramGroupBan) ([]OperatorBan, error) {
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		if r.Status == models.TelegramGroupBanStatusActive {
			ids = append(ids, r.TelegramUserID)
		}
	}
	var protected []int64
	if len(ids) > 0 {
		if err := s.getDB().Model(&models.User{}).Where("telegram_id IN ? AND (role <> ? OR is_operator)", ids, "user").Pluck("telegram_id", &protected).Error; err != nil {
			return nil, err
		}
	}
	blocked := make(map[int64]bool, len(protected))
	for _, id := range protected {
		blocked[id] = true
	}
	result := make([]OperatorBan, 0, len(rows))
	for _, r := range rows {
		result = append(result, OperatorBanView(r, !blocked[r.TelegramUserID]))
	}
	return result, nil
}
