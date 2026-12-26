package payment

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/async"
	"github.com/konghang/ember/backend/internal/common/upstream"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	accountpkg "github.com/konghang/ember/backend/internal/services/account"
	entitlementpkg "github.com/konghang/ember/backend/internal/services/entitlement"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PaymentService struct {
	loadTimezone                  func() *time.Location
	embyService                   *embyint.EmbyService
	httpClient                    *http.Client
	notifier                      *notifierint.BotNotifier
	compensation                  *accountpkg.EmbyCompensation
	markPaymentExpiredSession     func(sessionID string) (int64, error)
	getCheckoutConfig             func() (*checkoutConfig, error)
	getCheckoutUser               func(userID string) (*models.User, error)
	getCheckoutPlan               func(planID, planGroup string) (*models.Plan, error)
	expirePendingPaymentsFn       func(userID, planID string, now time.Time) error
	reservePendingPaymentFn       func(userID string, plan *models.Plan, now time.Time) (*models.Payment, error)
	createStripeCheckoutSessionFn func(secret, successURL, cancelURL, userID string, plan *models.Plan, paymentMethods []string, paymentID string) (*stripeCheckoutSessionResponse, error)
	backfillCheckoutSession       func(paymentID, sessionID, checkoutURL string) error
	getStripeSecret               func() string
	expireStripeCheckoutSessionFn func(secret, sessionID string) error
	fulfillPaymentFn              func(sessionID, paymentIntentID string, eventCreated time.Time, metadata map[string]string) error
	markPaymentFailedFn           func(sessionID string, eventCreated time.Time) error
	markPaymentExpiredFn          func(sessionID string) error
	markPaymentFailedSession      func(sessionID string, eventCreated time.Time) error
}

func NewPaymentService() *PaymentService {
	embyService := embyint.GetSharedService()
	return &PaymentService{
		embyService: embyService,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
		notifier:     notifierint.GetSharedBotNotifier(),
		compensation: accountpkg.NewEmbyCompensation(embyService),
	}
}

type CreatePlanRequest struct {
	ValidityType string `json:"validityType" binding:"required,oneof=duration permanent"`
	Name         string `json:"name" binding:"required"`
	Description  string `json:"description"`
	Days         int    `json:"days"`
	Price        int64  `json:"price" binding:"required,min=1"`
	Currency     string `json:"currency"`
	PlanGroup    string `json:"planGroup" binding:"required"`
	SortOrder    int    `json:"sortOrder"`
}

type UpdatePlanRequest struct {
	ValidityType *string `json:"validityType" binding:"omitempty,oneof=duration permanent"`
	Name         *string `json:"name"`
	Description  *string `json:"description"`
	Days         *int    `json:"days"`
	Price        *int64  `json:"price" binding:"omitempty,min=1"`
	Currency     *string `json:"currency"`
	PlanGroup    *string `json:"planGroup"`
	IsActive     *bool   `json:"isActive"`
	SortOrder    *int    `json:"sortOrder"`
}

type GetPlansRequest struct {
	Page      int    `form:"page" binding:"omitempty,min=1"`
	PageSize  int    `form:"pageSize" binding:"omitempty,min=1"`
	ShowAll   bool   `form:"showAll"`
	PlanGroup string `form:"planGroup"`
}

type GetPlansResponse struct {
	Data       []PlanView `json:"data"`
	Total      int64      `json:"total"`
	Page       int        `json:"page"`
	PageSize   int        `json:"pageSize"`
	TotalPages int        `json:"totalPages"`
}

type CreateCheckoutRequest struct {
	PlanID string `json:"planId" binding:"required"`
}

type CreateCheckoutResponse struct {
	URL string `json:"url"`
}

type checkoutConfig struct {
	StripeSecret   string
	SuccessURL     string
	CancelURL      string
	PaymentMethods []string
}

type PaymentWithMeta struct {
	models.Payment
	Username string `json:"username,omitempty"`
	PlanName string `json:"planName,omitempty"`
}

var ErrOperatorPaymentScope = errors.New("请指定用户或订单号")

type GetPaymentsRequest struct {
	Operator bool   `form:"-"`
	OrderID  string `form:"orderId"`
	Page     int    `form:"page" binding:"omitempty,min=1"`
	PageSize int    `form:"pageSize" binding:"omitempty,min=1"`
	UserID   string `form:"userId"`
	PlanID   string `form:"planId"`
	Status   string `form:"status"`
}

type GetPaymentsResponse struct {
	Data       []PaymentWithMeta `json:"data"`
	Total      int64             `json:"total"`
	Page       int               `json:"page"`
	PageSize   int               `json:"pageSize"`
	TotalPages int               `json:"totalPages"`
}

type stripeCheckoutSessionResponse struct {
	ID    string          `json:"id"`
	URL   string          `json:"url"`
	Error *stripeAPIError `json:"error"`
}

type stripeAPIError struct {
	Message string `json:"message"`
}

type stripeWebhookEvent struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Livemode bool   `json:"livemode"`
	Created  int64  `json:"created"`
	Data     struct {
		Object stripeCheckoutSessionObject `json:"object"`
	} `json:"data"`
}

type stripeCheckoutSessionObject struct {
	ID            string            `json:"id"`
	PaymentIntent string            `json:"payment_intent"`
	PaymentStatus string            `json:"payment_status"`
	Metadata      map[string]string `json:"metadata"`
}

const pendingCheckoutTTL = 30 * time.Minute

func pendingStripeSessionIDsByScope(tx *gorm.DB, userID, planID string) ([]string, error) {
	userID = strings.TrimSpace(userID)
	planID = strings.TrimSpace(planID)
	if userID == "" && planID == "" {
		panic("pendingStripeSessionIDsByScope requires userId or planId; misuse will read all pending payments")
	}

	if tx == nil {
		if db.DB == nil {
			return nil, nil
		}
		tx = db.DB
	}

	query := tx.Model(&models.Payment{}).
		Where("status = ?", models.PaymentPending).
		Where(`"stripe_session_id" <> ''`)
	if userID != "" {
		query = query.Where(`"user_id" = ?`, userID)
	}
	if planID != "" {
		query = query.Where(`"plan_id" = ?`, planID)
	}

	sessionIDs := make([]string, 0)
	if err := query.Pluck(`"stripe_session_id"`, &sessionIDs).Error; err != nil {
		return nil, errors.New("查询待失效 Stripe 会话失败")
	}
	return sessionIDs, nil
}

func PendingStripeSessionIDsForUser(tx *gorm.DB, userID string) ([]string, error) {
	return pendingStripeSessionIDsByScope(tx, userID, "")
}

func PendingStripeSessionIDsForPlan(tx *gorm.DB, planID string) ([]string, error) {
	return pendingStripeSessionIDsByScope(tx, "", planID)
}

func normalizePlanCurrency(raw string) (string, error) {
	currency := strings.ToLower(strings.TrimSpace(raw))
	if currency == "" {
		return "usd", nil
	}
	switch currency {
	case "usd", "hkd", "cny":
		return currency, nil
	default:
		return "", ErrPlanCurrencyInvalid
	}
}

func buildPlansWithGroupNameSelect(query *gorm.DB) *gorm.DB {
	return query.
		Select(`plans.*, plan_groups.name AS "planGroupName"`).
		Joins(`LEFT JOIN plan_groups ON plan_groups.key = plans."plan_group"`)
}

// CreatePlan stores one explicitly selected group and validity; orders snapshot it at checkout.
func (s *PaymentService) CreatePlan(req *CreatePlanRequest) (*PlanView, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, ErrPlanNameRequired
	}
	currency, err := normalizePlanCurrency(req.Currency)
	if err != nil {
		return nil, err
	}
	group, err := GetPlanGroupByKey(db.DB, req.PlanGroup)
	if err != nil {
		return nil, err
	}

	plan := models.Plan{
		ValidityType: req.ValidityType,
		Name:         name,
		Description:  strings.TrimSpace(req.Description),
		Days:         req.Days,
		Price:        req.Price,
		Currency:     currency,
		PlanGroup:    group.Key,
		IsActive:     true,
		SortOrder:    req.SortOrder,
	}

	if err := validateSinglePlan(&plan); err != nil {
		return nil, err
	}
	if err := db.DB.Create(&plan).Error; err != nil {
		return nil, errors.New("创建方案失败")
	}
	return s.getPlanByID(plan.ID)
}

