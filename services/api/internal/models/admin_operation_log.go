package models

import "time"

// AdminOperationLog 只记录管理动作的必要快照，避免保存原始请求或凭证。
type AdminOperationLog struct {
	ID           int64                   `json:"id" gorm:"column:id;primaryKey;autoIncrement"`
	OperatorID   string                  `json:"operatorId" gorm:"column:operator_id"`
	OperatorName string                  `json:"operatorName" gorm:"column:operator_name"`
	OperatorRole string                  `json:"operatorRole" gorm:"column:operator_role"`
	Source       string                  `json:"source" gorm:"column:source"`
	Action       string                  `json:"action" gorm:"column:action"`
	TargetType   string                  `json:"targetType" gorm:"column:target_type"`
	TargetID     string                  `json:"targetId" gorm:"column:target_id"`
	TargetName   string                  `json:"targetName" gorm:"column:target_name"`
	PointDetails *PointDetails           `json:"pointDetails,omitempty" gorm:"column:point_details;serializer:json;type:jsonb"`
	IssueDetails *RedemptionIssueDetails `json:"issueDetails,omitempty" gorm:"column:issue_details;serializer:json;type:jsonb"`
	BeforeData   map[string]bool         `json:"beforeData" gorm:"column:before_data;serializer:json;type:jsonb"`
	AfterData    map[string]bool         `json:"afterData" gorm:"column:after_data;serializer:json;type:jsonb"`
	Reason       string                  `json:"reason" gorm:"column:reason"`
	Result       string                  `json:"result" gorm:"column:result"`
	ErrorMessage string                  `json:"errorMessage" gorm:"column:error_message"`
	TraceID      string                  `json:"traceId" gorm:"column:trace_id"`
	CreatedAt    time.Time               `json:"createdAt" gorm:"column:created_at;autoCreateTime"`
}

func (AdminOperationLog) TableName() string { return "admin_operation_logs" }

// RedemptionIssueDetails 仅保存签发参数与内部 ID，禁止附带兑换码和备注。
type RedemptionIssueDetails struct {
	Count                 int        `json:"count"`
	RegistrationPlanGroup string     `json:"registrationPlanGroup"`
	ValidityType          string     `json:"validityType"`
	DefaultDays           int        `json:"defaultDays"`
	MaxUses               int        `json:"maxUses"`
	ExpiresAt             *time.Time `json:"expiresAt,omitempty"`
	CodeIDs               []string   `json:"codeIds,omitempty"`
}

// PointDetails 关联事务流水，包含未追加奖励时的零值。
type PointDetails struct {
	UserID       string `json:"userId"`
	LedgerID     string `json:"ledgerId"`
	Delta        int64  `json:"delta"`
	BalanceAfter int64  `json:"balanceAfter"`
	BasePoints   int    `json:"basePoints"`
	BonusPoints  int    `json:"bonusPoints"`
}
