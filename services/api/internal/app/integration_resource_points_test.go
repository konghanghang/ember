package app

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/models"
)

const myPoints = "/api/v1/user/points"

type pointEntry struct {
	ID, ReasonType, RefID, CreatedAt string
	Delta, BalanceAfter, BasePoints  int64
	BonusPoints                      *int64
}

type pointsPage struct {
	UserID, BusinessTimezone          string
	Total, Page, PageSize, TotalPages int
	Balance                           int64
	Data                              []pointEntry
}

// seedPointSubmission 模拟多项转存均已成功，审核时应沿用受理时的基础分。
func seedPointSubmission(t *testing.T, h *integrationHarness, owner, ref string) models.ResourceSubmission {
	t.Helper()
	sub := models.ResourceSubmission{
		UserID: owner, Source: "web", Title: "movie", MediaType: "movie", Status: "awaiting_import", AttemptID: ref, BasePoints: 17,
		ShareIDHash: ref, ShareCiphertext: "private-fixture", SelectedIDs: []string{"1", "2"}, ReceivedIDs: []string{"1", "2"},
		Items: []models.SubmissionItem{{ID: "1", Name: "first"}, {ID: "2", Name: "second"}},
	}
	if err := h.database.Create(&sub).Error; err != nil {
		t.Fatal(err)
	}
	return sub
}

// parallelPointRequests 同步放行两笔写操作，按响应码排序便于断言。
func parallelPointRequests(h *integrationHarness, path, token, a, b string) (*httptest.ResponseRecorder, *httptest.ResponseRecorder) {
	start := make(chan struct{})
	done := make(chan *httptest.ResponseRecorder, 2)
	for _, body := range []string{a, b} {
		go func() {
			<-start
			done <- h.performAuthenticatedRequest("POST", path, []byte(body), token)
		}()
	}
	close(start)
	first, second := <-done, <-done
	if first.Code > second.Code {
		return second, first
	}
	return first, second
}