// UpdatePlan affects future orders only; existing order benefit snapshots remain immutable.
func (s *PaymentService) UpdatePlan(id string, req *UpdatePlanRequest) (*PlanView, error) {
	tx := db.DB.Begin()
	if tx.Error != nil {
		return nil, errors.New("更新方案失败")
	}

	var plan models.Plan
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&plan).Error; err != nil {
		tx.Rollback()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPlanNotFound
		}
		return nil, errors.New("获取方案失败")
	}

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			tx.Rollback()
			return nil, ErrPlanNameRequired
		}
		plan.Name = name
	}
	if req.Description != nil {
		plan.Description = strings.TrimSpace(*req.Description)
	}
	if req.Days != nil {
		plan.Days = *req.Days
	}
	if req.Price != nil {
		plan.Price = *req.Price
	}
	if req.Currency != nil {
		currency, err := normalizePlanCurrency(*req.Currency)
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		plan.Currency = currency
	}
	if req.PlanGroup != nil {
		planGroup, err := NormalizePlanGroupKey(*req.PlanGroup, false)
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		if _, err := GetPlanGroupByKey(tx, planGroup); err != nil {
			tx.Rollback()
			return nil, err
		}
		plan.PlanGroup = planGroup
	}
	if req.IsActive != nil {
		plan.IsActive = *req.IsActive
	}
	if req.SortOrder != nil {
		plan.SortOrder = *req.SortOrder
	}
	if strings.TrimSpace(plan.Currency) == "" {
		plan.Currency = "usd"
	}

	if req.ValidityType != nil {
		plan.ValidityType = *req.ValidityType
	}
	if err := validateSinglePlan(&plan); err != nil {
		tx.Rollback()
		return nil, err
	}

	if err := tx.Model(&models.Plan{}).
		Where("id = ?", plan.ID).
		Updates(map[string]interface{}{
			"validity_type": plan.ValidityType,
			"name":          plan.Name,
			"description":   plan.Description,
			"days":          plan.Days,
			"price":         plan.Price,
			"currency":      plan.Currency,
			"plan_group":    plan.PlanGroup,
			"is_active":     plan.IsActive,
			"sort_order":    plan.SortOrder,
		}).Error; err != nil {
		tx.Rollback()
		return nil, errors.New("更新方案失败")
	}

	if err := tx.Commit().Error; err != nil {
		return nil, errors.New("更新方案失败")
	}

	return s.getPlanByID(plan.ID)
}

func (s *PaymentService) DeletePlan(id string) error {
	result := db.DB.Model(&models.Plan{}).
		Where("id = ? AND \"is_active\" = ?", id, true).
		Update("is_active", false)
	if result.Error != nil {
		return errors.New("下架方案失败")
	}
	if result.RowsAffected > 0 {
		return nil
	}

	var count int64
	if err := db.DB.Model(&models.Plan{}).Where("id = ?", id).Count(&count).Error; err != nil {
		return errors.New("下架方案失败")
	}
	if count == 0 {
		return ErrPlanNotFound
	}

	return nil
}

func (s *PaymentService) GetPlans(req *GetPlansRequest) (*GetPlansResponse, error) {
	page := req.Page
	if page < 1 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize < 1 {
		pageSize = 10
	}

	query := db.DB.Model(&models.Plan{})
	if !req.ShowAll {
		query = query.Where("\"is_active\" = ?", true)
	}
	if strings.TrimSpace(req.PlanGroup) != "" {
		planGroup, err := NormalizePlanGroupKey(req.PlanGroup, false)
		if err != nil {
			return nil, err
		}
		query = query.Where("plans.plan_group = ?", planGroup)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, errors.New("获取方案列表失败")
	}

	var plans []PlanView
	offset := (page - 1) * pageSize
	if err := buildPlansWithGroupNameSelect(query).
		Order(`plans."sort_order" ASC, plans."created_at" DESC`).
		Offset(offset).
		Limit(pageSize).
		Find(&plans).Error; err != nil {
		return nil, errors.New("获取方案列表失败")
	}

	return &GetPlansResponse{
		Data:       plans,
		Total:      total,
		Page:       page,
		PageSize:   pageSize,
		TotalPages: int(math.Ceil(float64(total) / float64(pageSize))),
	}, nil
}

// GetPlansForUser returns the same enabled catalog to every user with personalized purchase eligibility.
func (s *PaymentService) GetPlansForUser(userID string) ([]PlanView, error) {
	plans := []PlanView{}
	if err := buildPlansWithGroupNameSelect(db.DB.Model(&models.Plan{})).Where(`plans."is_active" = ?`, true).Order(`plans."sort_order" ASC, plans."created_at" DESC`).Find(&plans).Error; err != nil {
		return nil, err
	}
	owned, err := entitlementpkg.Load(db.DB, userID)
	if err != nil {
		return nil, err
	}
	ranks, err := entitlementpkg.Ranks(db.DB)
	if err != nil {
		return nil, err
	}
	readyErr := entitlementpkg.ValidateCatalog(db.DB)
	if readyErr != nil && !errors.Is(readyErr, entitlementpkg.ErrGroupsNotReady) {
		return nil, readyErr
	}
	location := s.businessTimezone()
	for i := range plans {
		reason := readyErr
		if reason == nil {
			_, reason = entitlementpkg.Grant(owned, plans[i].EntitlementBenefits(), ranks, time.Now(), location)
		}
		plans[i].Purchasable = reason == nil
		if reason != nil {
			plans[i].PurchaseReason = reason.Error()
		}
	}
	return plans, nil
}

func (s *PaymentService) getPlanByID(id string) (*PlanView, error) {
	var plan PlanView
	if err := buildPlansWithGroupNameSelect(db.DB.Model(&models.Plan{})).
		Where("plans.id = ?", id).
		First(&plan).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrPlanNotFound
		}
		return nil, errors.New("获取方案失败")
	}
	return &plan, nil
}

func timePtr(value time.Time) *time.Time {
	return &value
}

func expirePendingPaymentsByScope(tx *gorm.DB, userID, planID string) (int64, error) {
	if tx == nil {
		tx = db.DB
	}
	userID = strings.TrimSpace(userID)
	planID = strings.TrimSpace(planID)
	if userID == "" && planID == "" {
		// 误用全表收口会一次性把所有 pending 支付吹掉；显式 panic 让 CI / 单测立刻发现，
		// 不通过返回 0 给调用方一个"好像啥都没发生"的假象。
		panic("expirePendingPaymentsByScope requires userId or planId; misuse will wipe all pending payments")
	}

	query := tx.Model(&models.Payment{}).Where("status = ?", models.PaymentPending)
	if userID != "" {
		query = query.Where("\"user_id\" = ?", userID)
	}
	if planID != "" {
		query = query.Where("\"plan_id\" = ?", planID)
	}

	result := query.Update("status", models.PaymentExpired)
	if result.Error != nil {
		return 0, errors.New("更新支付记录失败")
	}
	return result.RowsAffected, nil
}

func ExpirePendingPaymentsForUser(tx *gorm.DB, userID string) (int64, error) {
	return expirePendingPaymentsByScope(tx, userID, "")
}

func ExpirePendingPaymentsForPlan(tx *gorm.DB, planID string) (int64, error) {
	return expirePendingPaymentsByScope(tx, "", planID)
}

func shouldReusePendingPayment(payment models.Payment, now time.Time) bool {
	if payment.Status != models.PaymentPending {
		return false
	}
	if strings.TrimSpace(payment.CheckoutURL) == "" {
		return false
	}
	if payment.ExpiresAt == nil {
		return false
	}
	return payment.ExpiresAt.After(now.UTC())
}

type paymentWebhookSkipReason string

