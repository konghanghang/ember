package models

import (
	"time"

	"gorm.io/gorm"
)

const (
	TelegramKeywordMatchExact    = "exact"
	TelegramKeywordMatchContains = "contains"
	TelegramKeywordMatchRegex    = "regex"
)

// TelegramKeywordRule 存储 Telegram 群聊关键词自动回复规则。
type TelegramKeywordRule struct {
	ID                 string    `gorm:"column:id;type:varchar(32);primaryKey" json:"id"`
	Name               string    `gorm:"column:name;type:varchar(100);not null" json:"name"`
	MatchType          string    `gorm:"column:match_type;type:varchar(16);not null" json:"matchType"`
	Pattern            string    `gorm:"column:pattern;type:text;not null" json:"pattern"`
	ReplyText          string    `gorm:"column:reply_text;type:text;not null" json:"replyText"`
	ReplyButtons       string    `gorm:"column:reply_buttons;type:jsonb;not null;default:'[]'" json:"-"`
	CooldownSeconds    int       `gorm:"column:cooldown_seconds;not null;default:10" json:"cooldownSeconds"`
	DeleteAfterSeconds int       `gorm:"column:delete_after_seconds;not null;default:0" json:"deleteAfterSeconds"`
	Priority           int       `gorm:"column:priority;not null;default:100" json:"priority"`
	Enabled            bool      `gorm:"column:enabled;not null;default:true" json:"enabled"`
	CreatedAt          time.Time `gorm:"column:created_at;autoCreateTime" json:"createdAt"`
	UpdatedAt          time.Time `gorm:"column:updated_at;autoUpdateTime" json:"updatedAt"`
}

func (TelegramKeywordRule) TableName() string {
	return "telegram_keyword_rules"
}

func (r *TelegramKeywordRule) BeforeCreate(_ *gorm.DB) error {
	if r.ID == "" {
		r.ID = generateCUID()
	}
	if r.ReplyButtons == "" {
		r.ReplyButtons = "[]"
	}
	return nil
}
