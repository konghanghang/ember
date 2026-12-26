package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/policy"
)

const (
	myLibraries    = "/api/v1/user/hidden-libraries"
	adminLibraries = "/api/v1/admin/hidden-libraries"
	adminGrants    = "/api/v1/admin/hidden-library-grants"
	testLibraryID  = "aa998877665544332211ffeeddccbbaa"
	testConfig     = adminLibraries + "/" + testLibraryID
	testRedeem     = myLibraries + "/" + testLibraryID + "/redeem"
	offer          = `{"pointsPerMonth":20,"description":"test","sortOrder":1,"enabled":true}`
)

// 模拟远端库清单和任务消费，只允许同步已提交的数据库任务。
type hiddenLibraryFake struct {
	h                          *integrationHarness
	missing, offline, failSync bool
	beforeInventory            func()
	missingMember              string
}

func (f *hiddenLibraryFake) GetAdminMediaLibraries() ([]policy.MediaLibraryOption, error) {
	if f.beforeInventory != nil {
		before := f.beforeInventory
		f.beforeInventory = nil
		before()
	}
	if f.offline {
		return nil, errors.New("catalog offline")
	}
	if f.missing {
		return []policy.MediaLibraryOption{}, nil
	}
	libs := []policy.MediaLibraryOption{
		{ID: testLibraryID, Name: "电影", Type: "movies"},
		{ID: "film-b", Name: "影展", Type: "movies"},
		{ID: "film-c", Name: "纪录片", Type: "movies"},
		{ID: "film-d", Name: "动画", Type: "movies"},
		{ID: "boxsets", Name: "合集", Type: "boxsets"},
	}
	for i, lib := range libs {
		if lib.ID == f.missingMember {
			return append(libs[:i], libs[i+1:]...), nil
		}
	}
	return libs, nil
}

func (f *hiddenLibraryFake) ProcessPendingUserPolicySync(ctx context.Context, userID string) error {
	state := policy.SyncStatusSynced
	if f.failSync {
		state = policy.SyncStatusFailed
	}
	result := f.h.database.WithContext(ctx).Model(&models.EmbyPolicySyncTask{}).Where("user_id = ? AND status = ?", userID, policy.SyncStatusPending).Update("status", state)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("missing pending task")
	}
	if f.failSync {
		return errors.New("simulated sync failure")
	}
	return nil
}

type packageMember struct {
	LibraryID, LibraryName, LibraryType string
}

type hiddenReceipt struct {
	Members                                []packageMember
	ID, LibraryID, LibraryName, SyncStatus string
	BalanceAfter, Version                  int64
	ExpiresAt                              time.Time
}

type hiddenCard struct {
	ConfigVersion                  int64
	Members                        []packageMember
	OwnedLibraryIDs                []string
	ProjectedExpiresAt             *time.Time
	ActiveCount                    int
	LibraryID, LibraryName, Status string
	PointsPerMonth, Version        int64
	Included, Enabled, Unavailable bool
	ExpiresAt                      *time.Time
}

type hiddenCatalog struct {
	BusinessTimezone  string
	Data              []hiddenCard
	DurationDays      int
	Balance           int64
	Eligible, Enabled bool
}

// 每次主动兑换都传入独立请求标识和用户确认时看到的版本。
func redeemRequest(version int64, key string) string {
	return fmt.Sprintf(`{"pointsPerMonth":20,"durationDays":30,"version":%d,"idempotencyKey":"%s"}`, version, key)
}

func pricedRequest(version, configVersion int64, key string) string {
	return fmt.Sprintf(`{"pointsPerMonth":20,"durationDays":30,"version":%d,"configVersion":%d,"idempotencyKey":"%s"}`, version, configVersion, key)
}

