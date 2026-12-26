package redemption

import (
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

type RedeemCodeRequest struct {
	Code string `json:"code" binding:"required"`
}

type RedeemCodeResponse struct {
	ValidityType string     `json:"validityType"`
	Message      string     `json:"message"`
	Days         int        `json:"days"`
	ExpiresAt    *time.Time `json:"expiresAt"`
}

type GetRedemptionsRequest struct {
	Page     int `form:"page" binding:"omitempty,min=1"`
	PageSize int `form:"pageSize" binding:"omitempty,min=1"`
}

type GetRedemptionsResponse struct {
	Data       []models.Redemption `json:"data"`
	Total      int64               `json:"total"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"pageSize"`
	TotalPages int                 `json:"totalPages"`
}

type RedemptionWithUser struct {
	models.Redemption
	Username string `json:"username"`
}

type GetAllRedemptionsRequest struct {
	Operator bool   `form:"-"`
	Page     int    `form:"page" binding:"omitempty,min=1"`
	PageSize int    `form:"pageSize" binding:"omitempty,min=1"`
	UserID   string `form:"userId"`
	Username string `form:"username"`
	Code     string `form:"code"`
}

type GetAllRedemptionsResponse struct {
	Data       []RedemptionWithUser `json:"data"`
	Total      int64                `json:"total"`
	Page       int                  `json:"page"`
	PageSize   int                  `json:"pageSize"`
	TotalPages int                  `json:"totalPages"`
}

type RedemptionCodeStatus string

const (
	RedemptionCodeStatusActive    RedemptionCodeStatus = "active"
	RedemptionCodeStatusExpired   RedemptionCodeStatus = "expired"
	RedemptionCodeStatusExhausted RedemptionCodeStatus = "exhausted"
)

type RedemptionCodeCreateOptions struct {
	ValidityType          string     `json:"validityType" binding:"omitempty,oneof=duration permanent"`
	MaxUses               int        `json:"maxUses" binding:"required,min=1"`
	DefaultDays           int        `json:"defaultDays" binding:"min=0"`
	ExpiresAt             *time.Time `json:"expiresAt"`
	RegistrationPlanGroup string     `json:"registrationPlanGroup" binding:"required"`
	Notes                 string     `json:"notes" binding:"omitempty,max=500"`
}

type CreateRedemptionCodeRequest struct {
	RedemptionCodeCreateOptions
}

type CreateRedemptionCodesBatchRequest struct {
	Count int `json:"count" binding:"required,min=1,max=100"`
	RedemptionCodeCreateOptions
}

type CreateRedemptionCodesBatchResponse struct {
	Data  []models.RedemptionCode `json:"data"`
	Count int                     `json:"count"`
}

type UpdateRedemptionCodeRequest struct {
	ValidityType          string     `json:"validityType" binding:"omitempty,oneof=duration permanent"`
	MaxUses               int        `json:"maxUses" binding:"required,min=1"`
	DefaultDays           int        `json:"defaultDays" binding:"min=0"`
	ExpiresAt             *time.Time `json:"expiresAt"`
	RegistrationPlanGroup string     `json:"registrationPlanGroup" binding:"required"`
	Notes                 string     `json:"notes" binding:"omitempty,max=500"`
}

type GetRedemptionCodesRequest struct {
	Page                  int    `form:"page" binding:"omitempty,min=1"`
	PageSize              int    `form:"pageSize" binding:"omitempty,min=1"`
	ShowAll               bool   `form:"showAll"`
	Code                  string `form:"code"`
	Status                string `form:"status"`
	RegistrationPlanGroup string `form:"registrationPlanGroup"`
}

type GetRedemptionCodesResponse struct {
	Data       []models.RedemptionCode `json:"data"`
	Total      int64                   `json:"total"`
	Page       int                     `json:"page"`
	PageSize   int                     `json:"pageSize"`
	TotalPages int                     `json:"totalPages"`
}

// CodeValidationView 是兑换码校验接口对外返回的可兑换内容摘要，不含备注、次数与内部标识。
type CodeValidationView struct {
	ValidityType              string  `json:"validityType"`
	DefaultDays               int     `json:"defaultDays"`
	RegistrationPlanGroupName *string `json:"registrationPlanGroupName"`
}

// NewCodeValidationView 从已校验的兑换码提取对外摘要。
func NewCodeValidationView(code *models.RedemptionCode) *CodeValidationView {
	if code == nil {
		return nil
	}
	return &CodeValidationView{
		ValidityType:              code.ValidityType,
		DefaultDays:               code.DefaultDays,
		RegistrationPlanGroupName: code.RegistrationPlanGroupName,
	}
}
