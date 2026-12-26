package handlers

import (
	"context"
	"errors"
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/models"
	paymentpkg "github.com/konghang/ember/backend/internal/services/payment"
	redemptionpkg "github.com/konghang/ember/backend/internal/services/redemption"
)

type redemptionCodeService interface {
	CreateRedemptionCode(ctx context.Context, req *redemptionpkg.CreateRedemptionCodeRequest) (*models.RedemptionCode, error)
	CreateRedemptionCodesBatch(ctx context.Context, req *redemptionpkg.CreateRedemptionCodesBatchRequest) (*redemptionpkg.CreateRedemptionCodesBatchResponse, error)
	GetRedemptionCodes(req *redemptionpkg.GetRedemptionCodesRequest) (*redemptionpkg.GetRedemptionCodesResponse, error)
	DeleteRedemptionCode(id string) error
	UpdateRedemptionCode(id string, req *redemptionpkg.UpdateRedemptionCodeRequest) (*models.RedemptionCode, error)
	ValidateRegistrationCode(ctx context.Context, code string) (*models.RedemptionCode, error)
	ValidateRenewalCode(code string) (*models.RedemptionCode, error)
}

type RedemptionCodeHandler struct {
	service redemptionCodeService
}

func NewRedemptionCodeHandler() *RedemptionCodeHandler {
	return &RedemptionCodeHandler{service: &redemptionpkg.RedemptionCodeService{}}
}

func (h *RedemptionCodeHandler) CreateRedemptionCode(c *gin.Context) {
	var req redemptionpkg.CreateRedemptionCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	code, err := h.service.CreateRedemptionCode(c.Request.Context(), &req)
	if err != nil {
		if isRedemptionCodeRequestError(err) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, code)
}

func (h *RedemptionCodeHandler) CreateRedemptionCodesBatch(c *gin.Context) {
	var req redemptionpkg.CreateRedemptionCodesBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	resp, err := h.service.CreateRedemptionCodesBatch(c.Request.Context(), &req)
	if err != nil {
		if isRedemptionCodeRequestError(err) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, resp)
}

var botIssuerNote = regexp.MustCompile(`telegram_bot:[0-9]+`)

func (h *RedemptionCodeHandler) GetRedemptionCodes(c *gin.Context) {
	var req redemptionpkg.GetRedemptionCodesRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	resp, err := h.service.GetRedemptionCodes(&req)
	if err != nil {
		if errors.Is(err, redemptionpkg.ErrRedemptionCodeStatusInvalid) ||
			errors.Is(err, paymentpkg.ErrPlanGroupInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	// Bot 自动备注包含管理员 Telegram ID，运营列表仅显示来源。
	if middleware.IsOperator(c) {
		for i := range resp.Data {
			resp.Data[i].Notes = botIssuerNote.ReplaceAllString(resp.Data[i].Notes, "telegram_bot:***")
		}
	}
	c.JSON(http.StatusOK, resp)
}

func (h *RedemptionCodeHandler) DeleteRedemptionCode(c *gin.Context) {
	id := c.Param("id")
	if err := h.service.DeleteRedemptionCode(id); err != nil {
		if errors.Is(err, redemptionpkg.ErrRedemptionCodeNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "删除成功"})
}

func (h *RedemptionCodeHandler) UpdateRedemptionCode(c *gin.Context) {
	id := c.Param("id")

	var req redemptionpkg.UpdateRedemptionCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	code, err := h.service.UpdateRedemptionCode(id, &req)
	if err != nil {
		switch {
		case errors.Is(err, redemptionpkg.ErrRedemptionCodeNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, redemptionpkg.ErrRedemptionCodeUsedOver), errors.Is(err, redemptionpkg.ErrRedemptionValidityInvalid):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, redemptionpkg.ErrRegistrationPlanGroupRequired),
			errors.Is(err, paymentpkg.ErrPlanGroupInvalid),
			errors.Is(err, paymentpkg.ErrPlanGroupNotFound):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}

	c.JSON(http.StatusOK, code)
}

func (h *RedemptionCodeHandler) ValidateRegistrationCode(c *gin.Context) {
	code := c.Param("code")
	resp, err := h.service.ValidateRegistrationCode(c.Request.Context(), code)
	if err != nil {
		switch {
		case errors.Is(err, redemptionpkg.ErrRedemptionCodeNotFound),
			errors.Is(err, redemptionpkg.ErrRedemptionCodeInvalid),
			errors.Is(err, redemptionpkg.ErrRegistrationPlanGroupRequired),
			errors.Is(err, redemptionpkg.ErrRegistrationPlanGroupNotFound):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			httpx.InternalError(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, redemptionpkg.NewCodeValidationView(resp))
}

func isRedemptionCodeRequestError(err error) bool {
	return errors.Is(err, redemptionpkg.ErrRedemptionValidityInvalid) || errors.Is(err, redemptionpkg.ErrRedemptionCodeBatchCountInvalid) ||
		errors.Is(err, redemptionpkg.ErrRegistrationPlanGroupRequired) ||
		errors.Is(err, paymentpkg.ErrPlanGroupInvalid) ||
		errors.Is(err, paymentpkg.ErrPlanGroupNotFound)
}
