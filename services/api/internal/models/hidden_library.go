package models

import (
	"time"

	"gorm.io/gorm"
)

// HiddenLibraryConfig 的 library_id 保存稳定包 ID，旧单库沿用原 ID。停售不影响已购授权。
type HiddenLibraryConfig struct {
	LibraryID      string    `json:"libraryId" gorm:"column:library_id;primaryKey"`
	LibraryName    string    `json:"libraryName" gorm:"column:library_name"`
	LibraryType    string    `json:"libraryType" gorm:"column:library_type"`
	ConfigVersion  int64     `json:"configVersion" gorm:"column:config_version;default:1"`
	Enabled        bool      `json:"enabled" gorm:"column:enabled"`
	Unavailable    bool      `json:"unavailable" gorm:"column:unavailable"`
	PointsPerMonth int64     `json:"pointsPerMonth" gorm:"column:points_per_month"`
	Description    string    `json:"description" gorm:"column:description"`
	SortOrder      int       `json:"sortOrder" gorm:"column:sort_order"`
	CreatedAt      time.Time `json:"-" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt      time.Time `json:"-" gorm:"column:updated_at;autoUpdateTime"`
}

func (HiddenLibraryConfig) TableName() string { return "hidden_library_configs" }

// HiddenLibraryMember 将兑换包映射到实际 Emby 媒体库 Guid。
type HiddenLibraryMember struct {
	PackageID   string `json:"-" gorm:"column:package_id;primaryKey"`
	LibraryID   string `json:"libraryId" gorm:"column:library_id;primaryKey"`
	LibraryName string `json:"libraryName" gorm:"column:library_name"`
	LibraryType string `json:"libraryType" gorm:"column:library_type"`
}

func (HiddenLibraryMember) TableName() string { return "hidden_library_members" }

// UserHiddenLibraryHistory 保留移出兑换包的个人库来源，供反向同步隔离。
type UserHiddenLibraryHistory struct {
	UserID    string `json:"-" gorm:"column:user_id;primaryKey"`
	LibraryID string `json:"-" gorm:"column:library_id;primaryKey"`
}

func (UserHiddenLibraryHistory) TableName() string { return "user_hidden_library_history" }

// UserHiddenLibraryGrant 保留每个用户与兑换包的唯一记录，版本隔离旧回收任务与撤销按钮。
type UserHiddenLibraryGrant struct {
	ID                string     `json:"id" gorm:"column:id;primaryKey"`
	UserID            string     `json:"userId" gorm:"column:user_id"`
	LibraryID         string     `json:"libraryId" gorm:"column:library_id"`
	Status            string     `json:"status" gorm:"column:status"`
	Version           int64      `json:"version" gorm:"column:version"`
	ExpiresAt         time.Time  `json:"expiresAt" gorm:"column:expires_at"`
	LastRedeemedAt    time.Time  `json:"lastRedeemedAt" gorm:"column:last_redeemed_at"`
	ExpiryNotifiedFor *time.Time `json:"-" gorm:"column:expiry_notified_for"`
	RevokedAt         *time.Time `json:"revokedAt,omitempty" gorm:"column:revoked_at"`
	RevokeReason      string     `json:"revokeReason,omitempty" gorm:"column:revoke_reason"`
	CreatedAt         time.Time  `json:"-" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt         time.Time  `json:"-" gorm:"column:updated_at;autoUpdateTime"`
}

func (UserHiddenLibraryGrant) TableName() string { return "user_hidden_library_grants" }
func (g *UserHiddenLibraryGrant) BeforeCreate(_ *gorm.DB) error {
	if g.ID == "" {
		g.ID = generateCUID()
	}
	return nil
}

// LibraryReceipt 重放原始扣分结果，避免重试时读到后来续期或撤销的状态。
type LibraryReceipt struct {
	Members        []HiddenLibraryMember `json:"members,omitempty"`
	ConfigVersion  int64                 `json:"configVersion,omitempty"`
	PointsPerMonth int64                 `json:"pointsPerMonth,omitempty"`
	ID             string                `json:"id"`
	LibraryID      string                `json:"libraryId"`
	LibraryName    string                `json:"libraryName"`
	Version        int64                 `json:"version"`
	ExpiresAt      time.Time             `json:"expiresAt"`
	PreviousExpiry *time.Time            `json:"previousExpiry,omitempty"`
	DurationDays   int                   `json:"durationDays"`
}