func TestIntegrationResourcePoints(t *testing.T) {
	h := newIntegrationHarness(t)
	member := h.seedUser(t, models.User{Username: "pointsuser", Email: "points@example.org"})
	op := h.seedUser(t, models.User{Username: "pointsagent", Email: "agent@example.org", IsOperator: true})
	token, operator := integrationAdminToken(t, member), integrationAdminToken(t, op)
	read := "/api/v1/admin/users/" + member.ID + "/points"
	adjust := read + "/adjust"
	sub := seedPointSubmission(t, h, member.ID, "attempt1")
	approve := reviewSubmissions + "/" + sub.ID + "/approve"
	const approval = `{"expectedStatus":"awaiting_import","expectedAttemptId":"attempt1","bonusPoints":3,"reviewNote":"reviewed"}`
	const credit = `{"delta":5,"reason":"manual","idempotencyKey":"credit-request"}`
	request := func(method, path, body, identity string, want int) []byte {
		t.Helper()
		res := h.performAuthenticatedRequest(method, path, []byte(body), identity)
		if res.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, res.Code, want)
		}
		return res.Body.Bytes()
	}
	page := func(path, identity string) pointsPage {
		t.Helper()
		var p pointsPage
		if err := json.Unmarshal(request("GET", path, "", identity, 200), &p); err != nil {
			t.Fatal(err)
		}
		if p.BusinessTimezone == "" || p.Data == nil || p.Page != 1 || p.PageSize < 1 {
			t.Fatal("invalid points page")
		}
		return p
	}
	if p := page(myPoints, token); p.UserID != member.ID || p.Total != 0 || p.Balance != 0 {
		t.Fatal("invalid initial points")
	}
	request("GET", read, "", token, 403)
	request("POST", approve, approval, token, 403)
	request("POST", adjust, credit, operator, 403)
	self := seedPointSubmission(t, h, op.ID, "self")
	request("POST", reviewSubmissions+"/"+self.ID+"/approve", strings.Replace(approval, "attempt1", "self", 1), operator, 403)
	var generated struct{ Data struct{ APIKey string } }
	if err := json.Unmarshal(request("POST", "/api/v1/admin/external-api-key", "", h.adminToken, 200), &generated); err != nil || generated.Data.APIKey == "" {
		t.Fatal("could not create test key")
	}
	request("GET", read, "", generated.Data.APIKey, 403)
	request("POST", approve, approval, generated.Data.APIKey, 403)
	request("POST", adjust, credit, generated.Data.APIKey, 403)
	request("POST", approve, strings.Replace(approval, "attempt1", "obsolete", 1), operator, 409)
	for _, bonus := range []string{"-1", "101"} {
		request("POST", approve, strings.Replace(approval, ":3", ":"+bonus, 1), operator, 400)
	}
	// 相同稿件即使包含多个文件、并发确认也只能发一次基础分。
	first, second := parallelPointRequests(h, approve, operator, approval, approval)
	if first.Code != 200 || second.Code != 409 {
		t.Fatalf("approval status %d %d", first.Code, second.Code)
	}
	var awarded struct {
		ID, Status                             string
		BasePoints, BonusPoints, AwardedPoints int64
	}
	if err := json.Unmarshal(first.Body.Bytes(), &awarded); err != nil || awarded.ID != sub.ID || awarded.Status != "approved" || awarded.BasePoints != 17 || awarded.BonusPoints != 3 || awarded.AwardedPoints != 20 {
		t.Fatal("wrong approval snapshot")
	}
	for _, p := range []pointsPage{page(myPoints, token), page(read, operator), page(read, h.adminToken)} {
		if p.UserID != member.ID || p.Balance != 20 || p.Total != 1 || len(p.Data) != 1 {
			t.Fatal("approval balance mismatch")
		}
		e := p.Data[0]
		if e.ID == "" || e.CreatedAt == "" || e.Delta != 20 || e.RefID != sub.ID || e.ReasonType != "submission_approved" || e.BasePoints != 17 || e.BonusPoints == nil || *e.BonusPoints != 3 || e.BalanceAfter != 20 {
			t.Fatal("wrong submission ledger entry")
		}
	}
	if p := page(myPoints+"?userId="+member.ID, operator); p.UserID != op.ID || p.Total != 0 || p.Balance != 0 {
		t.Fatal("personal query leaked other user's ledger")
	}
	request("PUT", "/api/v1/admin/users/"+op.ID+"/operator", `{"isOperator":false}`, h.adminToken, 200)
	request("GET", read, "", operator, 403)
	if !strings.Contains(string(request("POST", adjust, `{"delta":0,"reason":"test","idempotencyKey":"invalid-zero"}`, h.adminToken, 400)), `"code":"invalid_adjustment"`) {
		t.Fatal("missing adjustment validation code")
	}
	request("POST", adjust, `{"delta":1,"reason":"","idempotencyKey":"invalid-note"}`, h.adminToken, 400)
	request("POST", adjust, `{"delta":1,"reason":"manual","idempotencyKey":"short"}`, h.adminToken, 400)
	a, b := parallelPointRequests(h, adjust, h.adminToken, credit, credit)
	var ar, br pointEntry
	if a.Code != 200 || b.Code != 200 || json.Unmarshal(a.Body.Bytes(), &ar) != nil || json.Unmarshal(b.Body.Bytes(), &br) != nil || ar.ID == "" || ar.ID != br.ID || ar.Delta != 5 || ar.BalanceAfter != 25 {
		t.Fatalf("bad adjustment replay %d %d", a.Code, b.Code)
	}
	request("POST", adjust, strings.Replace(credit, ":5", ":6", 1), h.adminToken, 409)
	const debit = `{"delta":-15,"reason":"manual","idempotencyKey":"debit-request-1"}`
	a, b = parallelPointRequests(h, adjust, h.adminToken, debit, strings.Replace(debit, "request-1", "request-2", 1))
	if a.Code != 200 || b.Code != 409 || !strings.Contains(b.Body.String(), `"code":"point_balance_out_of_range"`) {
		t.Fatalf("concurrent debit %d %d", a.Code, b.Code)
	}
	if err := json.Unmarshal(request("POST", adjust, credit, h.adminToken, 200), &br); err != nil || br.ID != ar.ID || br.BalanceAfter != 25 {
		t.Fatal("replay should return original balance")
	}
	if p := page(myPoints+"?pageSize=1", token); p.Total != 3 || p.TotalPages != 3 || p.Balance != 10 || len(p.Data) != 1 || p.Data[0].Delta != -15 {
		t.Fatal("incorrect balance or pagination")
	}
	// 只有已绑定的本人能经 Internal API 读取流水。
	t.Setenv("INTERNAL_API_SECRET", strings.Repeat("s", 32))
	if err := common.InitInternalAPISecret(); err != nil {
		t.Fatal(err)
	}
	if err := h.database.Model(&member).Update("telegram_id", 18001).Error; err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/v1/internal/telegram/points?telegramId=18001&userId="+op.ID, nil)
	req.Header.Set("X-Internal-Secret", common.InternalAPISecret())
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	var bot pointsPage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &bot) != nil || bot.UserID != member.ID || bot.Total != 3 || bot.Balance != 10 {
		t.Fatalf("wrong Bot ledger, status %d", w.Code)
	}
	// 审批和调账必须与流水逐笔对应，网络重试不能生成第二笔成功审计。
	var logs []models.AdminOperationLog
	if err := h.database.Where("action IN ? AND result='success'", []string{"ApproveResourceSubmission", "AdjustUserPoints"}).Find(&logs).Error; err != nil || len(logs) != 3 {
		t.Fatalf("successful audit count %d err %v", len(logs), err)
	}
	ledger := map[string]pointEntry{}
	for _, entry := range page(myPoints, token).Data {
		ledger[entry.ID] = entry
	}
	for _, log := range logs {
		d := log.PointDetails
		if d == nil || d.UserID != member.ID || d.LedgerID == "" {
			t.Fatal("missing target or ledger reference")
		}
		e, ok := ledger[d.LedgerID]
		if !ok || e.Delta != d.Delta || e.BalanceAfter != d.BalanceAfter {
			t.Fatal("audit does not match ledger")
		}
		delete(ledger, d.LedgerID)
		if e.ReasonType == "submission_approved" {
			if log.Action != "ApproveResourceSubmission" || log.OperatorID != op.ID || d.BasePoints != 17 || d.BonusPoints != 3 {
				t.Fatal("wrong approval audit")
			}
		} else if log.Action != "AdjustUserPoints" || log.OperatorID != h.adminUser.ID {
			t.Fatal("wrong adjustment audit")
		}
	}
}