const (
	paymentWebhookSkipNone       paymentWebhookSkipReason = ""
	paymentWebhookSkipCompleted  paymentWebhookSkipReason = "completed"
	paymentWebhookSkipFailed     paymentWebhookSkipReason = "failed"
	paymentWebhookSkipExpired    paymentWebhookSkipReason = "expired"
	paymentWebhookSkipOutOfOrder paymentWebhookSkipReason = "out_of_order"
)

// successfulPaymentFulfillmentSkipReason 只把已完成订单视为成功付款的幂等终点。
// 本地 failed/expired 或 Stripe 事件 created 早于 updated_at 都不能证明未收款，paid success 仍必须进入履约事务。
func successfulPaymentFulfillmentSkipReason(payment models.Payment, _ time.Time) paymentWebhookSkipReason {
	if payment.Status == models.PaymentCompleted || payment.Status == models.PaymentManualReview || payment.Status == models.PaymentResolved {
		return paymentWebhookSkipCompleted
	}
	return paymentWebhookSkipNone
}

func failedPaymentMarkSkipReason(payment models.Payment, eventCreated time.Time) paymentWebhookSkipReason {
	switch payment.Status {
	case models.PaymentCompleted, models.PaymentManualReview, models.PaymentResolved:
		return paymentWebhookSkipCompleted
	case models.PaymentExpired:
		return paymentWebhookSkipExpired
	case models.PaymentFailed:
		return paymentWebhookSkipFailed
	}
	if !eventCreated.IsZero() && eventCreated.Before(payment.UpdatedAt) {
		return paymentWebhookSkipOutOfOrder
	}
	return paymentWebhookSkipNone
}

func (s *PaymentService) expirePendingPayments(ctx context.Context, userID, planID string, now time.Time) error {
	query := db.DB.Model(&models.Payment{}).
		Where("status = ?", models.PaymentPending).
		Where("\"expires_at\" IS NOT NULL AND \"expires_at\" <= ?", now.UTC())
	if strings.TrimSpace(userID) != "" {
		query = query.Where("\"user_id\" = ?", userID)
	}
	if strings.TrimSpace(planID) != "" {
		query = query.Where("\"plan_id\" = ?", planID)
	}
	sessionIDs := make([]string, 0)
	if err := query.Session(&gorm.Session{}).Where(`"stripe_session_id" <> ''`).Pluck(`"stripe_session_id"`, &sessionIDs).Error; err != nil {
		return errors.New("查询待失效 Stripe 会话失败")
	}

	result := query.Update("status", models.PaymentExpired)
	if result.Error != nil {
		return errors.New("更新支付记录失败")
	}
	if result.RowsAffected > 0 {
		logging.InfoCtx(ctx, "[Payment] 已标记过期订单: userID=%s planID=%s count=%d", strings.TrimSpace(userID), strings.TrimSpace(planID), result.RowsAffected)
		s.expireStripeCheckoutSessions(ctx, sessionIDs)
	}
	return nil
}

func (s *PaymentService) expireStripeCheckoutSessions(ctx context.Context, sessionIDs []string) {
	if len(sessionIDs) == 0 {
		return
	}
	secret := strings.TrimSpace(s.stripeSecret())
	if secret == "" {
		logging.InfoCtx(ctx, "[Payment] Stripe Secret 未配置，跳过失效旧 checkout sessions: count=%d", len(sessionIDs))
		return
	}

	seen := make(map[string]struct{}, len(sessionIDs))
	for _, rawID := range sessionIDs {
		sessionID := strings.TrimSpace(rawID)
		if sessionID == "" {
			continue
		}
		if _, ok := seen[sessionID]; ok {
			continue
		}
		seen[sessionID] = struct{}{}
		if err := s.expireCheckoutSession(secret, sessionID); err != nil {
			logging.InfoCtx(ctx, "[Payment] 失效旧 checkout session 失败: sessionID=%s err=%v", sessionID, err)
			continue
		}
		logging.InfoCtx(ctx, "[Payment] 已失效旧 checkout session: sessionID=%s", sessionID)
	}
}

func ExpireStripeCheckoutSessions(ctx context.Context, sessionIDs []string) {
	NewPaymentService().expireStripeCheckoutSessions(ctx, sessionIDs)
}

// stripeSecret reads the Stripe secret through the configured source.
func (s *PaymentService) stripeSecret() string {
	if s.getStripeSecret != nil {
		return s.getStripeSecret()
	}
	configService := configpkg.NewConfigService()
	return configService.GetString("STRIPE_SECRET_KEY")
}

// expireCheckoutSession expires one checkout session through the configured Stripe adapter.
func (s *PaymentService) expireCheckoutSession(secret, sessionID string) error {
	if s.expireStripeCheckoutSessionFn != nil {
		return s.expireStripeCheckoutSessionFn(secret, sessionID)
	}
	return s.expireStripeCheckoutSession(secret, sessionID)
}

func (s *PaymentService) expireStripeCheckoutSession(secret, sessionID string) error {
	req, err := http.NewRequest(http.MethodPost, "https://api.stripe.com/v1/checkout/sessions/"+url.PathEscape(strings.TrimSpace(sessionID))+"/expire", strings.NewReader(""))
	if err != nil {
		return errors.New("失效支付会话失败")
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return upstream.SafeUpstreamError(err, "stripe")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return upstream.SafeUpstreamError(err, "stripe")
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	var apiErr stripeCheckoutSessionResponse
	if err := json.Unmarshal(body, &apiErr); err == nil && apiErr.Error != nil && strings.TrimSpace(apiErr.Error.Message) != "" {
		// 旧会话已失效 / 已完成时 Stripe 会返回 4xx；这种情况说明旧入口已不可继续付款，可视为收口成功。
		if strings.Contains(strings.ToLower(apiErr.Error.Message), "already expired") ||
			strings.Contains(strings.ToLower(apiErr.Error.Message), "completed") {
			return nil
		}
		return upstream.SafeUpstreamHTTPError("stripe", resp.StatusCode)
	}
	return upstream.SafeUpstreamHTTPError("stripe", resp.StatusCode)
}

// CreateCheckoutSession reserves an order and charges its stored snapshot, reusing a pending checkout on retries.
func (s *PaymentService) CreateCheckoutSession(ctx context.Context, userID string, req *CreateCheckoutRequest) (*CreateCheckoutResponse, error) {
	logging.InfoCtx(ctx, "[Payment] 开始创建支付会话: userID=%s planID=%s", userID, strings.TrimSpace(req.PlanID))

	checkoutConfig, err := s.checkoutConfig()
	if err != nil {
		logging.InfoCtx(ctx, "[Payment] Stripe 配置缺失，无法创建支付会话: userID=%s planID=%s hasSecret=%t hasSuccessURL=%t hasCancelURL=%t",
			userID, strings.TrimSpace(req.PlanID), checkoutConfig != nil && checkoutConfig.StripeSecret != "", checkoutConfig != nil && checkoutConfig.SuccessURL != "", checkoutConfig != nil && checkoutConfig.CancelURL != "")
		if errors.Is(err, ErrStripeNotConfigured) {
			return nil, ErrStripeNotConfigured
		}
		return nil, err
	}
	stripeSecret := strings.TrimSpace(checkoutConfig.StripeSecret)
	successURL := strings.TrimSpace(checkoutConfig.SuccessURL)
	cancelURL := strings.TrimSpace(checkoutConfig.CancelURL)
	if stripeSecret == "" || successURL == "" || cancelURL == "" {
		logging.InfoCtx(ctx, "[Payment] Stripe 配置缺失，无法创建支付会话: userID=%s planID=%s hasSecret=%t hasSuccessURL=%t hasCancelURL=%t",
			userID, strings.TrimSpace(req.PlanID), stripeSecret != "", successURL != "", cancelURL != "")
		return nil, ErrStripeNotConfigured
	}

	user, err := s.checkoutUser(userID)
	if err != nil {
		logging.InfoCtx(ctx, "[Payment] 查询用户套餐分组失败: userID=%s planID=%s err=%v", userID, strings.TrimSpace(req.PlanID), err)
		return nil, errors.New("获取用户信息失败")
	}
	_ = user
	planGroup := ""

	plan, err := s.checkoutPlan(strings.TrimSpace(req.PlanID), planGroup)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logging.InfoCtx(ctx, "[Payment] 方案不存在、未启用或不属于用户分组: userID=%s planID=%s planGroup=%s", userID, strings.TrimSpace(req.PlanID), planGroup)
			return nil, ErrPlanNotFound
		}
		logging.InfoCtx(ctx, "[Payment] 查询方案失败: userID=%s planID=%s planGroup=%s err=%v", userID, strings.TrimSpace(req.PlanID), planGroup, err)
		return nil, errors.New("获取方案失败")
	}

	paymentMethods := checkoutConfig.PaymentMethods

	now := time.Now().UTC()
	if err := s.expirePendingCheckoutPayments(ctx, userID, plan.ID, now); err != nil {
		return nil, err
	}

	payment, err := s.reserveCheckoutPayment(userID, plan, now)
	if err != nil {
		logging.InfoCtx(ctx, "[Payment] 占位 pending 订单失败: userID=%s planID=%s err=%v", userID, plan.ID, err)
		return nil, err
	}

	// 已经回填了 checkoutUrl 的 pending：第二个 tab 直接复用，不再调 Stripe。
	if strings.TrimSpace(payment.CheckoutURL) != "" {
		logging.InfoCtx(ctx, "[Payment] 复用待支付订单: userID=%s planID=%s paymentID=%s sessionID=%s",
			userID, plan.ID, payment.ID, payment.StripeSessionID)
		return &CreateCheckoutResponse{URL: payment.CheckoutURL}, nil
	}

	// 套餐可能在首次创建失败后被改价；收费和履约必须共用订单快照。
	// 使用副本保留展示字段，不改写当前套餐；并发重试仍共用 paymentId 幂等键。
	checkoutPlan := *plan
	checkoutPlan.Price = payment.Amount
	checkoutPlan.Currency = payment.Currency
	checkoutPlan.Days = payment.Days
	sess, err := s.createCheckoutSession(ctx, stripeSecret, successURL, cancelURL, userID, &checkoutPlan, paymentMethods, payment.ID)
	if err != nil {
		logging.InfoCtx(ctx, "[Payment] Stripe 会话创建失败: userID=%s planID=%s paymentID=%s err=%v", userID, plan.ID, payment.ID, err)
		return nil, err
	}

	if err := s.backfillCheckout(payment.ID, sess.ID, strings.TrimSpace(sess.URL)); err != nil {
		logging.InfoCtx(ctx, "[Payment] 回填 Stripe sessionId 失败: userID=%s planID=%s paymentID=%s sessionID=%s err=%v",
			userID, plan.ID, payment.ID, sess.ID, err)
		return nil, errors.New("创建支付记录失败")
	}

	expiresAtStr := ""
	if payment.ExpiresAt != nil {
		expiresAtStr = payment.ExpiresAt.UTC().Format(time.RFC3339)
	}
	logging.InfoCtx(ctx, "[Payment] 创建支付会话成功: userID=%s planID=%s paymentID=%s sessionID=%s amount=%d currency=%s days=%d expiresAt=%s methods=%v",
		userID, plan.ID, payment.ID, sess.ID, payment.Amount, payment.Currency, payment.Days, expiresAtStr, paymentMethods)

	return &CreateCheckoutResponse{URL: sess.URL}, nil
}

