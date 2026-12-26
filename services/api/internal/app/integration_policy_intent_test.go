package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	redemptionpkg "github.com/konghang/ember/backend/internal/services/redemption"
)

// gatedFakeEmby 在放行前挂住 Policy 读取，用来观察“事务已提交、Emby 尚未同步”的中间态。
type gatedFakeEmby struct {
	server *httptest.Server
	gate   chan struct{}
	once   sync.Once

	mu         sync.Mutex
	lastPolicy map[string]any
}

func newGatedFakeEmby(t *testing.T, harness *integrationHarness, gated bool) *gatedFakeEmby {
	t.Helper()
	fake := &gatedFakeEmby{gate: make(chan struct{})}
	if !gated {
		fake.release()
	}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/emby/Users/"):
			<-fake.gate
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"Id":"emby_intent","Name":"intent","Policy":{"IsAdministrator":false,"IsDisabled":true,"EnableAllFolders":false,"EnabledFolders":[],"SimultaneousStreamLimit":3}}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/Policy"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			fake.mu.Lock()
			fake.lastPolicy = body
			fake.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected fake emby request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(fake.server.Close)
	t.Cleanup(fake.release)
	harness.setSetting(t, "EMBY_URL", fake.server.URL)
	harness.setSetting(t, "EMBY_API_KEY", "integration-emby-key")
	return fake
}

func (f *gatedFakeEmby) release() { f.once.Do(func() { close(f.gate) }) }

func (f *gatedFakeEmby) postedPolicy() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastPolicy
}

func policyIntentTasks(t *testing.T, harness *integrationHarness, userID string) []models.EmbyPolicySyncTask {
	t.Helper()
	var tasks []models.EmbyPolicySyncTask
	if err := harness.database.Where("user_id = ?", userID).Find(&tasks).Error; err != nil {
		t.Fatalf("load policy tasks: %v", err)
	}
	for _, task := range tasks {
		if task.LastError != nil {
			t.Logf("policy task %s status=%s lastError=%s", task.ID, task.Status, *task.LastError)
		}
	}
	return tasks
}

