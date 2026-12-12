package app

import (
	"net/http"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

// TestIntegrationDeleteUserExpiresPendingPayments：删除用户后其待支付订单不得保持可履约状态，其他订单不受影响。
func TestIntegrationDeleteUserExpiresPendingPayments(t *testing.T) {
	harness := newIntegrationHarness(t)
	harness.seedPlanGroup(t, models.PlanGroup{Key: "DELETE_A", Name: "Delete A", EntitlementRank: intRank(10)})
	plan := seedBillingIntegrationPlan(t, harness, "plan_delete_a", "DELETE_A", 30)
	expiry := time.Now().UTC().AddDate(0, 0, 7)
	group := "DELETE_A"
	target := harness.seedUser(t, models.User{Username: "delete_target", Email: "delete-target@example.com", PlanGroup: &group, ExpiresAt: &expiry})
	other := harness.seedUser(t, models.User{Username: "delete_other", Email: "delete-other@example.com", PlanGroup: &group, ExpiresAt: &expiry})
	pending := seedBillingIntegrationPayment(t, harness, target.ID, plan, models.PaymentPending, "cs_delete_pending", 30)
	completed := seedBillingIntegrationPayment(t, harness, target.ID, plan, models.PaymentCompleted, "cs_delete_completed", 30)
	otherPending := seedBillingIntegrationPayment(t, harness, other.ID, plan, models.PaymentPending, "cs_delete_other", 30)

	recorder := harness.performAdminRequest(http.MethodDelete, "/api/v1/admin/users/"+target.ID, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", recorder.Code, recorder.Body.String())
	}

	want := map[string]models.PaymentStatus{
		pending.ID:      models.PaymentExpired,
		completed.ID:    models.PaymentCompleted,
		otherPending.ID: models.PaymentPending,
	}
	for id, status := range want {
		var payment models.Payment
		if err := harness.database.First(&payment, "id = ?", id).Error; err != nil {
			t.Fatalf("reload payment %s: %v", id, err)
		}
		if payment.Status != status {
			t.Fatalf("payment %s status = %s, want %s", payment.StripeSessionID, payment.Status, status)
		}
	}
}