// checkoutConfig loads Stripe checkout settings from the configured source.
func (s *PaymentService) checkoutConfig() (*checkoutConfig, error) {
	if s.getCheckoutConfig != nil {
		return s.getCheckoutConfig()
	}
	configService := configpkg.NewConfigService()
	cfg := &checkoutConfig{
		StripeSecret: strings.TrimSpace(configService.GetString("STRIPE_SECRET_KEY")),
		SuccessURL:   strings.TrimSpace(configService.GetString("STRIPE_SUCCESS_URL")),
		CancelURL:    strings.TrimSpace(configService.GetString("STRIPE_CANCEL_URL")),
	}
	if cfg.StripeSecret == "" || cfg.SuccessURL == "" || cfg.CancelURL == "" {
		return cfg, ErrStripeNotConfigured
	}
	paymentMethods, err := configService.GetStripeAllowedPaymentMethods()
	if err != nil {
		return cfg, err
	}
	cfg.PaymentMethods = paymentMethods
	return cfg, nil
}

// checkoutUser loads the user fields needed for checkout plan-group selection.
func (s *PaymentService) checkoutUser(userID string) (*models.User, error) {
	if s.getCheckoutUser != nil {
		return s.getCheckoutUser(userID)
	}
	var user models.User
	if err := db.DB.Select("id", "plan_group").Where("id = ?", userID).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

// checkoutPlan loads an active plan in the user's effective plan group.
func (s *PaymentService) checkoutPlan(planID, planGroup string) (*models.Plan, error) {
	if s.getCheckoutPlan != nil {
		return s.getCheckoutPlan(planID, planGroup)
	}
	var plan models.Plan
	if err := db.DB.Where("id = ? AND \"is_active\" = ?", planID, true).First(&plan).Error; err != nil {
		return nil, err
	}
	return &plan, nil
}

// expirePendingCheckoutPayments closes expired pending payments before creating a checkout session.
func (s *PaymentService) expirePendingCheckoutPayments(ctx context.Context, userID, planID string, now time.Time) error {
	if s.expirePendingPaymentsFn != nil {
		return s.expirePendingPaymentsFn(userID, planID, now)
	}
	return s.expirePendingPayments(ctx, userID, planID, now)
}

// reserveCheckoutPayment reserves or reuses the single pending payment for this user and plan.
func (s *PaymentService) reserveCheckoutPayment(userID string, plan *models.Plan, now time.Time) (*models.Payment, error) {
	if s.reservePendingPaymentFn != nil {
		return s.reservePendingPaymentFn(userID, plan, now)
	}
	return s.reservePendingPayment(userID, plan, now)
}

// createCheckoutSession creates the Stripe checkout session through the configured adapter.
func (s *PaymentService) createCheckoutSession(ctx context.Context, secret, successURL, cancelURL, userID string, plan *models.Plan, paymentMethods []string, paymentID string) (*stripeCheckoutSessionResponse, error) {
	if s.createStripeCheckoutSessionFn != nil {
		return s.createStripeCheckoutSessionFn(secret, successURL, cancelURL, userID, plan, paymentMethods, paymentID)
	}
	return s.createStripeCheckoutSession(ctx, secret, successURL, cancelURL, userID, plan, paymentMethods, paymentID)
}

// backfillCheckout writes the Stripe session id and checkout URL back to the payment row.
func (s *PaymentService) backfillCheckout(paymentID, sessionID, checkoutURL string) error {
	if s.backfillCheckoutSession != nil {
		return s.backfillCheckoutSession(paymentID, sessionID, checkoutURL)
	}
	return db.DB.Model(&models.Payment{}).
		Where("id = ?", paymentID).
		Updates(map[string]interface{}{
			"stripe_session_id": sessionID,
			"checkout_url":      strings.TrimSpace(checkoutURL),
		}).Error
}

// reservePendingPayment 在事务里 INSERT 一条 pending 占位行（status='pending', stripeSessionId=”）。
//
// 同 (userId, planId) 唯一冲突时，回查现有 pending 行返回。partial unique
// uq_payments_pending_user_plan WHERE status='pending' 保证全表只能存在一条 pending。
func (s *PaymentService) reservePendingPayment(userID string, plan *models.Plan, now time.Time) (*models.Payment, error) {
	location := s.businessTimezone()
	expiresAt := now.Add(pendingCheckoutTTL)
	payment := models.Payment{
		UserID:      userID,
		PlanID:      plan.ID,
		Amount:      plan.Price,
		Currency:    plan.Currency,
		Days:        plan.Days,
		Status:      models.PaymentPending,
		ExpiresAt:   &expiresAt,
		CheckoutURL: "",
	}

	tx := db.DB.Begin()
	if tx.Error != nil {
		return nil, errors.New("创建支付记录失败")
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
			panic(r)
		}
	}()

	// 锁住 user 与 plan 行避免并发履约穿越（fulfillPayment 也按同样顺序加锁）。
	var lockedUser models.User
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", userID).First(&lockedUser).Error; err != nil {
		tx.Rollback()
		return nil, errors.New("获取用户信息失败")
	}
	var lockedPlan models.Plan
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", plan.ID).First(&lockedPlan).Error; err != nil {
		tx.Rollback()
		return nil, errors.New("获取方案失败")
	}

	if !lockedPlan.IsActive {
		tx.Rollback()
		return nil, ErrPlanNotFound
	}
	if err := entitlementpkg.ValidateCatalog(tx); err != nil {
		tx.Rollback()
		return nil, err
	}
	owned, err := entitlementpkg.Load(tx, userID)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	ranks, err := entitlementpkg.Ranks(tx)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if _, err = entitlementpkg.Grant(owned, lockedPlan.EntitlementBenefits(), ranks, now, location); err != nil {
		tx.Rollback()
		return nil, err
	}
	payment.Benefits = lockedPlan.EntitlementBenefits()
	payment.Amount, payment.Currency, payment.Days = lockedPlan.Price, lockedPlan.Currency, lockedPlan.Days

	result := tx.Clauses(clause.OnConflict{
		Columns:     []clause.Column{{Name: "user_id"}, {Name: "plan_id"}},
		TargetWhere: clause.Where{Exprs: []clause.Expression{clause.Eq{Column: "status", Value: string(models.PaymentPending)}}},
		DoNothing:   true,
	}).Create(&payment)
	if result.Error != nil {
		tx.Rollback()
		return nil, errors.New("创建支付记录失败")
	}

	if result.RowsAffected == 0 {
		// 冲突：回查已存在的 pending 行复用。
		var existing models.Payment
		if err := tx.Where(`"user_id" = ? AND "plan_id" = ? AND status = ?`, userID, plan.ID, models.PaymentPending).
			Order(`"created_at" ASC`).
			First(&existing).Error; err != nil {
			tx.Rollback()
			return nil, errors.New("创建支付记录失败")
		}
		if err := tx.Commit().Error; err != nil {
			return nil, errors.New("创建支付记录失败")
		}
		return &existing, nil
	}

	if err := tx.Commit().Error; err != nil {
		return nil, errors.New("创建支付记录失败")
	}
	return &payment, nil
}

