package models

import (
	"time"

	"gorm.io/gorm"
)

// SubmissionItem 是受理时的分享顶层快照，不包含访问凭证。
type SubmissionItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

type ResourceSubmission struct {
	ID              string           `gorm:"column:id;type:varchar(25);primaryKey"`
	UserID          string           `gorm:"column:user_id;type:varchar(25)"`
	Source          string           `gorm:"column:source"`
	ShareIDHash     string           `json:"-" gorm:"column:share_id_hash"`
	ShareCiphertext string           `json:"-" gorm:"column:share_ciphertext"`
	Title           string           `gorm:"column:title"`
	MediaType       string           `gorm:"column:media_type"`
	TmdbID          *int64           `gorm:"column:tmdb_id"`
	Note            string           `gorm:"column:note"`
	Status          string           `gorm:"column:status"`
	BonusPoints     int              `gorm:"column:bonus_points"`
	AwardedPoints   int              `gorm:"column:awarded_points"`
	ReviewedAt      *time.Time       `gorm:"column:reviewed_at"`
	BasePoints      int              `gorm:"column:base_points"`
	Items           []SubmissionItem `json:"-" gorm:"column:items;serializer:json;type:jsonb"`
	AttemptID       string           `gorm:"column:attempt_id"`
	SelectedIDs     []string         `gorm:"column:selected_ids;serializer:json;type:jsonb"`
	ReceivedIDs     []string         `gorm:"column:received_ids;serializer:json;type:jsonb"`
	FailedIDs       []string         `gorm:"column:failed_ids;serializer:json;type:jsonb"`
	TransferError   string           `gorm:"column:transfer_error"`
	ReviewerID      string           `gorm:"column:reviewer_id"`
	ReviewNote      string           `gorm:"column:review_note"`
	CreatedAt       time.Time        `gorm:"column:created_at;autoCreateTime"`
	UpdatedAt       time.Time        `gorm:"column:updated_at;autoUpdateTime"`
}

func (ResourceSubmission) TableName() string { return "resource_submissions" }
func (r *ResourceSubmission) BeforeCreate(_ *gorm.DB) error {
	if r.ID == "" {
		r.ID = generateCUID()
	}
	return nil
}

// ResourceTransferAttempt 保留每次接收范围，迟到回执不能覆盖后续尝试。
type ResourceTransferAttempt struct {
	ID           string    `gorm:"column:id;type:varchar(25);primaryKey"`
	SubmissionID string    `gorm:"column:submission_id"`
	ActorID      string    `gorm:"column:actor_id"`
	AccountID    string    `gorm:"column:account_id"`
	Directory    string    `gorm:"column:directory"`
	Status       string    `gorm:"column:status"`
	ItemIDs      []string  `gorm:"column:item_ids;serializer:json;type:jsonb"`
	ReceivedIDs  []string  `gorm:"column:received_ids;serializer:json;type:jsonb"`
	FailedIDs    []string  `gorm:"column:failed_ids;serializer:json;type:jsonb"`
	ErrorMessage string    `gorm:"column:error_message"`
	Evidence     string    `gorm:"column:evidence"`
	ReconciledBy string    `gorm:"column:reconciled_by"`
	CreatedAt    time.Time `gorm:"column:created_at;autoCreateTime"`
	UpdatedAt    time.Time `gorm:"column:updated_at;autoUpdateTime"`
}

func (ResourceTransferAttempt) TableName() string { return "resource_transfer_attempts" }
func (r *ResourceTransferAttempt) BeforeCreate(_ *gorm.DB) error {
	if r.ID == "" {
		r.ID = generateCUID()
	}
	return nil
}
