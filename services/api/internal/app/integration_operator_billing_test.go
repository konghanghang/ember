package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/konghang/ember/backend/internal/models"
)

func TestIntegrationOperatorBilling(t *testing.T) {
	h := newIntegrationHarness(t)
	h.seedPlanGroup(t, models.PlanGroup{Key: "FULL", Name: "全资源", EntitlementRank: intRank(20)})
	user := h.seedUser(t, models.User{Username: "billingagent", Email: "billingagent@example.org"})
	member := h.seedUser(t, models.User{Username: "othermember", Email: "othermember@example.org"})
	token := integrationAdminToken(t, user)
	change := "/api/v1/admin/users/" + user.ID + "/operator"
	const codes = "/api/v1/admin/redemption-codes"
	const records = "/api/v1/admin/redemptions"
	const payments = "/api/v1/admin/payments"
	const single = `{"maxUses":1,"registrationPlanGroup":"FULL","validityType":"permanent"}`
	const batch = `{"count":2,"maxUses":1,"registrationPlanGroup":"DEFAULT","defaultDays":30}`
	request := func(method, path, body, credential string, want int) string {
		t.Helper()
		r := h.performAuthenticatedRequest(method, path, []byte(body), credential)
		if r.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, r.Code, want)
		}
		return r.Body.String()
	}
	checkDenied := func() {
		t.Helper()
		request("GET", codes, "", token, 403)
		request("POST", codes, single, token, 403)
		request("POST", codes+"/batch", batch, token, 403)
		request("GET", records, "", token, 403)
		request("GET", payments, "", token, 403)
	}
	checkDenied()
	request("PUT", change, `{"isOperator":true}`, h.adminToken, 200)
	profile := request("GET", "/api/v1/profile", "", token, 200)
	if !strings.Contains(profile, "billing.code.read") || !strings.Contains(profile, "billing.code.create") || strings.Contains(profile, "billing.payment.lookup") {
		t.Fatal("unexpected billing permissions")
	}
	var code models.RedemptionCode
	if err := json.Unmarshal([]byte(request("POST", codes, single, token, 200)), &code); err != nil || code.Code == "" || code.ValidityType != "permanent" || code.RegistrationPlanGroup != "FULL" {
		t.Fatalf("invalid permanent code: %v", err)
	}
	var created struct{ Data []models.RedemptionCode }
	if err := json.Unmarshal([]byte(request("POST", codes+"/batch", batch, token, 200)), &created); err != nil || len(created.Data) != 2 {
		t.Fatalf("invalid batch: %v", err)
	}
	if err := h.database.Model(&code).Update("notes", "telegram_bot:123456789").Error; err != nil {
		t.Fatal(err)
	}
	list := request("GET", codes, "", token, 200)
	if strings.Contains(list, "123456789") || !strings.Contains(request("GET", codes, "", h.adminToken, 200), "telegram_bot:123456789") {
		t.Fatal("incorrect Bot note visibility")
	}
	for _, c := range append(created.Data, code) {
		if c.Code == "" || !strings.Contains(list, c.Code) {
			t.Fatal("missing plaintext redemption code")
		}
	}
	request("PUT", codes+"/"+code.ID, single, token, 403)
	request("DELETE", codes+"/"+code.ID, "", token, 403)
	history := []models.Redemption{
		{UserID: member.ID, Code: code.Code, ValidityType: "permanent"},
		{UserID: user.ID, Code: created.Data[0].Code, Days: 30},
	}
	if err := h.database.Create(&history).Error; err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", "?username=OtHeR", "?code=" + code.Code, "?userId=" + member.ID} {
		rows := request("GET", records+query, "", token, 200)
		if !strings.Contains(rows, code.Code) || !strings.Contains(rows, member.Username) || strings.Contains(rows, history[1].Code) != (query == "") {
			t.Fatal("wrong redemption history scope or masked code")
		}
	}

	plan := seedBillingIntegrationPlan(t, h, "billingplan", "FULL", 30)
	own := seedBillingIntegrationPayment(t, h, user.ID, plan, models.PaymentCompleted, "billing-own", 30)
	other := seedBillingIntegrationPayment(t, h, member.ID, plan, models.PaymentCompleted, "billing-other", 30)
	request("GET", payments, "", token, 403)
	request("GET", payments+"?userId="+member.ID+"&orderId="+other.ID, "", token, 403)
	var generated struct{ Data struct{ APIKey string } }
	if err := json.Unmarshal([]byte(request("POST", "/api/v1/admin/external-api-key", "", h.adminToken, 200)), &generated); err != nil || generated.Data.APIKey == "" {
		t.Fatal("could not create test key")
	}
	for _, admin := range []string{h.adminToken, generated.Data.APIKey} {
		if !strings.Contains(request("GET", payments, "", admin, 200), other.StripeSessionID) {
			t.Fatal("admin payment details missing")
		}
		request("GET", records, "", admin, 200)
		request("GET", codes, "", admin, 200)
		request("POST", codes, single, admin, 200)
	}
	checkPersonal := func() {
		t.Helper()
		rows := request("GET", "/api/v1/payments?userId="+member.ID, "", token, 200)
		if !strings.Contains(rows, own.ID) || strings.Contains(rows, other.ID) || strings.Contains(rows, own.StripeSessionID) {
			t.Fatal("personal payments must be scoped and redacted")
		}
	}
	checkPersonal()
	request("PUT", change, `{"isOperator":false}`, h.adminToken, 200)
	checkDenied()
	checkPersonal()
}