func TestIntegrationResourcePointsPrivateNote(t *testing.T) {
	h := newIntegrationHarness(t)
	op := h.seedUser(t, models.User{Username: "privateauthor", Email: "privateauthor@example.org", IsOperator: true})
	sub := seedPointSubmission(t, h, op.ID, "secretcase")
	res := h.performAdminRequest("POST", reviewSubmissions+"/"+sub.ID+"/approve", []byte(`{"expectedStatus":"awaiting_import","expectedAttemptId":"secretcase","reviewNote":"internal-only"}`))
	if res.Code != 200 {
		t.Fatalf("approve=%d", res.Code)
	}
	for _, url := range []string{memberSubmissions, reviewSubmissions} {
		r := h.performAuthenticatedRequest("GET", url, nil, integrationAdminToken(t, op))
		if r.Code != 200 || !strings.Contains(r.Body.String(), sub.ID) || strings.Contains(r.Body.String(), "internal-only") {
			t.Errorf("unsafe response %s", url)
		}
	}
}

// TestIntegrationResourcePointsRollback 验证审计拒绝时投稿、余额、流水在同一事务回滚。
func TestIntegrationResourcePointsRollback(t *testing.T) {
	h := newIntegrationHarness(t)
	user := h.seedUser(t, models.User{Username: "rollbackpoints", Email: "rollback@example.org"})
	sub := seedPointSubmission(t, h, user.ID, "rollback")
	approve := reviewSubmissions + "/" + sub.ID + "/approve"
	const body = `{"expectedStatus":"awaiting_import","expectedAttemptId":"rollback","bonusPoints":0}`
	if err := h.database.Exec(`ALTER TABLE admin_operation_logs ADD CONSTRAINT block_points CHECK (action NOT IN ('ApproveResourceSubmission','AdjustUserPoints') OR result <> 'success')`).Error; err != nil {
		t.Fatal(err)
	}
	adjust := "/api/v1/admin/users/" + user.ID + "/points/adjust"
	for path, payload := range map[string]string{approve: body, adjust: `{"delta":5,"reason":"manual","idempotencyKey":"rollback-credit"}`} {
		if r := h.performAdminRequest("POST", path, []byte(payload)); r.Code != 500 {
			t.Fatalf("audit failure status %d", r.Code)
		}
	}
	var current models.ResourceSubmission
	if err := h.database.First(&current, "id = ?", sub.ID).Error; err != nil || current.Status != "awaiting_import" {
		t.Fatalf("unexpected submission after rollback: %v", err)
	}
	for _, table := range []string{"user_point_balances", "point_ledger"} {
		var n int64
		if err := h.database.Table(table).Where("user_id = ?", user.ID).Count(&n).Error; err != nil || n != 0 {
			t.Fatalf("%s changed after rollback: %v", table, err)
		}
	}
	if err := h.database.Exec("ALTER TABLE admin_operation_logs DROP CONSTRAINT block_points").Error; err != nil {
		t.Fatal(err)
	}
	res := h.performAdminRequest("POST", approve, []byte(body))
	if res.Code != 200 {
		t.Fatalf("retry after rollback %d", res.Code)
	}
	personal := h.performUserRequest(t, user, "GET", myPoints, nil)
	var p pointsPage
	if personal.Code != 200 || json.Unmarshal(personal.Body.Bytes(), &p) != nil || p.Total != 1 || p.Balance != 17 || len(p.Data) != 1 || p.Data[0].BonusPoints != nil || strings.Contains(personal.Body.String(), `"bonusPoints"`) {
		t.Fatal("base-only award must hide zero bonus")
	}
}