func TestIntegrationHiddenLibrary(t *testing.T) {
	h := newIntegrationHarness(t)
	fake := &hiddenLibraryFake{h: h}
	h.submissions.Service.WithLibraries(fake)
	user := h.seedUser(t, models.User{Username: "libuser", Email: "libuser@example.org", EmbyID: "lib-user"})
	operator := h.seedUser(t, models.User{Username: "libop", Email: "libop@example.org", EmbyID: "lib-op", IsOperator: true})
	member, other := integrationAdminToken(t, user), integrationAdminToken(t, operator)
	if err := h.database.Create(&models.UserPointBalance{UserID: user.ID, Balance: 100}).Error; err != nil {
		t.Fatal(err)
	}
	request := func(method, path, payload, token string, want int) []byte {
		t.Helper()
		w := h.performAuthenticatedRequest(method, path, []byte(payload), token)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
		}
		return w.Body.Bytes()
	}
	catalog := func(token string) hiddenCatalog {
		t.Helper()
		var p hiddenCatalog
		if err := json.Unmarshal(request("GET", myLibraries, "", token, 200), &p); err != nil || p.DurationDays != 30 || p.BusinessTimezone == "" || !p.Enabled || !p.Eligible {
			t.Fatal("wrong member catalog")
		}
		if len(p.Data) != 1 || p.Data[0].LibraryID != testLibraryID || p.Data[0].PointsPerMonth != 20 || p.Data[0].LibraryName != "电影" {
			t.Fatal("wrong member library card")
		}
		return p
	}
	checkCounts := func(balance, entries, synced int64) {
		t.Helper()
		var b models.UserPointBalance
		if err := h.database.Where("user_id=?", user.ID).Take(&b).Error; err != nil || b.Balance != balance {
			t.Fatalf("balance got %d want %d", b.Balance, balance)
		}
		for _, c := range []struct {
			model  any
			filter string
			want   int64
		}{
			{&models.PointLedger{}, "reason_type='hidden_library_redeem'", entries},
			{&models.EmbyPolicySyncTask{}, "status='synced'", synced},
		} {
			var n int64
			if err := h.database.Model(c.model).Where("user_id=?", user.ID).Where(c.filter).Count(&n).Error; err != nil || n != c.want {
				t.Fatalf("%T got %d want %d, err %v", c.model, n, c.want, err)
			}
		}
	}
	var key struct{ Data struct{ APIKey string } }
	if err := json.Unmarshal(request("POST", "/api/v1/admin/external-api-key", "", h.adminToken, 200), &key); err != nil || key.Data.APIKey == "" {
		t.Fatal("cannot create test key")
	}
	for _, identity := range []string{member, other, key.Data.APIKey} {
		request("GET", adminLibraries, "", identity, 403)
		request("PUT", testConfig, offer, identity, 403)
		request("GET", adminGrants, "", identity, 403)
	}
	request("PUT", testConfig, offer, h.adminToken, 200)
	if p := catalog(member); p.Balance != 100 || p.Data[0].Version != 0 || p.Data[0].Included || p.Data[0].Unavailable || !p.Data[0].Enabled {
		t.Fatal("incorrect initial state")
	}
	body := redeemRequest(0, "library-first")
	request("POST", testRedeem, body, other, 409)
	request("POST", testRedeem, strings.Replace(body, ":20", ":21", 1), member, 409)
	request("POST", testRedeem, strings.Replace(body, ":30", ":31", 1), member, 409)
	checkCounts(100, 0, 0)
	// 多端重放同一请求，只扣一次且返回同一授权。
	a, b := parallelPointRequests(h, testRedeem, member, body, body)
	var first, replay hiddenReceipt
	if a.Code != 200 || b.Code != 200 || json.Unmarshal(a.Body.Bytes(), &first) != nil || json.Unmarshal(b.Body.Bytes(), &replay) != nil {
		t.Fatalf("unexpected replay %d %d", a.Code, b.Code)
	}
	if first.ID == "" || first.LibraryID != testLibraryID || first.Version != 1 || first.BalanceAfter != 80 || time.Until(first.ExpiresAt) < 29*24*time.Hour {
		t.Fatal("first exchange did not issue a full period")
	}
	if first.ID != replay.ID || replay.Version != first.Version || replay.BalanceAfter != first.BalanceAfter || !first.ExpiresAt.Equal(replay.ExpiresAt) {
		t.Fatal("concurrent replay changed the original receipt")
	}
	checkCounts(80, 1, 1)
	pointsPath := "/api/v1/admin/users/" + user.ID + "/points"
	if strings.Contains(string(request("GET", pointsPath, "", other, 200)), `"redemption"`) ||
		!strings.Contains(string(request("GET", myPoints, "", member, 200)), `"redemption"`) {
		t.Fatal("incorrect redemption detail visibility")
	}
	if p := catalog(other); p.Balance != 0 || p.Data[0].ExpiresAt != nil || p.Data[0].Version != 0 {
		t.Fatal("another member inherited personal grant")
	}
	for _, path := range []string{adminLibraries, adminGrants} {
		if !strings.Contains(string(request("GET", path, "", h.adminToken, 200)), testLibraryID) {
			t.Fatalf("missing library from %s", path)
		}
	}
	// 同一版本两次不同的主动续期，旧版本不能静默再扣一次。
	a, b = parallelPointRequests(h, testRedeem, member, redeemRequest(1, "library-renew-1"), redeemRequest(1, "library-renew-2"))
	var renewal hiddenReceipt
	if a.Code != 200 || b.Code != 409 || json.Unmarshal(a.Body.Bytes(), &renewal) != nil {
		t.Fatalf("renewal status %d %d", a.Code, b.Code)
	}
	if renewal.ID != first.ID || renewal.Version != 2 || renewal.BalanceAfter != 60 || (renewal.ExpiresAt.Sub(first.ExpiresAt)-30*24*time.Hour).Abs() >= time.Microsecond {
		t.Fatal("renewal must extend exactly one period")
	}
	request("POST", testRedeem, redeemRequest(2, "library-first"), member, 409)
	if json.Unmarshal(request("POST", testRedeem, body, member, 200), &replay) != nil || replay.BalanceAfter != 80 || !replay.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatal("old receipt changed after renewal")
	}
	revoke := adminGrants + "/" + first.ID + "/revoke"
	const removal = `{"version":2,"reason":"manual"}`
	request("POST", revoke, removal, other, 403)
	request("POST", revoke, removal, key.Data.APIKey, 403)
	request("POST", revoke, strings.Replace(removal, ":2", ":1", 1), h.adminToken, 409)
	edit := func(version int, enabled bool) {
		t.Helper()
		payload := fmt.Sprintf(`{"libraryIds":["%s"],"libraryName":"电影","pointsPerMonth":20,"description":"test","sortOrder":1,"enabled":%t,"configVersion":%d}`, testLibraryID, enabled, version)
		request("PUT", testConfig, payload, h.adminToken, 200)
	}
	edit(1, false)
	if p := catalog(member); p.Data[0].Enabled || p.Data[0].ExpiresAt == nil || p.Data[0].ExpiresAt.Sub(renewal.ExpiresAt).Abs() >= time.Microsecond {
		t.Fatal("disabling exchange removed active grant")
	}
	request("POST", testRedeem, pricedRequest(2, 2, "library-disabled"), member, 409)
	checkCounts(60, 2, 2)
	request("POST", revoke, removal, h.adminToken, 200)
	request("POST", revoke, removal, h.adminToken, 409)
	checkCounts(60, 2, 3)
	edit(2, true)
	request("PUT", testConfig, offer, h.adminToken, 409)
	request("POST", testRedeem, redeemRequest(3, "legacy-edit"), member, 409)
	if json.Unmarshal(request("POST", testRedeem, body, member, 200), &replay) != nil || replay.BalanceAfter != 80 || !replay.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatal("legacy replay no longer returned original receipt")
	}
	if p := catalog(member); p.Data[0].Status != "revoked" || p.Data[0].Version != 3 {
		t.Fatal("revocation not persisted")
	}
	var again hiddenReceipt
	if json.Unmarshal(request("POST", testRedeem, pricedRequest(3, 3, "library-reopen"), member, 200), &again) != nil || again.Version != 4 || !again.ExpiresAt.Before(renewal.ExpiresAt) {
		t.Fatal("reopening must start a fresh period")
	}
	if err := h.database.Table("user_hidden_library_grants").Where("id=?", again.ID).Update("expires_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	for path, token := range map[string]string{myLibraries: member, adminGrants: h.adminToken} {
		if !strings.Contains(string(request("GET", path, "", token, 200)), `"syncStatus":"awaiting_expiry"`) {
			t.Fatalf("missing pending expiry status for %s", path)
		}
	}
	edit(3, false)
	hidden := string(request("GET", myLibraries, "", member, 200))
	if strings.Contains(hidden, testLibraryID) || !strings.Contains(hidden, `"syncStatus":"awaiting_expiry"`) {
		t.Fatal("expired off-sale library should be hidden without claiming a completed sync")
	}
	edit(4, true)
	for range 2 {
		if err := h.submissions.Service.ExpireGrants(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	checkCounts(40, 3, 5)
	if p := catalog(member); p.Data[0].Status != "expired" || p.Data[0].Version != 5 {
		t.Fatal("expiry not persisted")
	}
	// 到期后再次兑换应使用原授权行的新版本，旧回收任务不得再次回收。
	var reopened hiddenReceipt
	if json.Unmarshal(request("POST", testRedeem, pricedRequest(5, 5, "library-after-expiry"), member, 200), &reopened) != nil || reopened.ID != first.ID || reopened.Version != 6 || time.Until(reopened.ExpiresAt) < 29*24*time.Hour {
		t.Fatal("expired grant did not restart from now")
	}
	if err := h.submissions.Service.ExpireGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	if p := catalog(member); p.Data[0].Status != "active" || p.Data[0].Version != 6 {
		t.Fatal("new grant removed by expiry scan")
	}
	checkCounts(20, 4, 6)
}

// 交易落库前同步任务失败必须回滚，已提交后的远端失败则留下可重试记录。
func TestIntegrationHiddenLibraryGuards(t *testing.T) {
	h := newIntegrationHarness(t)
	fake := &hiddenLibraryFake{h: h}
	h.submissions.Service.WithLibraries(fake)
	user := h.seedUser(t, models.User{Username: "libguards", Email: "libguards@example.org", EmbyID: "lib-guards"})
	token := integrationAdminToken(t, user)
	if err := h.database.Create(&models.UserPointBalance{UserID: user.ID, Balance: 40}).Error; err != nil {
		t.Fatal(err)
	}
	if res := h.performAdminRequest("PUT", testConfig, []byte(offer)); res.Code != 200 {
		t.Fatalf("new offer %d", res.Code)
	}
	try := func(status int) []byte {
		t.Helper()
		w := h.performAuthenticatedRequest("POST", testRedeem, []byte(redeemRequest(0, "first-order")), token)
		if w.Code != status {
			t.Fatalf("got %d want %d", w.Code, status)
		}
		return w.Body.Bytes()
	}
	set := func(field string, v any) {
		t.Helper()
		if err := h.database.Model(&models.User{}).Where("id=?", user.ID).Update(field, v).Error; err != nil {
			t.Fatal(err)
		}
	}
	set("emby_id", "")
	try(403)
	set("emby_id", user.EmbyID)
	set("resource_access_granted", false)
	try(403)
	set("resource_access_granted", true)
	set("emby_access_disabled", true)
	try(403)
	set("emby_access_disabled", false)
	library := models.PlanGroupMediaLibrary{PlanGroupKey: *user.PlanGroup, LibraryID: testLibraryID, LibraryName: "电影", LibraryType: "movies"}
	if err := h.database.Create(&library).Error; err != nil {
		t.Fatal(err)
	}
	try(409)
	var p hiddenCatalog
	res := h.performAuthenticatedRequest("GET", myLibraries, nil, token)
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &p) != nil || len(p.Data) != 1 || !p.Data[0].Included {
		t.Fatal("template inclusion missing")
	}
	if err := h.database.Delete(&library).Error; err != nil {
		t.Fatal(err)
	}
	fake.offline = true
	try(503)
	fake.offline = false
	var cfg models.HiddenLibraryConfig
	if err := h.database.Where("library_id=?", testLibraryID).Take(&cfg).Error; err != nil || cfg.Unavailable {
		t.Fatal("transient outage marked library deleted")
	}
	if err := h.database.Exec(`ALTER TABLE emby_policy_sync_tasks ADD CONSTRAINT refuse_policy_sync CHECK (status <> 'pending')`).Error; err != nil {
		t.Fatal(err)
	}
	try(500)
	if err := h.database.Exec("ALTER TABLE emby_policy_sync_tasks DROP CONSTRAINT refuse_policy_sync").Error; err != nil {
		t.Fatal(err)
	}
	var balance models.UserPointBalance
	if err := h.database.Where("user_id=?", user.ID).Take(&balance).Error; err != nil || balance.Balance != 40 {
		t.Fatal("failed sync intent changed balance")
	}
	for _, model := range []any{&models.PointLedger{}, &models.UserHiddenLibraryGrant{}} {
		var n int64
		if err := h.database.Model(model).Where("user_id=?", user.ID).Count(&n).Error; err != nil || n != 0 {
			t.Fatalf("failed sync intent left %T", model)
		}
	}
	fake.failSync = true
	var receipt hiddenReceipt
	if json.Unmarshal(try(200), &receipt) != nil || receipt.BalanceAfter != 20 || receipt.SyncStatus != "failed" {
		t.Fatalf("bad post-commit sync receipt %q", receipt.SyncStatus)
	}
	var failed int64
	if err := h.database.Model(&models.EmbyPolicySyncTask{}).Where("user_id=? AND status='failed'", user.ID).Count(&failed).Error; err != nil || failed != 1 {
		t.Fatal("missing recoverable sync failure")
	}
	fake.missing = true
	w := h.performAuthenticatedRequest("POST", testRedeem, []byte(redeemRequest(1, "next-order")), token)
	if w.Code != 409 {
		t.Fatalf("removed library exchange %d", w.Code)
	}
	if err := h.database.Where("user_id=?", user.ID).Take(&balance).Error; err != nil || balance.Balance != 20 {
		t.Fatal("removed library charged member")
	}
}
