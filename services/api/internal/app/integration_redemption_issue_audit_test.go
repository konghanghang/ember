package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/redemption"
)

func TestIntegrationRedemptionIssueAudit(t *testing.T) {
	h := newIntegrationHarness(t)
	actor := h.seedUser(t, models.User{Username: "issuer", Email: "issuer@example.org", IsOperator: true})
	token := integrationAdminToken(t, actor)
	const path = "/api/v1/admin/redemption-codes"
	const body = `{"count":2,"maxUses":3,"registrationPlanGroup":"DEFAULT","validityType":"permanent","expiresAt":"2035-01-01T12:00:00Z","notes":"private-test-note"}`
	res := h.performAuthenticatedRequest("POST", path+"/batch", []byte(body), token)
	var batch struct{ Data []models.RedemptionCode }
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &batch) != nil || len(batch.Data) != 2 {
		t.Fatalf("batch status %d", res.Code)
	}
	logs := h.performAuthenticatedRequest("GET", "/api/v1/admin/operation-logs?target="+batch.Data[1].ID, nil, h.adminToken)
	var rows struct{ Data []models.AdminOperationLog }
	if logs.Code != 200 || json.Unmarshal(logs.Body.Bytes(), &rows) != nil || len(rows.Data) != 1 {
		t.Fatal("cannot locate audit by second code ID")
	}
	row := rows.Data[0]
	d := row.IssueDetails
	if row.TargetID != batch.Data[0].ID || row.TargetName != "批量生成 2 张" || row.OperatorID != actor.ID || row.OperatorRole != "operator" || row.Action != "CreateRedemptionCodesBatch" || row.Result != "success" {
		t.Fatal("wrong batch audit reference or actor")
	}
	if d == nil || d.Count != 2 || d.MaxUses != 3 || d.DefaultDays != 0 || d.RegistrationPlanGroup != "DEFAULT" || d.ValidityType != "permanent" || d.ExpiresAt == nil || len(d.CodeIDs) != 2 {
		t.Fatal("wrong issue details or actor")
	}
	for i, c := range batch.Data {
		if d.CodeIDs[i] != c.ID || strings.Contains(logs.Body.String(), c.Code) || strings.Contains(logs.Body.String(), "private-test-note") {
			t.Fatal("wrong ID or sensitive data in audit")
		}
	}
	single := h.performAuthenticatedRequest("POST", path, []byte(body), token)
	if single.Code != 200 {
		t.Fatal("single issue failed")
	}
	for action, want := range map[string]int{"CreateRedemptionCode": 1, "CreateRedemptionCodesBatch": 1, "CreateRedemption": 2} {
		result := h.performAuthenticatedRequest("GET", "/api/v1/admin/operation-logs?operator="+actor.ID+"&action="+action, nil, h.adminToken)
		if result.Code != 200 || json.Unmarshal(result.Body.Bytes(), &rows) != nil || len(rows.Data) != want || (want == 1 && rows.Data[0].Action != action) {
			t.Fatalf("wrong issue action filter %s", action)
		}
	}
	// 只拒绝之后写入的成功审计，前面的单张和批量记录不受影响。
	if err := h.database.Exec(`ALTER TABLE admin_operation_logs ADD CONSTRAINT refuse_success CHECK (result <> 'success') NOT VALID`).Error; err != nil {
		t.Fatal(err)
	}
	failed := h.performAuthenticatedRequest("POST", path+"/batch", []byte(body), token)
	var count int64
	if failed.Code != 500 || h.database.Model(&models.RedemptionCode{}).Count(&count).Error != nil || count != 3 {
		t.Fatal("issuance must roll back on audit failure")
	}
	var log models.AdminOperationLog
	if h.database.Where("action = ? AND result = ?", "CreateRedemptionCodesBatch", "failed").Take(&log).Error != nil || log.TargetID != "" || log.ErrorMessage != "签发审计写入失败" || log.IssueDetails == nil || len(log.IssueDetails.CodeIDs) != 0 {
		t.Fatal("missing safe failure log")
	}
}

func TestIntegrationBotIssueAudit(t *testing.T) {
	h := newIntegrationHarness(t)
	ctx := audit.Begin(t.Context(), "bot", "CreateRedemptionCode", "redemption-codes", "")
	audit.Bot(ctx, 123456789)
	code, err := (&redemption.RedemptionCodeService{}).CreateRedemptionCode(ctx, &redemption.CreateRedemptionCodeRequest{
		RedemptionCodeCreateOptions: redemption.RedemptionCodeCreateOptions{MaxUses: 1, DefaultDays: 30, RegistrationPlanGroup: "DEFAULT", Notes: "telegram_bot:123456789"},
	})
	if err != nil {
		t.Fatal(err)
	}
	audit.Save(ctx, 200)
	var rows []models.AdminOperationLog
	if err := h.database.Where("source = ?", "bot").Find(&rows).Error; err != nil || len(rows) != 1 {
		t.Fatal("expected a single Bot audit record")
	}
	row := rows[0]
	raw, err := json.Marshal(row)
	if err != nil || row.TargetID != code.ID || row.OperatorID != "tg:123***789" || row.IssueDetails == nil || row.IssueDetails.Count != 1 || strings.Contains(string(raw), code.Code) || strings.Contains(string(raw), "123456789") {
		t.Fatal("incorrect Bot audit reference or unmasked credentials")
	}
}
