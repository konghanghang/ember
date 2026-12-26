package models

import (
	"time"

	"gorm.io/gorm"
)

type UserPointBalance struct {
	UserID    string    `json:"userId" gorm:"column:user_id;primaryKey"`
	Balance   int64     `json:"balance" gorm:"column:balance"`
	UpdatedAt time.Time `json:"updatedAt" gorm:"column:updated_at;autoUpdateTime"`
}

func (UserPointBalance) TableName() string { return "user_point_balances" }

// PointLedger 记录交易结果。删除会员后只保留不可逆请求摘要和交易数字，不保存自由文本。
type PointLedger struct {
	Redemption     *LibraryReceipt `json:"redemption,omitempty" gorm:"column:redemption;serializer:json;type:jsonb"`
	ID             string          `json:"id" gorm:"column:id;primaryKey"`
	UserID         string          `json:"-" gorm:"column:user_id"`
	ReasonType     string          `json:"reasonType" gorm:"column:reason_type"`
	RefID          string          `json:"refId" gorm:"column:ref_id"`
	Delta          int64           `json:"delta" gorm:"column:delta"`
	BalanceAfter   int64           `json:"balanceAfter" gorm:"column:balance_after"`
	BasePoints     int             `json:"basePoints,omitempty" gorm:"column:base_points"`
	BonusPoints    int             `json:"bonusPoints,omitempty" gorm:"column:bonus_points"`
	IdempotencyKey string          `json:"-" gorm:"column:idempotency_key"`
	RequestHash    string          `json:"-" gorm:"column:request_hash"`
	CreatedAt      time.Time       `json:"createdAt" gorm:"column:created_at;autoCreateTime"`
}

func (PointLedger) TableName() string { return "point_ledger" }
func (l *PointLedger) BeforeCreate(_ *gorm.DB) error {
	if l.ID == "" {
		l.ID = generateCUID()
	}
	return nil
}