func (s *PaymentService) createStripeCheckoutSession(ctx context.Context, secret, successURL, cancelURL, userID string, plan *models.Plan, paymentMethods []string, paymentID string) (*stripeCheckoutSessionResponse, error) {
	form := url.Values{}
	form.Set("mode", "payment")
	form.Set("success_url", successURL)
	form.Set("cancel_url", cancelURL)
	form.Set("line_items[0][price_data][currency]", plan.Currency)
	form.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(plan.Price, 10))
	form.Set("line_items[0][price_data][product_data][name]", plan.Name)
	if description := strings.TrimSpace(plan.Description); description != "" {
		form.Set("line_items[0][price_data][product_data][description]", description)
	}
	form.Set("line_items[0][quantity]", "1")
	form.Set("metadata[user_id]", userID)
	form.Set("metadata[plan_id]", plan.ID)
	form.Set("metadata[days]", strconv.Itoa(plan.Days))
	form.Set("metadata[payment_id]", paymentID)
	for _, method := range paymentMethods {
		form.Add("payment_method_types[]", method)
	}

	req, err := http.NewRequest(http.MethodPost, "https://api.stripe.com/v1/checkout/sessions", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, errors.New("创建支付会话失败")
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// Idempotency-Key 绑定在 paymentId 上：并发占位拿到同一 paymentId 的两个请求，Stripe 会返回同一 Session。
	if strings.TrimSpace(paymentID) != "" {
		req.Header.Set("Idempotency-Key", "checkout:"+paymentID)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, upstream.SafeUpstreamError(err, "stripe")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, upstream.SafeUpstreamError(err, "stripe")
	}

	var result stripeCheckoutSessionResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, upstream.SafeUpstreamError(err, "stripe")
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, upstream.SafeUpstreamHTTPError("stripe", resp.StatusCode)
	}

	if strings.TrimSpace(result.ID) == "" || strings.TrimSpace(result.URL) == "" {
		return nil, errors.New("创建支付会话失败")
	}

	logging.InfoCtx(ctx, "[Payment] Stripe 返回 checkout session: userID=%s planID=%s sessionID=%s", userID, plan.ID, result.ID)

	return &result, nil
}

// stripeWebhookMaxBodyBytes 限制验签前读入内存的请求体大小。
const stripeWebhookMaxBodyBytes = 1 << 20

// HandleWebhook 校验并分发 Stripe 事件；请求体超限时在验签和落库前拒绝。
func (s *PaymentService) HandleWebhook(ctx context.Context, r *http.Request) error {
	webhookSecret := strings.TrimSpace(os.Getenv("STRIPE_WEBHOOK_SECRET"))
	if webhookSecret == "" {
		return ErrStripeNotConfigured
	}

	payload, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, stripeWebhookMaxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			logging.InfoCtx(ctx, "[Payment] Webhook 请求体超限: limitBytes=%d contentLength=%d", tooLarge.Limit, r.ContentLength)
			return ErrStripeWebhookTooLarge
		}
		return errors.New("读取 webhook 请求失败")
	}

	if err := verifyStripeSignature(r.Header.Get("Stripe-Signature"), payload, webhookSecret); err != nil {
		logging.InfoCtx(ctx, "[Payment] Webhook 签名验证失败: err=%v", err)
		return fmt.Errorf("%w: %v", ErrStripeWebhookInvalid, err)
	}

	var event stripeWebhookEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		return fmt.Errorf("%w: %v", ErrStripeWebhookParseFailed, err)
	}

	eventID := strings.TrimSpace(event.ID)
	if eventID == "" {
		logging.InfoCtx(ctx, "[Payment] Stripe webhook 缺少 event.id，忽略: type=%s", event.Type)
		return nil
	}

	logging.InfoCtx(ctx, "[Payment] 收到 Stripe webhook: eventId=%s type=%s sessionID=%s paymentStatus=%s paymentIntent=%s",
		eventID, event.Type,
		strings.TrimSpace(event.Data.Object.ID),
		strings.TrimSpace(event.Data.Object.PaymentStatus),
		strings.TrimSpace(event.Data.Object.PaymentIntent),
	)

	// event.id 级别去重 + 失败重试：
	//   - 首次写入：INSERT ON CONFLICT DO NOTHING，进入业务分发
	//   - 命中冲突：回查 status
	//       processed / skipped → 真正幂等，直接 200 不再分发
	//       received / failed   → 上次未完成或失败，允许重新分发；fulfillPayment / markPaymentFailed
	//                              内部自带状态机幂等检查，并发或重复分发不会破坏数据
	//   这样 Stripe 的自动重试在初次失败 / 进程崩溃后仍能驱动履约。
	dedup := models.StripeWebhookEvent{
		EventID:    eventID,
		EventType:  event.Type,
		Livemode:   event.Livemode,
		ReceivedAt: time.Now().UTC(),
		Status:     models.StripeWebhookEventReceived,
	}
	insertResult := db.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "event_id"}},
		DoNothing: true,
	}).Create(&dedup)
	if insertResult.Error != nil {
		logging.InfoCtx(ctx, "[Payment] webhook 去重落库失败: eventId=%s err=%v", eventID, insertResult.Error)
		return ErrPaymentFailed
	}
	if insertResult.RowsAffected == 0 {
		var existing models.StripeWebhookEvent
		if err := db.DB.Where(`"event_id" = ?`, eventID).First(&existing).Error; err != nil {
			logging.InfoCtx(ctx, "[Payment] webhook 回查去重记录失败: eventId=%s err=%v", eventID, err)
			return ErrPaymentFailed
		}
		if !shouldRedispatchWebhook(existing.Status) {
			logging.InfoCtx(ctx, "[Payment] webhook 已处理过的事件，幂等返回: eventId=%s status=%s", eventID, existing.Status)
			return nil
		}
		// received / failed：允许重新分发，对应 Stripe 自动重试 / 进程崩溃恢复 / 上次失败的幂等重放。
		logging.InfoCtx(ctx, "[Payment] webhook 命中未完成事件，允许重新分发: eventId=%s status=%s", eventID, existing.Status)
		// 把 receivedAt 刷新为本次重投时间，errorMessage 等终态由分发完成后的 UPDATE 覆盖。
		if err := db.DB.Model(&models.StripeWebhookEvent{}).
			Where(`"event_id" = ?`, eventID).
			Updates(map[string]interface{}{
				"status":      models.StripeWebhookEventReceived,
				"received_at": time.Now().UTC(),
			}).Error; err != nil {
			logging.InfoCtx(ctx, "[Payment] webhook 重置 received 状态失败: eventId=%s err=%v", eventID, err)
		}
	}

	eventCreated := time.Time{}
	if event.Created > 0 {
		eventCreated = time.Unix(event.Created, 0).UTC()
	}

	dispatchErr := s.dispatchWebhook(ctx, &event, eventCreated)

	finalStatus := models.StripeWebhookEventProcessed
	var errMessage *string
	switch event.Type {
	case "checkout.session.completed",
		"checkout.session.async_payment_succeeded",
		"checkout.session.async_payment_failed",
		"checkout.session.expired":
		// 上述事件类型走 processed
	default:
		finalStatus = models.StripeWebhookEventSkipped
	}
	if dispatchErr != nil {
		finalStatus = models.StripeWebhookEventFailed
		msg := truncateString(dispatchErr.Error(), 500)
		errMessage = &msg
	}

	processedAt := time.Now().UTC()
	if err := db.DB.Model(&models.StripeWebhookEvent{}).
		Where(`"event_id" = ?`, eventID).
		Updates(map[string]interface{}{
			"processed_at":  processedAt,
			"status":        finalStatus,
			"error_message": errMessage,
		}).Error; err != nil {
		logging.InfoCtx(ctx, "[Payment] webhook 状态回写失败: eventId=%s status=%s err=%v", eventID, finalStatus, err)
	}

	return dispatchErr
}

