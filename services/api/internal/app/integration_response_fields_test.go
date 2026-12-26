package app

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	redemptionpkg "github.com/konghang/ember/backend/internal/services/redemption"
)

func decodeJSONObject(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode response: %v body=%s", err, body)
	}
	return decoded
}

func sortedKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func firstListItem(t *testing.T, body []byte) map[string]any {
	t.Helper()
	items, ok := decodeJSONObject(t, body)["data"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("expected one list item, body=%s", body)
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected list item, body=%s", body)
	}
	return item
}

// TestIntegrationCodeValidationReturnsOnlyRedeemableSummary：校验接口不得带出备注、次数与内部标识。
func TestIntegrationCodeValidationReturnsOnlyRedeemableSummary(t *testing.T) {
	harness := newIntegrationHarness(t)
	if err := harness.database.Model(&models.PlanGroup{}).Where("key = ?", "DEFAULT").Update("entitlement_rank", 10).Error; err != nil {
		t.Fatal(err)
	}
	code, err := (&redemptionpkg.RedemptionCodeService{}).CreateRedemptionCode(audit.Begin(t.Context(), "web", "CreateRedemptionCode", "redemption-codes", ""), &redemptionpkg.CreateRedemptionCodeRequest{RedemptionCodeCreateOptions: redemptionpkg.RedemptionCodeCreateOptions{
		MaxUses: 3, RegistrationPlanGroup: "DEFAULT", ValidityType: "duration", DefaultDays: 30, Notes: "internal-note-for-admin",
	}})
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().UTC().AddDate(0, 0, 7)
	user := harness.seedUser(t, models.User{Username: "code_validation_user", Email: "code-validation@example.com", ExpiresAt: &expiry})

	responses := map[string][]byte{}
	public := harness.performAuthenticatedRequest(http.MethodGet, "/api/v1/register/code/"+code.Code+"/validate", nil, "")
	responses["registration"] = public.Body.Bytes()
	if public.Code != http.StatusOK {
		t.Fatalf("registration validate status = %d body=%s", public.Code, public.Body.String())
	}
	renewal := harness.performUserRequest(t, user, http.MethodGet, "/api/v1/redeem/"+code.Code+"/validate", nil)
	responses["renewal"] = renewal.Body.Bytes()
	if renewal.Code != http.StatusOK {
		t.Fatalf("renewal validate status = %d body=%s", renewal.Code, renewal.Body.String())
	}

	for name, body := range responses {
		decoded := decodeJSONObject(t, body)
		if got := strings.Join(sortedKeys(decoded), ","); got != "defaultDays,registrationPlanGroupName,validityType" {
			t.Fatalf("%s validate exposes fields %q body=%s", name, got, body)
		}
		if decoded["validityType"] != "duration" || decoded["defaultDays"] != float64(30) || decoded["registrationPlanGroupName"] == "" {
			t.Fatalf("%s validate summary is wrong: %s", name, body)
		}
	}
}

