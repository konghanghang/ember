package models

import "time"

const (
	ReminderTypeEntitlementExpiringSoon = "entitlement_expiring_soon"
	ReminderTypeWatchRetentionWarning   = "watch_retention_warning"

	ReminderStatusSent    = "sent"
	ReminderStatusFailed  = "failed"
	ReminderStatusSkipped = "skipped"
)

// TelegramReminderLog 记录面向绑定用户的 Telegram 主动预警发送结果与幂等去重键。
type TelegramReminderLog struct {
	ID            string     `json:"id" gorm:"column:id;type:varchar(64);primaryKey"`
	UserID        string     `json:"userId" gorm:"column:user_id;type:varchar(25);not null"`
	EntitlementID string     `json:"entitlementId" gorm:"column:entitlement_id;type:varchar(120);not null"`
	ReminderType  string     `json:"reminderType" gorm:"column:reminder_type;type:varchar(50);not null"`
	DedupeKey     string     `json:"dedupeKey" gorm:"column:dedupe_key;type:varchar(200);not null"`
	Status        string     `json:"status" gorm:"column:status;type:varchar(20);not null"`
	ErrorCode     *string    `json:"errorCode,omitempty" gorm:"column:error_code;type:varchar(80)"`
	SentAt        *time.Time `json:"sentAt,omitempty" gorm:"column:sent_at"`
	CreatedAt     time.Time  `json:"createdAt" gorm:"column:created_at;autoCreateTime"`
}

// TableName 固定 telegram_reminder_logs 表名契约。
func (TelegramReminderLog) TableName() string { return "telegram_reminder_logs" }
