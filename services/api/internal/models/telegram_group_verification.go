package models

import (
	"time"

	"gorm.io/gorm"
)

const (
	TelegramGroupVerifyStatusPending       = "pending"
	TelegramGroupVerifyStatusPassed        = "passed"
	TelegramGroupVerifyStatusManualPassed  = "manual_passed"
	TelegramGroupVerifyStatusManualBanned  = "manual_banned"
	TelegramGroupVerifyStatusExpiredKicked = "expired_kicked"
	TelegramGroupVerifyStatusExpiredBanned = "expired_banned"
	TelegramGroupVerifyStatusLeft          = "left"
)

// TelegramGroupVerification 记录一次 Telegram 群新成员入群网页人机验证的状态流转。
type TelegramGroupVerification struct {
	ID                   string     `gorm:"column:id;type:varchar(32);primaryKey" json:"id"`
	ChatID               int64      `gorm:"column:chat_id;not null" json:"chatId"`
	TelegramUserID       int64      `gorm:"column:telegram_user_id;not null" json:"telegramUserId"`
	Source               string     `gorm:"column:source;type:varchar(16);not null;default:direct" json:"source"`
	RequestUpdateID      *int64     `gorm:"column:request_update_id" json:"-"`
	RequestedAt          *time.Time `gorm:"column:requested_at" json:"-"`
	PrivateMessageID     *int64     `gorm:"column:private_message_id" json:"-"`
	MemberUpdateID       *int64     `gorm:"column:member_update_id" json:"-"`
	MemberEventAt        *time.Time `gorm:"column:member_event_at" json:"-"`
	TelegramUsername     string     `gorm:"column:telegram_username;type:varchar(64);not null;default:''" json:"telegramUsername"`
	TelegramDisplayName  string     `gorm:"column:telegram_display_name;type:varchar(128);not null;default:''" json:"telegramDisplayName"`
	TokenHash            string     `gorm:"column:token_hash;type:varchar(64);uniqueIndex;not null" json:"-"`
	PromptMessageID      *int64     `gorm:"column:prompt_message_id" json:"promptMessageId"`
	Status               string     `gorm:"column:status;type:varchar(24);not null" json:"status"`
	ResolvedByTelegramID *int64     `gorm:"column:resolved_by_telegram_id" json:"resolvedByTelegramId"`
	ExpiresAt            time.Time  `gorm:"column:expires_at;not null" json:"expiresAt"`
	ResolvedAt           *time.Time `gorm:"column:resolved_at" json:"resolvedAt"`
	CreatedAt            time.Time  `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt            time.Time  `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

func (TelegramGroupVerification) TableName() string {
	return "telegram_group_verifications"
}

func (v *TelegramGroupVerification) BeforeCreate(_ *gorm.DB) error {
	if v.ID == "" {
		v.ID = generateCUID()
	}
	return nil
}