func (s *PaymentService) dispatchWebhook(ctx context.Context, event *stripeWebhookEvent, eventCreated time.Time) error {
	switch event.Type {
	case "checkout.session.completed":
		// 异步支付方式下 completed 可能先于真实到账，必须确认 paid 才履约。
		if event.Data.Object.PaymentStatus != "paid" {
			logging.InfoCtx(ctx, "[Payment] 忽略未支付完成事件: type=%s sessionID=%s paymentStatus=%s",
				event.Type, strings.TrimSpace(event.Data.Object.ID), strings.TrimSpace(event.Data.Object.PaymentStatus))
			return nil
		}
		return s.dispatchFulfillPayment(ctx, event.Data.Object.ID, event.Data.Object.PaymentIntent, eventCreated, event.Data.Object.Metadata)
	case "checkout.session.async_payment_succeeded":
		return s.dispatchFulfillPayment(ctx, event.Data.Object.ID, event.Data.Object.PaymentIntent, eventCreated, event.Data.Object.Metadata)
	case "checkout.session.async_payment_failed":
		return s.dispatchMarkPaymentFailed(ctx, event.Data.Object.ID, eventCreated)
	case "checkout.session.expired":
		return s.dispatchMarkPaymentExpired(ctx, event.Data.Object.ID)
	default:
		return nil
	}
}

// dispatchFulfillPayment routes a successful Stripe checkout event to the payment fulfillment handler.
func (s *PaymentService) dispatchFulfillPayment(ctx context.Context, sessionID, paymentIntentID string, eventCreated time.Time, metadata map[string]string) error {
	if s.fulfillPaymentFn != nil {
		return s.fulfillPaymentFn(sessionID, paymentIntentID, eventCreated, metadata)
	}
	return s.fulfillPayment(ctx, sessionID, paymentIntentID, eventCreated, metadata)
}

// dispatchMarkPaymentFailed routes a failed async Stripe checkout event to the local failure handler.
func (s *PaymentService) dispatchMarkPaymentFailed(ctx context.Context, sessionID string, eventCreated time.Time) error {
	if s.markPaymentFailedFn != nil {
		return s.markPaymentFailedFn(sessionID, eventCreated)
	}
	return s.markPaymentFailed(ctx, sessionID, eventCreated)
}

// dispatchMarkPaymentExpired routes an expired Stripe checkout event to the local expiry handler.
func (s *PaymentService) dispatchMarkPaymentExpired(ctx context.Context, sessionID string) error {
	if s.markPaymentExpiredFn != nil {
		return s.markPaymentExpiredFn(sessionID)
	}
	return s.MarkPaymentExpired(ctx, sessionID)
}

func truncateString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// shouldRedispatchWebhook 决定命中已有 stripe_webhook_events 行时是否允许重新分发。
//
// 真正幂等结束态（processed / skipped）直接返回 200，不重复履约；
// received / failed 表示上次未完成（崩溃中断 / DB 错误 / 业务返回 5xx），允许 Stripe 重试驱动履约。
//
// 拆出独立函数便于单测覆盖去重状态机，避免回退到"首次失败永不重试"的资金硬故障。
func shouldRedispatchWebhook(status models.StripeWebhookEventStatus) bool {
	switch status {
	case models.StripeWebhookEventProcessed, models.StripeWebhookEventSkipped:
		return false
	default:
		return true
	}
}

func verifyStripeSignature(signatureHeader string, payload []byte, secret string) error {
	timestamp, signatures, err := parseStripeSignature(signatureHeader)
	if err != nil {
		return err
	}

	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("签名时间戳无效")
	}

	if absInt64(time.Now().Unix()-ts) > 300 {
		return errors.New("签名已过期")
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(payload)
	expected := hex.EncodeToString(mac.Sum(nil))

	for _, signature := range signatures {
		if subtle.ConstantTimeCompare([]byte(signature), []byte(expected)) == 1 {
			return nil
		}
	}

	return errors.New("签名不匹配")
}

func parseStripeSignature(signatureHeader string) (string, []string, error) {
	if strings.TrimSpace(signatureHeader) == "" {
		return "", nil, errors.New("缺少签名头")
	}

	parts := strings.Split(signatureHeader, ",")
	timestamp := ""
	signatures := make([]string, 0, 2)

	for _, part := range parts {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			timestamp = kv[1]
		case "v1":
			signatures = append(signatures, kv[1])
		}
	}

	if timestamp == "" || len(signatures) == 0 {
		return "", nil, errors.New("签名头格式错误")
	}

	return timestamp, signatures, nil
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func formatNotifyTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	formatted := t.UTC().Format(time.RFC3339)
	return &formatted
}

