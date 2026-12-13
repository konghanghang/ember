package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
	mediapkg "github.com/konghang/ember/backend/internal/services/media"
	p115accountpkg "github.com/konghang/ember/backend/internal/services/p115account"
	paymentpkg "github.com/konghang/ember/backend/internal/services/payment"
	playbackpkg "github.com/konghang/ember/backend/internal/services/playback"
	subscriptionpkg "github.com/konghang/ember/backend/internal/services/subscription"
	"gorm.io/gorm"
)

type stubSelfSubscriptionService struct {
	getPaginatedFn func(userID string, status *models.SubscriptionStatus, page, pageSize int) (*subscriptionpkg.GetAllSubscriptionsResponse, error)
	deleteFn       func(subscriptionID, userID string) error
	resubmitFn     func(userID, subscriptionID string, req subscriptionpkg.ResubmitSubscriptionRequest) (*subscriptionpkg.CreateSubscriptionResult, error)
}

func (s *stubSelfSubscriptionService) GetUserSubscriptionsPaginated(userID string, status *models.SubscriptionStatus, page, pageSize int) (*subscriptionpkg.GetAllSubscriptionsResponse, error) {
	return s.getPaginatedFn(userID, status, page, pageSize)
}

func (s *stubSelfSubscriptionService) DeleteSubscription(ctx context.Context, subscriptionID, userID string) error {
	return s.deleteFn(subscriptionID, userID)
}

func (s *stubSelfSubscriptionService) ResubmitSubscriptionWithResult(ctx context.Context, userID, subscriptionID string, req subscriptionpkg.ResubmitSubscriptionRequest) (*subscriptionpkg.CreateSubscriptionResult, error) {
	return s.resubmitFn(userID, subscriptionID, req)
}

type stubSelfMediaService struct {
	configured bool
	cfg        mediapkg.EmbyAccessConfig
	cfgErr     error
	items      []embyint.EmbyItem
	itemsErr   error
}

func (s *stubSelfMediaService) IsEmbyConfigured() bool { return s.configured }
func (s *stubSelfMediaService) GetEmbyConfig() (mediapkg.EmbyAccessConfig, error) {
	return s.cfg, s.cfgErr
}
func (s *stubSelfMediaService) GetLatestItems(ctx context.Context, embyUserID, itemType string, limit int) ([]embyint.EmbyItem, error) {
	return s.items, s.itemsErr
}

type stubSelfProfileService struct {
	resp *playbackpkg.UserPlaybackProfileResponse
	err  error
}

func (s *stubSelfProfileService) GetUserProfile(ctx context.Context, userID string, query playbackpkg.PlaybackProfileQuery) (*playbackpkg.UserPlaybackProfileResponse, error) {
	return s.resp, s.err
}

type stubSelfRankingService struct {
	res *playbackpkg.RankingResult
	err error
}

func (s *stubSelfRankingService) GetLatestRanking(ctx context.Context, period models.RankingPeriod) (*playbackpkg.RankingResult, error) {
	return s.res, s.err
}

type stubSelfPaymentService struct {
	plans       []paymentpkg.PlanView
	plansErr    error
	checkout    *paymentpkg.CreateCheckoutResponse
	checkoutErr error
}

func (s *stubSelfPaymentService) GetPlansForUser(userID string) ([]paymentpkg.PlanView, error) {
	return s.plans, s.plansErr
}

func (s *stubSelfPaymentService) CreateCheckoutSession(ctx context.Context, userID string, req *paymentpkg.CreateCheckoutRequest) (*paymentpkg.CreateCheckoutResponse, error) {
	return s.checkout, s.checkoutErr
}

type stubSelfP115Service struct {
	account    *p115accountpkg.PersonalAccountSummary
	accountErr error
	usage      *p115accountpkg.PersonalUsageSummary
	usageErr   error
}

func (s *stubSelfP115Service) GetPersonalAccount(ctx context.Context, userID string) (*p115accountpkg.PersonalAccountSummary, error) {
	return s.account, s.accountErr
}

