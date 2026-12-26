package models

import (
	"time"

	"gorm.io/gorm"
)

// P115SeatHost 按用户维持共享状态，解绑或替换网盘账号不解散车队。
type P115SeatHost struct {
	HostUserID         string     `json:"hostUserId" gorm:"column:host_user_id;type:varchar(25);primaryKey"`
	SharingEnabled     bool       `json:"sharingEnabled" gorm:"column:sharing_enabled;not null;default:false"`
	RiskAcknowledgedAt *time.Time `json:"riskAcknowledgedAt,omitempty" gorm:"column:risk_acknowledged_at"`
	CreatedAt          time.Time  `json:"createdAt" gorm:"column:created_at;autoCreateTime"`
	UpdatedAt          time.Time  `json:"updatedAt" gorm:"column:updated_at;autoUpdateTime"`
}

func (P115SeatHost) TableName() string { return "p115_seat_hosts" }

// P115Seat 仅记录成员关系，用户物理删除后保留已结束的历史。
type P115Seat struct {
	ID              string     `json:"id" gorm:"column:id;type:varchar(25);primaryKey"`
	HostUserID      *string    `json:"hostUserId,omitempty" gorm:"column:host_user_id;type:varchar(25);index:idx_p115_seats_host_status,priority:1"`
	PassengerUserID *string    `json:"passengerUserId,omitempty" gorm:"column:passenger_user_id;type:varchar(25);uniqueIndex:uq_p115_seats_active_passenger,where:status = 'active'"`
	Status          string     `json:"status" gorm:"column:status;type:varchar(10);not null;index:idx_p115_seats_host_status,priority:2"`
	JoinedAt        time.Time  `json:"joinedAt" gorm:"column:joined_at;autoCreateTime"`
	EndedAt         *time.Time `json:"endedAt,omitempty" gorm:"column:ended_at"`
	EndReason       string     `json:"endReason,omitempty" gorm:"column:end_reason;type:text;not null;default:''"`
}

func (P115Seat) TableName() string { return "p115_seats" }

func (s *P115Seat) BeforeCreate(_ *gorm.DB) error {
	if s.ID == "" {
		s.ID = generateCUID()
	}
	return nil
}

// P115SeatInvite 核销以 UsedAt 为准，乘客删除后不能再次使用。
type P115SeatInvite struct {
	ID           string     `json:"id" gorm:"column:id;type:varchar(25);primaryKey"`
	HostUserID   string     `json:"hostUserId" gorm:"column:host_user_id;type:varchar(25);not null;index:idx_p115_seat_invites_host"`
	CodeHash     string     `json:"-" gorm:"column:code_hash;type:varchar(64);not null;uniqueIndex:uq_p115_seat_invites_code_hash"`
	CreatedAt    time.Time  `json:"createdAt" gorm:"column:created_at;autoCreateTime"`
	ExpiresAt    time.Time  `json:"expiresAt" gorm:"column:expires_at;not null"`
	UsedAt       *time.Time `json:"usedAt,omitempty" gorm:"column:used_at"`
	UsedByUserID *string    `json:"-" gorm:"column:used_by_user_id;type:varchar(25)"`
	RevokedAt    *time.Time `json:"revokedAt,omitempty" gorm:"column:revoked_at"`
}

func (P115SeatInvite) TableName() string { return "p115_seat_invites" }

func (i *P115SeatInvite) BeforeCreate(_ *gorm.DB) error {
	if i.ID == "" {
		i.ID = generateCUID()
	}
	return nil
}

// P115SeatJoinAttempt 按用户维护兑换次数与连续失败锁定，避免换码规避。
type P115SeatJoinAttempt struct {
	UserID              string     `json:"-" gorm:"column:user_id;type:varchar(25);primaryKey"`
	WindowStartedAt     time.Time  `json:"-" gorm:"column:window_started_at;autoCreateTime"`
	Attempts            int        `json:"-" gorm:"column:attempts;not null;default:0"`
	ConsecutiveFailures int        `json:"-" gorm:"column:consecutive_failures;not null;default:0"`
	LockedUntil         *time.Time `json:"-" gorm:"column:locked_until"`
}

func (P115SeatJoinAttempt) TableName() string { return "p115_seat_join_attempts" }

// P115SeatNotification 以事件和接收人去重，发送前先登记。
type P115SeatNotification struct {
	DedupeKey string    `json:"-" gorm:"column:dedupe_key;type:varchar(255);primaryKey"`
	SentAt    time.Time `json:"-" gorm:"column:sent_at;autoCreateTime"`
}

func (P115SeatNotification) TableName() string { return "p115_seat_notifications" }