// fulfillPayment serializes payment delivery with all other grants, preserving paid facts for manual review.
func (s *PaymentService) fulfillPayment(ctx context.Context, sessionID, paymentIntentID string, eventCreated time.Time, metadata map[string]string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		logging.InfoCtx(ctx, "[Payment] 支付履约失败：缺少 sessionID")
		return ErrPaymentFailed
	}
	logging.InfoCtx(ctx, "[Payment] 开始履约支付")
	location := s.businessTimezone()

	tx := db.DB.Begin()
	if tx.Error != nil {
		logging.InfoCtx(ctx, "[Payment] 开启支付履约事务失败: sessionID=%s err=%v", sid, tx.Error)
		return ErrPaymentFailed
	}

	ref, err := lookupPaymentFulfillmentRef(tx, sid)
	if err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付履约定位订单失败: sessionID=%s err=%v", sid, err)
		return ErrPaymentFailed
	}
	if ref.Status == models.PaymentCompleted || ref.Status == models.PaymentManualReview || ref.Status == models.PaymentResolved {
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付已履约，忽略重复 webhook: paymentID=%s sessionID=%s", ref.ID, sid)
		return nil
	}

	var user models.User
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", ref.UserID).First(&user).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付履约查询用户失败: paymentID=%s userID=%s err=%v", ref.ID, ref.UserID, err)
		return fmt.Errorf("%w: reasonCode=payment_user_lookup_failed paymentId=%s", ErrPaymentFailed, ref.ID)
	}

	var payment models.Payment
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("\"stripe_session_id\" = ? AND \"user_id\" = ?", sid, ref.UserID).
		First(&payment).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付履约复验订单失败: paymentID=%s sessionID=%s userID=%s err=%v", ref.ID, sid, ref.UserID, err)
		return fmt.Errorf("%w: reasonCode=payment_recheck_failed paymentId=%s", ErrPaymentFailed, ref.ID)
	}

	switch successfulPaymentFulfillmentSkipReason(payment, eventCreated) {
	case paymentWebhookSkipNone:
	case paymentWebhookSkipCompleted:
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付已履约，忽略重复 webhook: paymentID=%s sessionID=%s", payment.ID, payment.StripeSessionID)
		return nil
	}

	if payment.Status == models.PaymentManualReview || payment.Status == models.PaymentResolved {
		tx.Rollback()
		return nil
	}
	now := time.Now().UTC()
	oldExpiry := user.ExpiresAt
	planName := ""
	var plan models.Plan
	// A deleted/downlisted product does not change the order's immutable delivery.
	if err := tx.Select("id", "name").Where("id = ?", payment.PlanID).First(&plan).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		tx.Rollback()
		return err
	}
	planName = plan.Name
	reason := ""
	if len(payment.Benefits) == 0 {
		reason = "legacy_snapshot_missing"
	} else {
		err := entitlementpkg.GrantLocked(ctx, tx, &user, payment.Benefits, "payment:"+payment.ID, "system:payment", now, location)
		if errors.Is(err, entitlementpkg.ErrAlreadyOwned) {
			reason = "already_owned"
		} else if errors.Is(err, entitlementpkg.ErrGroupsNotReady) {
			reason = "group_configuration_missing"
		} else if err != nil {
			tx.Rollback()
			return err
		}
	}
	if reason != "" {
		if err := tx.Model(&models.Payment{}).Where("id = ?", payment.ID).Updates(map[string]interface{}{"status": models.PaymentManualReview, "paid_at": now, "manual_review_reason": reason, "stripe_payment_intent_id": paymentIntentID}).Error; err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit().Error; err != nil {
			return err
		}
		logging.InfoCtx(ctx, "[Payment] 已付款订单待人工处理 paymentId=%s userId=%s reason=%s", payment.ID, user.ID, reason)
		return nil
	}
	needsPolicySync := strings.TrimSpace(user.EmbyID) != ""

	payment.Status = models.PaymentCompleted
	if strings.TrimSpace(paymentIntentID) != "" {
		payment.StripePaymentIntentID = paymentIntentID
	}
	if err := tx.Model(&models.Payment{}).
		Where("id = ?", payment.ID).
		Updates(map[string]interface{}{
			"paid_at":                  now,
			"status":                   payment.Status,
			"stripe_payment_intent_id": payment.StripePaymentIntentID,
		}).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付履约保存订单失败: paymentID=%s sessionID=%s err=%v", payment.ID, payment.StripeSessionID, err)
		return ErrPaymentFailed
	}
	// 同步意图随履约事务落库，进程中断后由 Policy worker 接手。
	if needsPolicySync {
		if err := policypkg.EnqueueUserPolicySyncTx(ctx, tx, &user, "payment_fulfillment"); err != nil {
			tx.Rollback()
			logging.InfoCtx(ctx, "[Payment] 支付履约写入 Policy 同步任务失败: paymentID=%s userID=%s err=%v", payment.ID, user.ID, err)
			return ErrPaymentFailed
		}
	}

	if err := tx.Commit().Error; err != nil {
		logging.InfoCtx(ctx, "[Payment] 支付履约提交事务失败: paymentID=%s sessionID=%s err=%v", payment.ID, payment.StripeSessionID, err)
		return ErrPaymentFailed
	}
	logging.InfoCtx(ctx, "[Payment] 支付履约成功: paymentID=%s userID=%s planID=%s sessionID=%s oldExpiresAt=%v newExpiresAt=%s days=%d",
		payment.ID, payment.UserID, payment.PlanID, payment.StripeSessionID, oldExpiry, entitlementExpiryText(user.ExpiresAt), payment.Days)

	if needsPolicySync {
		paymentID := payment.ID
		userIDCopy := user.ID
		async.SafeGoCtx(ctx, "payment.applyEffectivePolicy", func(ctx context.Context) {
			if err := policypkg.NewService(s.embyService).ProcessPendingUserPolicySync(ctx, userIDCopy); err != nil {
				logging.InfoCtx(ctx, "[Payment] 支付履约后同步 Emby Policy 失败: paymentID=%s userID=%s err=%v",
					paymentID, userIDCopy, err)
			}
		})
	}

	paymentPayload := notifierint.PaymentSuccessNotification{
		Benefits: payment.Benefits, BusinessTimezone: location.String(),
		PaymentID:    payment.ID,
		UserID:       user.ID,
		UserName:     user.Username,
		PlanID:       payment.PlanID,
		PlanName:     planName,
		Amount:       payment.Amount,
		Currency:     payment.Currency,
		Days:         payment.Days,
		OldExpiresAt: formatNotifyTime(oldExpiry),
		NewExpiresAt: entitlementExpiryText(user.ExpiresAt),
	}
	async.SafeGoCtx(ctx, "payment.notifySuccess", func(ctx context.Context) {
		if s.notifier == nil || !s.notifier.IsConfigured() {
			return
		}
		s.notifier.NotifyPaymentSuccess(ctx, paymentPayload)
	})

	return nil
}

type paymentFulfillmentRef struct {
	ID     string
	UserID string
	Status models.PaymentStatus
}

// lookupPaymentFulfillmentRef 非锁定定位支付单的稳定用户 ID，使履约事务后续按 user -> payment 顺序加锁。
func lookupPaymentFulfillmentRef(tx *gorm.DB, sessionID string) (*paymentFulfillmentRef, error) {
	var ref paymentFulfillmentRef
	if err := tx.Model(&models.Payment{}).
		Select("id", "user_id", "status").
		Where("\"stripe_session_id\" = ?", sessionID).
		First(&ref).Error; err != nil {
		return nil, err
	}
	return &ref, nil
}

// calculateFulfilledPaymentExpiry 计算支付履约后的用户到期日；有效账号从原到期日累加，空或已过期账号从当前时间起算。
func calculateFulfilledPaymentExpiry(now time.Time, currentExpiry *time.Time, days int) time.Time {
	if currentExpiry == nil || currentExpiry.Before(now) {
		return now.AddDate(0, 0, days)
	}
	return currentExpiry.AddDate(0, 0, days)
}

func (s *PaymentService) markPaymentFailed(ctx context.Context, sessionID string, eventCreated time.Time) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		logging.InfoCtx(ctx, "[Payment] 标记支付失败时缺少 sessionID")
		return ErrPaymentFailed
	}

	if err := s.markFailedSession(ctx, sid, eventCreated); err != nil {
		return ErrPaymentFailed
	}
	return nil
}

// markFailedSession marks a local payment as failed through the configured store.
func (s *PaymentService) markFailedSession(ctx context.Context, sessionID string, eventCreated time.Time) error {
	if s.markPaymentFailedSession != nil {
		return s.markPaymentFailedSession(sessionID, eventCreated)
	}
	return s.markPaymentFailedWithDB(ctx, sessionID, eventCreated)
}

