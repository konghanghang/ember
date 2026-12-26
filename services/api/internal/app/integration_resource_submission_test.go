package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	rp "github.com/konghang/ember/backend/internal/services/resourcepoints"
)

const memberSubmissions = "/api/v1/user/resource-submissions"
const reviewSubmissions = "/api/v1/admin/resource-submissions"

func TestIntegrationResourceSubmissionRoutes(t *testing.T) {
	h := newIntegrationHarness(t)
	member := h.seedUser(t, models.User{Username: "submitter", Email: "submitter@example.org"})
	token := integrationAdminToken(t, member)
	list := h.performAuthenticatedRequest("GET", memberSubmissions, nil, token)
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"remaining":5`) || !strings.Contains(list.Body.String(), `"data":[]`) {
		t.Fatalf("member view: %d", list.Code)
	}
	if r := h.performAuthenticatedRequest("GET", reviewSubmissions, nil, token); r.Code != 403 {
		t.Fatalf("member review %d", r.Code)
	}
	if r := h.performAdminRequest("GET", reviewSubmissions, nil); r.Code != 200 {
		t.Fatalf("admin review %d", r.Code)
	}
	if r := h.performAuthenticatedRequest("POST", memberSubmissions, []byte(`{"title":"demo","shareText":"invalid","mediaType":"movie","basePoints":10}`), token); r.Code != 400 {
		t.Fatalf("invalid submission %d", r.Code)
	}
}

type fakeShares struct {
	reads       int
	writes      [][]p115.ShareItem
	onReceive   func()
	beforeWrite func()
}

func (f *fakeShares) List(ctx context.Context, share p115.Share) ([]p115.ShareItem, error) {
	f.reads++
	return []p115.ShareItem{{ID: "1", Name: "test", IsDir: true}, {ID: "2", Name: "test2", Size: 10}}, nil
}

func (f *fakeShares) Receive(ctx context.Context, cred p115.Credential, share p115.Share, dir string, items []p115.ShareItem, guard func(context.Context) error) error {
	if f.beforeWrite != nil {
		f.beforeWrite()
	}
	if err := guard(ctx); err != nil {
		return err
	}
	if dir != "/最近接收" || cred.AccountID != "source" {
		return p115.ErrInvalidRequest
	}
	f.writes = append(f.writes, items)
	if f.onReceive != nil {
		f.onReceive()
	}
	if len(items) > 1 {
		return p115.ErrShareUncertain
	}
	return nil
}

func TestIntegrationResourceSubmissionFlow(t *testing.T) {
	h := newIntegrationHarness(t)
	f := &fakeShares{}
	sourceID := "source"
	makeService := func() *rp.Service {
		return rp.New(h.database, os.Getenv("CONFIG_ENCRYPTION_KEY"), config.LoadConfiguredTimezone(), f, func(context.Context) (string, p115.Credential, error) {
			return sourceID, p115.Credential{AccountID: sourceID}, nil
		})
	}
	h.submissions.Service = makeService()
	tg := int64(10001)
	author := h.seedUser(t, models.User{Username: "resauthor", Email: "resauthor@example.org", IsOperator: true, TelegramID: &tg})
	other := h.seedUser(t, models.User{Username: "reviewer", Email: "reviewer@example.org", IsOperator: true})
	token, reviewer := integrationAdminToken(t, author), integrationAdminToken(t, other)
	request := func(method, path, body, key string, status int) string {
		t.Helper()
		r := h.performAuthenticatedRequest(method, path, []byte(body), key)
		if r.Code != status {
			t.Fatalf("%s %s status %d want %d", method, path, r.Code, status)
		}
		return r.Body.String()
	}
	t.Setenv("INTERNAL_API_SECRET", strings.Repeat("s", 32))
	if err := common.InitInternalAPISecret(); err != nil {
		t.Fatal(err)
	}
	bot := func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/internal/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Internal-Secret", common.InternalAPISecret())
		w := httptest.NewRecorder()
		h.router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("bot %s got %d want %d", method, w.Code, status)
		}
		return w.Body.String()
	}
	const internal = "telegram/resource-submissions"
	const secret = "ExampleShareID"
	const body = `{"shareText":"https://115.com/s/ExampleShareID?password=xYz9","basePoints":10,"title":"test","mediaType":"movie","tmdbId":456}`
	decode := func(raw string) rp.View {
		t.Helper()
		var v rp.View
		if json.Unmarshal([]byte(raw), &v) != nil || v.ID == "" {
			t.Fatal("invalid submission response")
		}
		return v
	}
	result := request("POST", memberSubmissions, body, token, 200)
	v := decode(result)
	if v.Status != "pending" || v.BasePoints != 10 || v.UserID != author.ID || strings.Contains(result, secret) || strings.Contains(result, "xYz9") {
		t.Fatal("incorrect member view")
	}
	path := reviewSubmissions + "/" + v.ID
	request("GET", path, "", token, 403)
	request("POST", path+"/transfer", `{"expectedStatus":"pending","itemIds":["1"]}`, token, 403)
	request("POST", path+"/reject", `{"expectedStatus":"pending","reviewNote":"test"}`, token, 403)
	if len(f.writes) != 0 {
		t.Fatal("self transfer")
	}
	page := bot("GET", internal+"?telegramId=10001", "", 200)
	if !strings.Contains(page, v.ID) || !strings.Contains(page, `"remaining":4`) || strings.Contains(page, secret) {
		t.Fatal("wrong bot quota")
	}
	makeBody := func(id string) string { return `{"telegramId":10001,"userId":"` + id + `",` + body[1:] }
	bot("POST", internal, makeBody(other.ID), 403)
	bot("POST", internal, makeBody(author.ID), 409)
	if f.reads != 1 {
		t.Fatal("duplicate should not reach provider")
	}
	page = request("GET", reviewSubmissions+"?keyword=resauthor&status=pending", "", reviewer, 200)
	if !strings.Contains(page, v.ID) || strings.Contains(page, secret) || strings.Contains(page, "xYz9") {
		t.Fatal("unsafe admin list")
	}
	detail := decode(request("GET", path, "", reviewer, 200))
	if !detail.CanReview || len(detail.Items) != 2 || detail.Password != "xYz9" {
		t.Fatal("missing authorized details")
	}
	mutation := request("POST", path+"/transfer", `{"expectedStatus":"pending","itemIds":["1","2"]}`, reviewer, 200)
	if strings.Contains(mutation, secret) || strings.Contains(mutation, "xYz9") {
		t.Fatal("mutation disclosed credentials")
	}
	v = decode(mutation)
	if v.Status != "needs_review" || v.AttemptID == "" || len(f.writes) != 1 {
		t.Fatalf("transfer state %s", v.Status)
	}
	request("POST", path+"/transfer", `{"expectedStatus":"pending","itemIds":["1","2"]}`, reviewer, 409)
	reconcile := `{"attemptId":"` + v.AttemptID + `","receivedIds":["1"],"failedIds":["2"],"evidence":"核对接收记录"}`
	request("POST", path+"/reconcile", reconcile, token, 403)
	v = decode(request("POST", path+"/reconcile", reconcile, reviewer, 200))
	if v.Status != "transfer_failed" || len(v.FailedIDs) != 1 || v.FailedIDs[0] != "2" {
		t.Fatal("incorrect retry set")
	}
	request("POST", path+"/reconcile", reconcile, reviewer, 409)
	request("POST", path+"/transfer", `{"expectedStatus":"pending","itemIds":["1","2"]}`, reviewer, 409)
	age := func() {
		if err := h.database.Exec("UPDATE resource_transfer_attempts SET created_at=now()-interval '3 seconds'").Error; err != nil {
			t.Fatal(err)
		}
	}
	age()
	v = decode(request("POST", path+"/transfer", `{"expectedStatus":"transfer_failed","expectedAttemptId":"`+v.AttemptID+`","itemIds":["2"]}`, reviewer, 200))
	if v.Status != "awaiting_import" || len(v.ReceivedIDs) != 2 || len(f.writes) != 2 || len(f.writes[1]) != 1 || f.writes[1][0].ID != "2" {
		t.Fatalf("incorrect retry %s", v.Status)
	}
	logs := request("GET", "/api/v1/admin/operation-logs?target="+v.ID, "", h.adminToken, 200)
	if strings.Contains(logs, secret) || strings.Contains(logs, "xYz9") || !strings.Contains(logs, "denied") || !strings.Contains(logs, "ReconcileResourceSubmission") {
		t.Fatal("wrong audit")
	}
	request("POST", path+"/reject", `{"expectedStatus":"pending","reviewNote":"https://115.com/s/test"}`, reviewer, 400)
	request("POST", path+"/reject", `{"expectedStatus":"pending","reviewNote":"重复版本"}`, reviewer, 409)
	request("POST", path+"/reject", `{"expectedStatus":"awaiting_import","expectedAttemptId":"`+v.AttemptID+`","reviewNote":"重复版本"}`, reviewer, 200)
	age()
	// 模拟下一次投稿后的外部接收回执晚于恢复扫描到达。
	// 用新实例复核驳回后可重提，避免依赖进程内的短期限频计时。
	h.submissions.Service = makeService()
	v = decode(bot("POST", internal, makeBody(author.ID), 200))
	if v.Source != "telegram" || v.Status != "pending" {
		t.Fatal("resubmit failed")
	}
	f.onReceive = func() {
		if err := h.database.Exec("UPDATE resource_submissions SET updated_at=now()-interval '3 minutes' WHERE id=?", v.ID).Error; err != nil {
			t.Fatal(err)
		}
		request("GET", reviewSubmissions, "", reviewer, 200)
	}
	path = reviewSubmissions + "/" + v.ID
	request("POST", path+"/transfer", `{"expectedStatus":"pending","itemIds":["1"]}`, reviewer, 409)
	if got := decode(request("GET", path, "", reviewer, 200)); got.Status != "needs_review" {
		t.Fatal("late receipt overwrote recovery")
	}
	bot("GET", "settings/RESOURCE_SUBMISSION_RECEIVE_DIR", "", 403)
	// 已核对为未收到的项允许重试，但预检期间更换源账号或撤权必须阻止实际写入。
	v = decode(request("GET", path, "", reviewer, 200))
	v = decode(request("POST", path+"/reconcile", `{"attemptId":"`+v.AttemptID+`","receivedIds":[],"failedIds":["1"],"evidence":"核对未收到"}`, reviewer, 200))
	retry := func() string {
		return `{"itemIds":["1"],"expectedStatus":"transfer_failed","expectedAttemptId":"` + v.AttemptID + `"}`
	}
	age()
	f.onReceive = nil
	f.beforeWrite = func() { sourceID = "changed" }
	v = decode(request("POST", path+"/transfer", retry(), reviewer, 200))
	if v.Status != "transfer_failed" || len(f.writes) != 3 {
		t.Fatal("wrote after source change")
	}
	age()
	sourceID = "source"
	f.beforeWrite = func() {
		if err := h.database.Model(&other).Update("is_operator", false).Error; err != nil {
			t.Fatal(err)
		}
	}
	denied := request("POST", path+"/transfer", retry(), reviewer, 403)
	if len(f.writes) != 3 || strings.Contains(denied, "xYz9") || strings.Contains(denied, secret) {
		t.Fatal("write or secret returned after revocation")
	}
	request("GET", path, "", reviewer, 403)
	var generated struct{ Data struct{ APIKey string } }
	if err := json.Unmarshal([]byte(request("POST", "/api/v1/admin/external-api-key", "", h.adminToken, 200)), &generated); err != nil || generated.Data.APIKey == "" {
		t.Fatal("could not make test key")
	}
	key := generated.Data.APIKey
	request("GET", reviewSubmissions, "", key, 403)
	request("PATCH", "/api/v1/admin/configs/RESOURCE_SUBMISSION_RECEIVE_DIR", `{"value":"/other"}`, key, 403)
	if strings.Contains(request("GET", "/api/v1/admin/configs", "", key, 200), "RESOURCE_SUBMISSION_") {
		t.Fatal("submission settings disclosed")
	}

}

// 跨实例模拟同一会员同时从 Web 和 Telegram 争用最后一个名额。
func TestIntegrationResourceSubmissionQuota(t *testing.T) {
	h := newIntegrationHarness(t)
	tg := int64(30001)
	u := h.seedUser(t, models.User{Username: "dailyquota", Email: "dailyquota@example.org", TelegramID: &tg})
	set := func(k, v string) {
		t.Helper()
		if err := h.database.Exec("INSERT INTO settings (key,value) VALUES (?,?) ON CONFLICT (key) DO UPDATE SET value=excluded.value", k, v).Error; err != nil {
			t.Fatal(err)
		}
		config.InvalidateCachedSetting(k)
		t.Cleanup(func() { config.InvalidateCachedSetting(k) })
	}
	set("RESOURCE_SUBMISSION_DAILY_LIMIT", "1")
	set("RESOURCE_SUBMISSION_DEFAULT_POINTS", "17")
	loc := config.LoadConfiguredTimezone()
	service := func() *rp.Service {
		return rp.New(h.database, os.Getenv("CONFIG_ENCRYPTION_KEY"), loc, &fakeShares{}, nil)
	}
	input := rp.Input{ShareText: "https://115.com/s/testQuota", MediaType: "movie", Title: "test", BasePoints: 17}
	res := make(chan error, 2)
	for _, tid := range []int64{0, tg} {
		svc := service()
		go func() {
			req := input
			if tid != 0 {
				req.ShareText += "bot"
			}
			_, err := svc.Submit(t.Context(), rp.Member{UserID: u.ID, TelegramID: tid}, req)
			res <- err
		}()
	}
	a, b := <-res, <-res
	if !(a == nil && errors.Is(b, rp.ErrQuota) || b == nil && errors.Is(a, rp.ErrQuota)) {
		t.Fatalf("quota race %v and %v", a, b)
	}
	set("RESOURCE_SUBMISSION_DEFAULT_POINTS", "20")
	member := rp.Member{UserID: u.ID}
	list, err := service().List(t.Context(), rp.Query{}, member, nil)
	if err != nil || list.BasePoints != 20 || list.Remaining != 0 || len(list.Data) != 1 || list.Data[0].BasePoints != 17 || list.BusinessTimezone != loc.String() {
		t.Fatal("quota or points snapshot mismatch")
	}
	if _, err := service().Submit(t.Context(), member, input); !errors.Is(err, rp.ErrPoints) {
		t.Fatal("stale reward accepted")
	}
	now := time.Now().In(loc)
	y, m, d := now.Date()
	before := time.Date(y, m, d, 0, 0, 0, 0, loc).Add(-time.Second)
	if err := h.database.Model(&models.ResourceSubmission{}).Where("user_id=?", u.ID).Update("created_at", before).Error; err != nil {
		t.Fatal(err)
	}
	list, err = service().List(t.Context(), rp.Query{}, rp.Member{TelegramID: tg}, nil)
	if err != nil || list.Remaining != 1 {
		t.Fatal("business date did not reset member quota")
	}
}

// 以同一笔真实入账完成兑换，避免各阶段单独造数掩盖接口衔接问题。
func TestIntegrationResourceSubmissionToLibrary(t *testing.T) {
	h := newIntegrationHarness(t)
	f := &fakeShares{}
	h.submissions.Service = rp.New(h.database, os.Getenv("CONFIG_ENCRYPTION_KEY"), config.LoadConfiguredTimezone(), f, func(context.Context) (string, p115.Credential, error) {
		return "source", p115.Credential{AccountID: "source"}, nil
	}).WithLibraries(&hiddenLibraryFake{h: h})
	user := h.seedUser(t, models.User{Username: "collector", Email: "collector@example.org", EmbyID: "collector"})
	member := integrationAdminToken(t, user)
	op := integrationAdminToken(t, h.seedUser(t, models.User{Username: "reviewop", Email: "reviewop@example.org", IsOperator: true}))
	request := func(actor, method, path, body string, want int, out any) {
		t.Helper()
		r := h.performAuthenticatedRequest(method, path, []byte(body), actor)
		if r.Code != want || out != nil && json.Unmarshal(r.Body.Bytes(), out) != nil {
			t.Fatalf("%s %s got %d want %d or invalid response", method, path, r.Code, want)
		}
	}
	request(h.adminToken, "PUT", testConfig, offer, 200, nil)
	var submission, received rp.View
	request(member, "POST", memberSubmissions, `{"shareText":"https://115.com/s/ExampleShareID","title":"demo","mediaType":"movie","basePoints":10}`, 200, &submission)
	path := reviewSubmissions + "/" + submission.ID
	request(op, "POST", path+"/transfer", `{"expectedStatus":"pending","itemIds":["1"]}`, 200, &received)
	if received.Status != "awaiting_import" || len(f.writes) != 1 {
		t.Fatal("missing transfer")
	}
	request(member, "POST", testRedeem, pricedRequest(0, 1, "before-import"), 409, nil)
	request(op, "POST", path+"/approve", `{"expectedStatus":"awaiting_import","expectedAttemptId":"`+received.AttemptID+`","bonusPoints":10}`, 200, nil)
	var grant hiddenReceipt
	request(member, "POST", testRedeem, pricedRequest(0, 1, "after-import"), 200, &grant)
	var page rp.PointsPage
	request(member, "GET", myPoints, "", 200, &page)
	if grant.ID == "" || len(grant.Members) != 1 || grant.Members[0].LibraryID != testLibraryID || grant.BalanceAfter != 0 || page.Balance != 0 || len(page.Data) != 2 ||
		page.Data[0].RefID != grant.ID || page.Data[0].Delta != -20 || page.Data[1].RefID != submission.ID || page.Data[1].Delta != 20 {
		t.Fatal("approval and redemption did not settle on the same ledger")
	}
}