// requireDurablePolicyIntent 断言同步意图已随业务事务落库，且在放行 Emby 后被立即消费。
func requireDurablePolicyIntent(t *testing.T, harness *integrationHarness, fake *gatedFakeEmby, userID, reason string) {
	t.Helper()
	tasks := policyIntentTasks(t, harness, userID)
	if len(tasks) != 1 || (tasks[0].Status != "pending" && tasks[0].Status != "processing") || tasks[0].Reason != reason {
		t.Fatalf("committed change has no recoverable Policy intent: %+v", tasks)
	}
	fake.release()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		tasks = policyIntentTasks(t, harness, userID)
		if len(tasks) == 1 && tasks[0].Status == "synced" {
			if policy := fake.postedPolicy(); policy["IsDisabled"] != false {
				t.Fatalf("paid user was not re-enabled: %+v", policy)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("Policy intent was not consumed after Emby recovered: %+v", tasks)
}

// TestIntegrationPaymentFulfillmentPersistsPolicyIntent：支付履约提交时同步意图必须已在库中。
func TestIntegrationPaymentFulfillmentPersistsPolicyIntent(t *testing.T) {
	harness := newIntegrationHarness(t)
	fake := newGatedFakeEmby(t, harness, true)
	secret := "whsec_policy_intent"
	t.Setenv("STRIPE_WEBHOOK_SECRET", secret)

	harness.seedPlanGroup(t, models.PlanGroup{Key: "INTENT_A", Name: "Intent A", EntitlementRank: intRank(10)})
	harness.seedPlanGroupTemplate(t, models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: "INTENT_A", SimultaneousStreamLimit: 1})
	plan := seedBillingIntegrationPlan(t, harness, "plan_intent_a", "INTENT_A", 30)
	expiry := time.Now().UTC().AddDate(0, 0, 7).Truncate(time.Second)
	group := "INTENT_A"
	user := harness.seedUser(t, models.User{Username: "intent_paid", Email: "intent-paid@example.com", PlanGroup: &group, ExpiresAt: &expiry, EmbyID: "emby_intent"})
	seedBillingIntegrationPayment(t, harness, user.ID, plan, models.PaymentPending, "cs_intent", 30)

	payload := billingStripeWebhookPayload("evt_intent", "checkout.session.completed", "cs_intent", "pi_intent", true, time.Now().UTC())
	if recorder := performBillingStripeWebhook(harness, payload, secret); recorder.Code != http.StatusOK {
		t.Fatalf("webhook status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	requireDurablePolicyIntent(t, harness, fake, user.ID, "payment_fulfillment")
}

// TestIntegrationRedemptionPersistsPolicyIntent：兑换续期提交时同步意图必须已在库中。
func TestIntegrationRedemptionPersistsPolicyIntent(t *testing.T) {
	harness := newIntegrationHarness(t)
	fake := newGatedFakeEmby(t, harness, true)
	if err := harness.database.Model(&models.PlanGroup{}).Where("key = ?", "DEFAULT").Update("entitlement_rank", 10).Error; err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().UTC().AddDate(0, 0, 7).Truncate(time.Second)
	user := harness.seedUser(t, models.User{Username: "intent_redeem", Email: "intent-redeem@example.com", ExpiresAt: &expiry, EmbyID: "emby_intent"})
	code, err := (&redemptionpkg.RedemptionCodeService{}).CreateRedemptionCode(audit.Begin(t.Context(), "web", "CreateRedemptionCode", "redemption-codes", ""), &redemptionpkg.CreateRedemptionCodeRequest{RedemptionCodeCreateOptions: redemptionpkg.RedemptionCodeCreateOptions{MaxUses: 1, RegistrationPlanGroup: "DEFAULT", ValidityType: "duration", DefaultDays: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&redemptionpkg.RedemptionService{}).RedeemCode(t.Context(), user.ID, &redemptionpkg.RedeemCodeRequest{Code: code.Code}); err != nil {
		t.Fatalf("RedeemCode(): %v", err)
	}
	requireDurablePolicyIntent(t, harness, fake, user.ID, "redemption_renewal")
}

// TestIntegrationManualCompensationSyncsThroughPolicyIntent：人工补偿在请求内经同步任务完成 Emby 同步。
func TestIntegrationManualCompensationSyncsThroughPolicyIntent(t *testing.T) {
	harness := newIntegrationHarness(t)
	fake := newGatedFakeEmby(t, harness, false)

	harness.seedPlanGroup(t, models.PlanGroup{Key: "INTENT_A", Name: "Intent A", EntitlementRank: intRank(10)})
	harness.seedPlanGroupTemplate(t, models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: "INTENT_A", SimultaneousStreamLimit: 1})
	plan := seedBillingIntegrationPlan(t, harness, "plan_intent_review", "INTENT_A", 30)
	expiry := time.Now().UTC().AddDate(0, 0, 7).Truncate(time.Second)
	group := "INTENT_A"
	user := harness.seedUser(t, models.User{Username: "intent_review", Email: "intent-review@example.com", PlanGroup: &group, ExpiresAt: &expiry, EmbyID: "emby_intent"})
	payment := seedBillingIntegrationPayment(t, harness, user.ID, plan, models.PaymentManualReview, "cs_intent_review", 30)

	body := []byte(`{"resolution":"compensation","note":"integration","benefits":[{"planGroup":"INTENT_A","validityType":"duration","durationDays":30}]}`)
	recorder := harness.performAdminRequest(http.MethodPost, "/api/v1/admin/payments/"+payment.ID+"/resolve", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("resolve status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	tasks := policyIntentTasks(t, harness, user.ID)
	if len(tasks) != 1 || tasks[0].Status != "synced" || tasks[0].Reason != "payment_manual_compensation" {
		t.Fatalf("compensation did not sync through a Policy intent: %+v", tasks)
	}
	if policy := fake.postedPolicy(); policy["IsDisabled"] != false {
		t.Fatalf("compensated user was not re-enabled: %+v", policy)
	}
}

// TestIntegrationEntitlementRankChangeSyncsThroughPolicyIntent：等级变更使当前分组变化的用户经同步任务完成 Emby 同步。
func TestIntegrationEntitlementRankChangeSyncsThroughPolicyIntent(t *testing.T) {
	harness := newIntegrationHarness(t)
	fake := newGatedFakeEmby(t, harness, false)
	if err := harness.database.Model(&models.PlanGroup{}).Where("key = ?", "DEFAULT").Update("entitlement_rank", 20).Error; err != nil {
		t.Fatal(err)
	}
	harness.seedPlanGroup(t, models.PlanGroup{Key: "INTENT_B", Name: "Intent B", EntitlementRank: intRank(10)})
	harness.seedPlanGroupTemplate(t, models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: "INTENT_B", SimultaneousStreamLimit: 1})
	user := harness.seedUser(t, models.User{Username: "intent_rank", Email: "intent-rank@example.com", EmbyID: "emby_intent"})
	if err := harness.database.Create(&models.UserEntitlement{UserID: user.ID, PlanGroup: "INTENT_B", ValidityType: "permanent"}).Error; err != nil {
		t.Fatal(err)
	}

	recorder := harness.performAdminRequest(http.MethodPut, "/api/v1/admin/plan-groups/ranks", []byte(`{"ranks":{"DEFAULT":10,"INTENT_B":20}}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("ranks status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var refreshed models.User
	if err := harness.database.First(&refreshed, "id = ?", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if refreshed.PlanGroup == nil || *refreshed.PlanGroup != "INTENT_B" {
		t.Fatalf("rank change did not move the effective group: %v", refreshed.PlanGroup)
	}
	tasks := policyIntentTasks(t, harness, user.ID)
	if len(tasks) != 1 || tasks[0].Status != "synced" || tasks[0].Reason != "entitlement_rank_changed" {
		t.Fatalf("rank change did not sync through a Policy intent: %+v", tasks)
	}
	if fake.postedPolicy() == nil {
		t.Fatal("rank change did not write the Emby Policy")
	}
}