// TestIntegrationUserPaymentListHidesReviewFields：用户订单列表不得带出人工处理与 Stripe 标识，管理端保持完整。
func TestIntegrationUserPaymentListHidesReviewFields(t *testing.T) {
	harness := newIntegrationHarness(t)
	harness.seedPlanGroup(t, models.PlanGroup{Key: "FIELDS_A", Name: "Fields A", EntitlementRank: intRank(10)})
	plan := seedBillingIntegrationPlan(t, harness, "plan_fields_a", "FIELDS_A", 30)
	expiry := time.Now().UTC().AddDate(0, 0, 7)
	group := "FIELDS_A"
	user := harness.seedUser(t, models.User{Username: "payment_fields_user", Email: "payment-fields@example.com", PlanGroup: &group, ExpiresAt: &expiry})
	payment := seedBillingIntegrationPayment(t, harness, user.ID, plan, models.PaymentResolved, "cs_fields_secret", 30)
	if err := harness.database.Model(&models.Payment{}).Where("id = ?", payment.ID).Updates(map[string]any{
		"manual_review_reason": "already_owned", "resolution": "compensation", "resolution_note": "internal-resolution-note",
		"resolved_by": "admin-user-id", "stripe_payment_intent_id": "pi_fields_secret", "checkout_url": "https://checkout.example/secret",
	}).Error; err != nil {
		t.Fatal(err)
	}

	userList := harness.performUserRequest(t, user, http.MethodGet, "/api/v1/payments", nil)
	if userList.Code != http.StatusOK {
		t.Fatalf("user payments status = %d body=%s", userList.Code, userList.Body.String())
	}
	item := firstListItem(t, userList.Body.Bytes())
	for _, field := range []string{"manualReviewReason", "resolutionNote", "resolvedBy", "stripeSessionId", "stripePaymentIntentId", "checkoutUrl"} {
		if value, present := item[field]; present && value != "" {
			t.Fatalf("user payment list exposes %s=%v", field, value)
		}
	}
	for _, secret := range []string{"internal-resolution-note", "admin-user-id", "cs_fields_secret", "pi_fields_secret", "checkout.example"} {
		if strings.Contains(userList.Body.String(), secret) {
			t.Fatalf("user payment list leaks %q: %s", secret, userList.Body.String())
		}
	}
	if item["id"] != payment.ID || item["planId"] != plan.ID || item["planName"] != plan.Name || item["status"] != string(models.PaymentResolved) || item["amount"] != float64(plan.Price) {
		t.Fatalf("user payment list lost displayed fields: %s", userList.Body.String())
	}

	adminList := harness.performAdminRequest(http.MethodGet, "/api/v1/admin/payments?userId="+user.ID, nil)
	if adminList.Code != http.StatusOK || !strings.Contains(adminList.Body.String(), "internal-resolution-note") || !strings.Contains(adminList.Body.String(), "cs_fields_secret") {
		t.Fatalf("admin payment list must stay complete: status=%d body=%s", adminList.Code, adminList.Body.String())
	}
}

// TestIntegrationUserSubscriptionListMasksDispatchError：下发错误原文只给管理员，用户看到固定提示。
func TestIntegrationUserSubscriptionListMasksDispatchError(t *testing.T) {
	harness := newIntegrationHarness(t)
	expiry := time.Now().UTC().AddDate(0, 0, 7)
	user := harness.seedUser(t, models.User{Username: "mp_error_user", Email: "mp-error@example.com", ExpiresAt: &expiry})
	raw := "upstream moviepilot http 502"
	failed := models.Subscription{UserID: user.ID, Type: models.MediaMovie, Name: "Failed", TmdbID: "1001", Status: models.SubscriptionApproved, MpError: &raw}
	healthy := models.Subscription{UserID: user.ID, Type: models.MediaMovie, Name: "Healthy", TmdbID: "1002", Status: models.SubscriptionApproved}
	if err := harness.database.Create(&failed).Error; err != nil {
		t.Fatal(err)
	}
	if err := harness.database.Create(&healthy).Error; err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{"/api/v1/subscriptions", "/api/v1/user/subscriptions"} {
		recorder := harness.performUserRequest(t, user, http.MethodGet, target, nil)
		body := recorder.Body.String()
		if recorder.Code != http.StatusOK || strings.Contains(body, raw) {
			t.Fatalf("%s leaks dispatch error: status=%d body=%s", target, recorder.Code, body)
		}
		if strings.Count(body, "下发异常，请联系管理员") != 1 {
			t.Fatalf("%s must flag only the failed subscription: %s", target, body)
		}
	}

	adminList := harness.performAdminRequest(http.MethodGet, "/api/v1/subscriptions", nil)
	if adminList.Code != http.StatusOK || !strings.Contains(adminList.Body.String(), raw) {
		t.Fatalf("admin list must keep the raw dispatch error: status=%d body=%s", adminList.Code, adminList.Body.String())
	}
}