func (s *stubSelfP115Service) GetPersonalUsage(ctx context.Context, userID string) (*p115accountpkg.PersonalUsageSummary, error) {
	return s.usage, s.usageErr
}

func boundTestUser(telegramID int64) (*models.User, error) {
	if telegramID != 1001 {
		return nil, gorm.ErrRecordNotFound
	}
	return &models.User{
		ID:       "user_1",
		Username: "alice",
		EmbyID:   "emby_1",
	}, nil
}

func TestTelegramSelfServiceSubscriptionsFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)

	handler := &TelegramSelfServiceHandler{
		findUserByTelegramID: boundTestUser,
		subscription: &stubSelfSubscriptionService{
			getPaginatedFn: func(userID string, status *models.SubscriptionStatus, page, pageSize int) (*subscriptionpkg.GetAllSubscriptionsResponse, error) {
				if userID != "user_1" || page != 2 || pageSize != 5 {
					t.Fatalf("unexpected args: userID=%s page=%d pageSize=%d", userID, page, pageSize)
				}
				return &subscriptionpkg.GetAllSubscriptionsResponse{
					Data: []subscriptionpkg.SubscriptionWithUser{
						{Subscription: models.Subscription{ID: "sub_1", Name: "Dune", Status: models.SubscriptionPending}},
					},
					Total: 6,
				}, nil
			},
			deleteFn: func(subscriptionID, userID string) error {
				if subscriptionID == "sub_done" {
					return subscriptionpkg.ErrSubscriptionDeleteState
				}
				return nil
			},
			resubmitFn: func(userID, subscriptionID string, req subscriptionpkg.ResubmitSubscriptionRequest) (*subscriptionpkg.CreateSubscriptionResult, error) {
				if req.Note != "请帮忙补 4K" {
					t.Fatalf("unexpected note: %q", req.Note)
				}
				return &subscriptionpkg.CreateSubscriptionResult{AutoApproved: true}, nil
			},
		},
	}

	// 1. GetSubscriptions
	ctx, rec := newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/subscriptions", []byte(`{"telegramId":1001,"page":2,"pageSize":5}`))
	handler.GetSubscriptions(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Unbound user rejected
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/subscriptions", []byte(`{"telegramId":9999}`))
	handler.GetSubscriptions(ctx)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unbound user, got %d", rec.Code)
	}

	// 3. DeleteSubscription success via query
	ctx, rec = newTestTelegramContext(http.MethodDelete, "/api/v1/internal/telegram/subscriptions/sub_1?telegramId=1001", nil)
	ctx.Params = gin.Params{{Key: "id", Value: "sub_1"}}
	handler.DeleteSubscription(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 4. DeleteSubscription conflict
	ctx, rec = newTestTelegramContext(http.MethodDelete, "/api/v1/internal/telegram/subscriptions/sub_done?telegramId=1001", nil)
	ctx.Params = gin.Params{{Key: "id", Value: "sub_done"}}
	handler.DeleteSubscription(ctx)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d", rec.Code)
	}

	// 5. ResubmitSubscription success
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/subscriptions/sub_rej/resubmit", []byte(`{"telegramId":1001,"note":"  请帮忙补 4K  "}`))
	ctx.Params = gin.Params{{Key: "id", Value: "sub_rej"}}
	handler.ResubmitSubscription(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestTelegramSelfServiceLatestAnalyticsRankingPaymentAndServer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hourlyUsed := 2
	dailyUsed := 4
	maxStreams := 3
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	handler := &TelegramSelfServiceHandler{
		findUserByTelegramID: boundTestUser,
		media: &stubSelfMediaService{
			configured: true,
			cfg:        mediapkg.EmbyAccessConfig{URL: "https://emby.example.com", GatewayURL: "https://gw.example.com"},
			items:      []embyint.EmbyItem{{ID: "item_1", Name: "Interstellar", Type: "Movie", ProductionYear: 2014}},
		},
		playbackProfile: &stubSelfProfileService{
			resp: &playbackpkg.UserPlaybackProfileResponse{
				Data: playbackpkg.UserPlaybackProfile{
					UserID:                     "user_1",
					Username:                   "alice",
					Range:                      "7d",
					TotalPlayCount:             10,
					TotalPlayDuration:          3600,
					TotalPlayDurationFormatted: "1小时",
					ActiveDays:                 4,
				},
			},
		},
		ranking: &stubSelfRankingService{
			res: &playbackpkg.RankingResult{
				Period:      models.RankingDaily,
				SnapshotAt:  now,
				PeriodStart: now.AddDate(0, 0, -1),
				PeriodEnd:   now,
				Movies:      []playbackpkg.RankingResultItem{{Rank: 1, ItemName: "Dune", PlayCount: 5, Duration: 7200}},
			},
		},
		payment: &stubSelfPaymentService{
			plans: []paymentpkg.PlanView{
				{
					Plan:        models.Plan{ID: "plan_1", Name: "月卡", Price: 1500, Currency: "cny", Days: 30},
					Purchasable: true,
				},
			},
			checkout: &paymentpkg.CreateCheckoutResponse{URL: "https://checkout.stripe.com/pay/cs_1"},
		},
		p115: &stubSelfP115Service{
			account: &p115accountpkg.PersonalAccountSummary{
				Status:               models.P115AccountStatusActive,
				Enabled:              true,
				MaxConcurrentStreams: &maxStreams,
			},
			usage: &p115accountpkg.PersonalUsageSummary{
				UsageAvailable:      true,
				TransferHourlyUsed:  &hourlyUsed,
				TransferHourlyLimit: 5,
				TransferDailyUsed:   &dailyUsed,
				TransferDailyLimit:  10,
			},
		},
		loadTZ: func() *time.Location { return time.UTC },
	}

	// Latest
	ctx, rec := newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/media/latest", []byte(`{"telegramId":1001,"type":"Movie","limit":5}`))
	handler.GetLatestMedia(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("latest expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Analytics
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/profile/analytics", []byte(`{"telegramId":1001,"range":"7d"}`))
	handler.GetProfileAnalytics(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("analytics expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Ranking
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/rankings/latest", []byte(`{"telegramId":1001,"period":"daily"}`))
	handler.GetLatestRanking(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("ranking expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Plans + Checkout
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/payments/plans", []byte(`{"telegramId":1001}`))
	handler.GetPaymentPlans(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("plans expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/payments/checkout", []byte(`{"telegramId":1001,"planId":"plan_1"}`))
	handler.CreatePaymentCheckout(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("checkout expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Server info with p115 summary
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/server-info", []byte(`{"telegramId":1001}`))
	handler.GetServerInfo(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("server-info expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var serverResp struct {
		EmbyURL     string               `json:"embyUrl"`
		Username    string               `json:"username"`
		P115Summary *telegramP115Summary `json:"p115Summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &serverResp); err != nil {
		t.Fatalf("decode server-info failed: %v", err)
	}
	if serverResp.EmbyURL != "https://emby.example.com" || serverResp.P115Summary == nil || serverResp.P115Summary.DailyLimit != 10 {
		t.Fatalf("unexpected server-info payload: %+v", serverResp)
	}

	// Stripe unconfigured maps to 503
	handler.payment = &stubSelfPaymentService{checkoutErr: paymentpkg.ErrStripeNotConfigured}
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/payments/checkout", []byte(`{"telegramId":1001,"planId":"plan_1"}`))
	handler.CreatePaymentCheckout(ctx)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when stripe not configured, got %d", rec.Code)
	}

	// p115 failure degrades gracefully
	handler.p115 = &stubSelfP115Service{accountErr: errors.New("redis down"), usageErr: errors.New("redis down")}
	ctx, rec = newTestTelegramContext(http.MethodPost, "/api/v1/internal/telegram/server-info", []byte(`{"telegramId":1001}`))
	handler.GetServerInfo(ctx)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 even when p115 fails, got %d", rec.Code)
	}
}
