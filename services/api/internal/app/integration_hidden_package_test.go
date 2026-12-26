package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

// 同一会员的模板、重叠兑换包与历史交易快照各自独立。
func TestIntegrationHiddenPackage(t *testing.T) {
	h := newIntegrationHarness(t)
	fake := &hiddenLibraryFake{h: h}
	h.submissions.Service.WithLibraries(fake)
	owner := h.seedUser(t, models.User{Username: "bundleuser", Email: "bundle@example.org", EmbyID: "bundle-user"})
	token := integrationAdminToken(t, owner)
	if err := h.database.Create(&models.UserPointBalance{UserID: owner.ID, Balance: 100}).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.database.Create(&models.PlanGroupMediaLibrary{PlanGroupKey: *owner.PlanGroup, LibraryID: testLibraryID, LibraryName: "电影", LibraryType: "movies"}).Error; err != nil {
		t.Fatal(err)
	}
	request := func(method, path, payload, identity string, want int, out any) {
		t.Helper()
		w := h.performAuthenticatedRequest(method, path, []byte(payload), identity)
		if w.Code != want || out != nil && json.Unmarshal(w.Body.Bytes(), out) != nil {
			t.Fatalf("%s %s status %d want %d or invalid response", method, path, w.Code, want)
		}
	}
	offerBody := func(name string, ids []string, version, count int) string {
		t.Helper()
		m := map[string]any{"libraryName": name, "libraryIds": ids, "pointsPerMonth": 20, "sortOrder": 2, "enabled": true, "configVersion": version}
		if count >= 0 {
			m["confirmedActiveCount"] = count
		}
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	create := func(name string, ids ...string) hiddenCard {
		t.Helper()
		var card hiddenCard
		request("POST", adminLibraries, offerBody(name, ids, 0, -1), h.adminToken, 200, &card)
		if card.LibraryID == "" || slices.Contains(ids, card.LibraryID) || card.LibraryName != name || card.ConfigVersion != 1 || len(card.Members) != len(ids) {
			t.Fatal("wrong package identity or contents")
		}
		return card
	}
	catalog := func(id string, balance int64) hiddenCard {
		t.Helper()
		var c hiddenCatalog
		request("GET", myLibraries, "", token, 200, &c)
		if c.Balance != balance {
			t.Fatalf("balance %d want %d", c.Balance, balance)
		}
		for _, card := range c.Data {
			if card.LibraryID == id {
				return card
			}
		}
		t.Fatal("missing package")
		return hiddenCard{}
	}
	access := func(ids ...string) {
		t.Helper()
		var got []string
		if err := h.database.Table("user_hidden_library_access").Where("user_id=? AND active", owner.ID).Order("library_id").Pluck("library_id", &got).Error; err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, ids) {
			t.Fatalf("active package libraries %v want %v", got, ids)
		}
	}
	const b, c, d = "film-b", "film-c", "film-d"
	request("POST", adminLibraries, offerBody("受限", []string{b}, 0, -1), token, 403, nil)
	request("POST", adminLibraries, offerBody("重复库", []string{b, b}, 0, -1), h.adminToken, 400, nil)
	request("POST", adminLibraries, offerBody("系统合集", []string{"boxsets"}, 0, -1), h.adminToken, 409, nil)
	full := create("全能包", testLibraryID, b, c)
	small := create("影展包", b)
	included := create("套餐包", testLibraryID)
	redeem := func(id string) string { return myLibraries + "/" + id + "/redeem" }
	retired := create("旧影展包", b)
	// 已撤销的会员从未拿到后加入的库，不得在新增或移除时生成该库的个人来源历史。
	former := h.seedUser(t, models.User{Username: "formerholder", Email: "former@example.org", EmbyID: "former-holder"})
	if err := h.database.Create(&models.UserPointBalance{UserID: former.ID, Balance: 20}).Error; err != nil {
		t.Fatal(err)
	}
	var old hiddenReceipt
	request("POST", redeem(retired.LibraryID), pricedRequest(0, 1, "former-buy"), integrationAdminToken(t, former), 200, &old)
	request("POST", adminGrants+"/"+old.ID+"/revoke", fmt.Sprintf(`{"version":%d,"reason":"manual"}`, old.Version), h.adminToken, 200, nil)
	for i, ids := range [][]string{{b, c}, {b}} {
		request("PUT", adminLibraries+"/"+retired.LibraryID, offerBody("影展包", ids, i+1, 0), h.adminToken, 200, nil)
		for _, table := range []string{"user_hidden_library_access", "user_hidden_library_history"} {
			var n int64
			if err := h.database.Table(table).Where("user_id=? AND library_id=?", former.ID, c).Count(&n).Error; err != nil || n != 0 {
				t.Fatalf("revoked holder inherited new member after edit %d in %s: rows=%d err=%v", i+1, table, n, err)
			}
		}
	}

	if card := catalog(included.LibraryID, 100); !card.Included {
		t.Fatal("full template coverage not detected")
	}
	request("POST", redeem(included.LibraryID), pricedRequest(0, 1, "included-offer"), token, 409, nil)
	if card := catalog(full.LibraryID, 100); card.Included || !slices.Equal(card.OwnedLibraryIDs, []string{testLibraryID}) || card.ProjectedExpiresAt == nil {
		t.Fatal("partial template coverage must permit full-price purchase")
	}
	// 远端目录少一个成员时不得整包扣分，也不能按剩余成员降级发放。
	fake.missingMember = c
	request("POST", redeem(full.LibraryID), pricedRequest(0, 1, "partial-missing"), token, 409, nil)
	fake.missingMember = ""
	// 校验清单期间管理员修改成员，交易必须按锁内版本拒绝旧报价。
	edited := create("编辑中", b)
	fake.beforeInventory = func() {
		request("PUT", adminLibraries+"/"+edited.LibraryID, offerBody("编辑中", []string{b, d}, 1, 0), h.adminToken, 200, nil)
	}
	request("POST", redeem(edited.LibraryID), pricedRequest(0, 1, "edit-race"), token, 409, nil)
	request("POST", redeem(small.LibraryID), redeemRequest(0, "missing-version"), token, 409, nil)
	catalog(edited.LibraryID, 100)
	access()
	original := pricedRequest(0, 1, "original-order")
	var receipt hiddenReceipt
	request("POST", redeem(full.LibraryID), original, token, 200, &receipt)
	if len(receipt.Members) != 3 || receipt.BalanceAfter != 80 || receipt.Version != 1 {
		t.Fatal("bundle not billed as one item")
	}
	if card := catalog(small.LibraryID, 80); card.Included || !slices.Equal(card.OwnedLibraryIDs, []string{b}) {
		t.Fatal("package overlap treated as template inclusion")
	}
	var separate hiddenReceipt
	request("POST", redeem(small.LibraryID), pricedRequest(0, 1, "smaller-order"), token, 200, &separate)
	if separate.ID == receipt.ID || separate.BalanceAfter != 60 {
		t.Fatal("overlapping package not independent")
	}
	access(testLibraryID, b, c)
	var adminCatalog hiddenCatalog
	request("GET", adminLibraries, "", h.adminToken, 200, &adminCatalog)
	if !slices.ContainsFunc(adminCatalog.Data, func(card hiddenCard) bool {
		return card.LibraryID == full.LibraryID && card.ActiveCount == 1
	}) {
		t.Fatal("holder count must count members, not libraries")
	}
	// 变更持有人数或配置版本后，旧确认不能写入。同步任务失败也不能留下部分配置。
	path := adminLibraries + "/" + full.LibraryID
	next := []string{testLibraryID, d}
	for _, n := range []int{-1, 0} {
		request("PUT", path, offerBody("更新包", next, 1, n), h.adminToken, 409, nil)
	}
	update := offerBody("更新包", next, 1, 1)
	if err := h.database.Exec(`ALTER TABLE emby_policy_sync_tasks ADD CONSTRAINT refuse_package_update CHECK (reason <> 'hidden_library_package_updated')`).Error; err != nil {
		t.Fatal(err)
	}
	request("PUT", path, update, h.adminToken, 500, nil)
	if card := catalog(full.LibraryID, 60); card.ConfigVersion != 1 || len(card.Members) != 3 {
		t.Fatal("failed task changed bundle")
	}
	access(testLibraryID, b, c)
	if err := h.database.Exec("ALTER TABLE emby_policy_sync_tasks DROP CONSTRAINT refuse_package_update").Error; err != nil {
		t.Fatal(err)
	}
	request("PUT", path, update, h.adminToken, 200, nil)
	// 等待实际异步消费，后续回收会复用该用户尚未完成的同步任务。
	deadline := time.Now().Add(5 * time.Second)
	for {
		var synced int64
		if err := h.database.Model(&models.EmbyPolicySyncTask{}).Where("user_id=? AND reason=? AND status='synced'", owner.ID, "hidden_library_package_updated").Count(&synced).Error; err != nil {
			t.Fatal(err)
		}
		if synced == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("holder policy intent not consumed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	request("PUT", path, update, h.adminToken, 409, nil)
	current := catalog(full.LibraryID, 60)
	if current.LibraryName != "更新包" || current.ConfigVersion != 2 || len(current.Members) != 2 || current.ExpiresAt == nil || current.ExpiresAt.Sub(receipt.ExpiresAt).Abs() >= time.Microsecond {
		t.Fatal("editing package changed grant or failed to update members")
	}
	access(testLibraryID, b, d)
	var n int64
	if err := h.database.Table("user_hidden_library_history").Where("user_id=? AND library_id=?", owner.ID, c).Count(&n).Error; err != nil || n != 1 {
		t.Fatal("removed library lost its personal origin")
	}
	if err := h.database.Model(&models.EmbyPolicySyncTask{}).Where("user_id=? AND reason=?", owner.ID, "hidden_library_package_updated").Count(&n).Error; err != nil || n != 1 {
		t.Fatal("missing holder policy intent")
	}
	request("POST", redeem(full.LibraryID), pricedRequest(1, 1, "stale-offer"), token, 409, nil)
	var replay hiddenReceipt
	request("POST", redeem(full.LibraryID), original, token, 200, &replay)
	if replay.ID != receipt.ID || replay.LibraryName != "全能包" || replay.BalanceAfter != 80 || !slices.Equal(replay.Members, receipt.Members) {
		t.Fatal("replay did not preserve sold snapshot")
	}
	if err := h.database.Model(&models.UserHiddenLibraryGrant{}).Where("id=?", receipt.ID).Update("expires_at", time.Now().Add(-time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.submissions.Service.ExpireGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	access(b)
	remaining := catalog(small.LibraryID, 60)
	if remaining.Status != "active" || remaining.ExpiresAt == nil || remaining.ExpiresAt.Sub(separate.ExpiresAt).Abs() >= time.Microsecond {
		t.Fatal("other package changed after expiry")
	}
	request("POST", adminGrants+"/"+separate.ID+"/revoke", fmt.Sprintf(`{"version":%d,"reason":"manual"}`, separate.Version), h.adminToken, 200, nil)
	access()
}