func (s *PaymentService) markPaymentFailedWithDB(ctx context.Context, sessionID string, eventCreated time.Time) error {
	tx := db.DB.Begin()
	if tx.Error != nil {
		return ErrPaymentFailed
	}

	var payment models.Payment
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("\"stripe_session_id\" = ?", sessionID).
		First(&payment).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 标记支付失败查询订单失败: sessionID=%s err=%v", strings.TrimSpace(sessionID), err)
		return ErrPaymentFailed
	}

	switch failedPaymentMarkSkipReason(payment, eventCreated) {
	case paymentWebhookSkipNone:
	case paymentWebhookSkipCompleted:
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付已完成，忽略失败回调: paymentID=%s sessionID=%s", payment.ID, payment.StripeSessionID)
		return nil
	case paymentWebhookSkipExpired:
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付已过期，忽略失败回调: paymentID=%s sessionID=%s", payment.ID, payment.StripeSessionID)
		return nil
	case paymentWebhookSkipFailed:
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 支付已失败，忽略重复失败回调: paymentID=%s sessionID=%s", payment.ID, payment.StripeSessionID)
		return nil
	case paymentWebhookSkipOutOfOrder:
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 忽略乱序支付失败事件: paymentID=%s sessionID=%s eventCreated=%s paymentUpdatedAt=%s",
			payment.ID, payment.StripeSessionID, eventCreated.Format(time.RFC3339), payment.UpdatedAt.Format(time.RFC3339))
		return nil
	}

	payment.Status = models.PaymentFailed
	if err := tx.Model(&models.Payment{}).
		Where("id = ?", payment.ID).
		Update("status", payment.Status).Error; err != nil {
		tx.Rollback()
		logging.InfoCtx(ctx, "[Payment] 标记支付失败保存订单失败: paymentID=%s sessionID=%s err=%v", payment.ID, payment.StripeSessionID, err)
		return ErrPaymentFailed
	}

	if err := tx.Commit().Error; err != nil {
		logging.InfoCtx(ctx, "[Payment] 标记支付失败提交事务失败: paymentID=%s sessionID=%s err=%v", payment.ID, payment.StripeSessionID, err)
		return ErrPaymentFailed
	}
	logging.InfoCtx(ctx, "[Payment] 已标记支付失败: paymentID=%s userID=%s planID=%s sessionID=%s", payment.ID, payment.UserID, payment.PlanID, payment.StripeSessionID)
	return nil
}

// MarkPaymentExpired 处理 checkout.session.expired：把本地仍在 pending 的订单收口为 expired。
//
// RowsAffected=0 视为已收口（noop），可能是被 expirePendingPayments 提前收口或被并发 webhook 抢先处理。
func (s *PaymentService) MarkPaymentExpired(ctx context.Context, sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return ErrPaymentFailed
	}

	rowsAffected, err := s.markExpiredSession(sid)
	if err != nil {
		logging.InfoCtx(ctx, "[Payment] 标记 checkout 过期失败: sessionID=%s err=%v", sid, err)
		return ErrPaymentFailed
	}
	if rowsAffected == 0 {
		logging.InfoCtx(ctx, "[Payment] 收到 checkout.session.expired 但本地无 pending 订单可收口: sessionID=%s", sid)
		return nil
	}
	logging.InfoCtx(ctx, "[Payment] 已按 webhook 标记支付过期: sessionID=%s rowsAffected=%d", sid, rowsAffected)
	return nil
}

func (s *PaymentService) markExpiredSession(sessionID string) (int64, error) {
	if s.markPaymentExpiredSession != nil {
		return s.markPaymentExpiredSession(sessionID)
	}
	result := db.DB.Model(&models.Payment{}).
		Where(`"stripe_session_id" = ? AND status = ?`, sessionID, models.PaymentPending).
		Updates(map[string]interface{}{"status": models.PaymentExpired})
	return result.RowsAffected, result.Error
}

// hideReviewFields 清除只供管理端使用的人工处理信息与 Stripe 标识。
func hideReviewFields(payment *models.Payment) {
	payment.ManualReviewReason = ""
	payment.ResolutionNote = ""
	payment.ResolvedBy = ""
	payment.StripeSessionID = ""
	payment.StripePaymentIntentID = ""
	payment.CheckoutURL = ""
}

func (s *PaymentService) GetUserPayments(ctx context.Context, userID string, req *GetPaymentsRequest) (*GetPaymentsResponse, error) {
	return s.getPayments(ctx, userID, req, false)
}

func (s *PaymentService) GetAllPayments(ctx context.Context, req *GetPaymentsRequest) (*GetPaymentsResponse, error) {
	if req.Operator {
		req.UserID = strings.TrimSpace(req.UserID)
		req.OrderID = strings.TrimSpace(req.OrderID)
		if req.UserID == "" && req.OrderID == "" {
			return nil, ErrOperatorPaymentScope
		}
	}
	return s.getPayments(ctx, "", req, true)
}

func (s *PaymentService) getPayments(ctx context.Context, userID string, req *GetPaymentsRequest, isAdmin bool) (*GetPaymentsResponse, error) {
	if !isAdmin {
		if err := s.expirePendingPayments(ctx, userID, "", time.Now().UTC()); err != nil {
			return nil, err
		}
	} else if !req.Operator {
		// 运营查询只读取订单状态，禁止触发批量过期或关闭支付会话。
		if err := s.expirePendingPayments(ctx, strings.TrimSpace(req.UserID), strings.TrimSpace(req.PlanID), time.Now().UTC()); err != nil {
			return nil, err
		}
	}

	page := req.Page
	if page < 1 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize < 1 {
		pageSize = 10
	}

	query := db.DB.Model(&models.Payment{})
	if isAdmin {
		if req.Operator {
			query = query.Select("id", "user_id", "plan_id", "benefits", "amount", "currency", "days", "status", "expires_at", "paid_at", "created_at", "updated_at")
			if req.OrderID != "" {
				query = query.Where("id = ?", req.OrderID)
			}
		}
		if strings.TrimSpace(req.UserID) != "" {
			query = query.Where("\"user_id\" = ?", req.UserID)
		}
	} else {
		query = query.Where("\"user_id\" = ?", userID)
	}
	if strings.TrimSpace(req.PlanID) != "" {
		query = query.Where("\"plan_id\" = ?", strings.TrimSpace(req.PlanID))
	}
	if status := normalizePaymentStatusFilter(req.Status); status != "" {
		query = query.Where("status = ?", status)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, errors.New("获取支付记录失败")
	}

	var rows []models.Payment
	offset := (page - 1) * pageSize
	if err := query.Order("\"created_at\" DESC").Offset(offset).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, errors.New("获取支付记录失败")
	}

	planIDs := make([]string, 0, len(rows))
	userIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		planIDs = append(planIDs, row.PlanID)
		userIDs = append(userIDs, row.UserID)
	}

	planNameMap := make(map[string]string, len(planIDs))
	if len(planIDs) > 0 {
		var plans []models.Plan
		if err := db.DB.Select("id", "name").Where("id IN ?", planIDs).Find(&plans).Error; err != nil {
			return nil, errors.New("获取支付记录失败")
		}
		for i := range plans {
			planNameMap[plans[i].ID] = plans[i].Name
		}
	}

	usernameMap := make(map[string]string, len(userIDs))
	if isAdmin && len(userIDs) > 0 {
		var users []models.User
		if err := db.DB.Select("id", "username").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return nil, errors.New("获取支付记录失败")
		}
		for i := range users {
			usernameMap[users[i].ID] = users[i].Username
		}
	}

	result := make([]PaymentWithMeta, len(rows))
	for i, row := range rows {
		result[i] = PaymentWithMeta{
			Payment:  row,
			PlanName: planNameMap[row.PlanID],
		}
		if isAdmin {
			result[i].Username = usernameMap[row.UserID]
		} else {
			hideReviewFields(&result[i].Payment)
		}
	}

	return &GetPaymentsResponse{
		Data:       result,
		Total:      total,
		Page:       page,
		PageSize:   pageSize,
		TotalPages: int(math.Ceil(float64(total) / float64(pageSize))),
	}, nil
}

func normalizePaymentStatusFilter(raw string) models.PaymentStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(models.PaymentPending):
		return models.PaymentPending
	case string(models.PaymentManualReview):
		return models.PaymentManualReview
	case string(models.PaymentResolved):
		return models.PaymentResolved
	case string(models.PaymentCompleted):
		return models.PaymentCompleted
	case string(models.PaymentExpired):
		return models.PaymentExpired
	case string(models.PaymentFailed):
		return models.PaymentFailed
	default:
		return ""
	}
}

// entitlementExpiryText renders permanent grants without fabricating an expiry instant.
func entitlementExpiryText(expiresAt *time.Time) string {
	if expiresAt == nil {
		return "永久"
	}
	return expiresAt.Format(time.RFC3339)
}

// businessTimezone resolves the one global business timezone before transaction entry.
func (s *PaymentService) businessTimezone() *time.Location {
	if s.loadTimezone != nil {
		return s.loadTimezone()
	}
	return configpkg.LoadConfiguredTimezone()
}
