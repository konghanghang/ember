package models

import (
	"time"

	"gorm.io/gorm"
)

const (
	TelegramGroupBanSourceCommand        = "command"
	TelegramGroupBanSourceVerifyTimeout  = "verify_timeout"
	TelegramGroupBanSourceVerifyManual   = "verify_manual"
	TelegramGroupBanSourceTelegramNative = "telegram_native"

	TelegramGroupBanStatusActive   = "active"
	TelegramGroupBanStatusUnbanned = "unbanned"
	TelegramGroupBanStatusExpired  = "expired"
)

// TelegramGroupBan 记录 Telegram 群成员封禁名单与解封审计。
type TelegramGroupBan struct {
	ID                  string     `gorm:"column:id;type:varchar(32);primaryKey" json:"id"`
	ChatID              int64      `gorm:"column:chat_id;not null" json:"chatId"`
	TelegramUserID      int64      `gorm:"column:telegram_user_id;not null" json:"telegramUserId"`
	TelegramUsername    string     `gorm:"column:telegram_username;type:varchar(64);not null;default:''" json:"telegramUsername"`
	TelegramDisplayName string     `gorm:"column:telegram_display_name;type:varchar(128);not null;default:''" json:"telegramDisplayName"`
	Source              string     `gorm:"column:source;type:varchar(24);not null" json:"source"`
	Reason              string     `gorm:"column:reason;type:varchar(255);not null;default:''" json:"reason"`
	OperatorTelegramID  *int64     `gorm:"column:operator_telegram_id" json:"operatorTelegramId"`
	OperatorName        string     `gorm:"column:operator_name;type:varchar(128);not null;default:''" json:"operatorName"`
	ExpiresAt           *time.Time `gorm:"column:expires_at" json:"expiresAt"`
	Status              string     `gorm:"column:status;type:varchar(16);not null" json:"status"`
	UnbannedAt          *time.Time `gorm:"column:unbanned_at" json:"unbannedAt"`
	UnbannedBy          string     `gorm:"column:unbanned_by;type:varchar(128);not null;default:''" json:"unbannedBy"`
	CreatedAt           time.Time  `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt           time.Time  `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

func (TelegramGroupBan) TableName() string {
	return "telegram_group_bans"
}

func (b *TelegramGroupBan) BeforeCreate(_ *gorm.DB) error {
	if b.ID == "" {
		b.ID = generateCUID()
	}
	return nil
}
