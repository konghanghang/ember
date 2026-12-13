package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

type integrationBoundPlanGroupView struct {
	Key                      string `json:"key"`
	P115PlaybackMode         string `json:"p115PlaybackMode"`
	P115PlaybackAccountID    string `json:"p115PlaybackAccountId"`
	P115PlaybackAccountAlias string `json:"p115PlaybackAccountAlias"`
}

// seedIntegrationAdminPlaybackAccount 写入一个已验证、配置完整的管理员播放账号。
func seedIntegrationAdminPlaybackAccount(t *testing.T, harness *integrationHarness, id, providerUID string, enabled bool) models.P115Account {
	t.Helper()
	targetID, targetPath, maxStreams, now := "target-"+id, "/"+id, 3, time.Now().UTC()
	account := integrationP115Account(id, models.P115AccountRolePlayback, "cipher-"+id, providerUID)
	account.TargetParentID = &targetID
	account.TargetParentPath = &targetPath
	account.MaxConcurrentStreams = &maxStreams
	account.Status = models.P115AccountStatusActive
	account.LastValidatedAt = &now
	account.Enabled = enabled
	if err := harness.database.Create(&account).Error; err != nil {
		t.Fatalf("create administrator playback account %s: %v", id, err)
	}
	return account
}

func decodeIntegrationBoundPlanGroup(t *testing.T, body []byte) integrationBoundPlanGroupView {
	t.Helper()
	var view integrationBoundPlanGroupView
	if err := json.Unmarshal(body, &view); err != nil {
		t.Fatalf("decode plan group: %v body=%s", err, body)
	}
	return view
}

func TestIntegrationP115AdminPlaybackAccountsBindPlanGroups(t *testing.T) {
	harness := newIntegrationHarnessWithP115Validator(t, &integrationFakeP115Validator{t: t})
	accountA := seedIntegrationAdminPlaybackAccount(t, harness, "p115_admin_a", "901", false)
	accountB := seedIntegrationAdminPlaybackAccount(t, harness, "p115_admin_b", "902", false)
	disabled := seedIntegrationAdminPlaybackAccount(t, harness, "p115_admin_off", "903", false)

	// 两个播放账号可以同时启用。
	setIntegrationP115AccountEnabled(t, harness, accountA.ID, true, http.StatusOK)
	setIntegrationP115AccountEnabled(t, harness, accountB.ID, true, http.StatusOK)

	owner := harness.seedUser(t, models.User{Username: "p115_bind_owner", Email: "p115-bind-owner@example.com"})
	personal := integrationP115Account("p115_bind_personal", models.P115AccountRolePlayback, "cipher-bind-personal", "904")
	personal.OwnerUserID = &owner.ID
	if err := harness.database.Create(&personal).Error; err != nil {
		t.Fatalf("create personal account: %v", err)
	}
	source := integrationP115Account("p115_bind_source", models.P115AccountRoleSource, "cipher-bind-source", "905")
	if err := harness.database.Create(&source).Error; err != nil {
		t.Fatalf("create source account: %v", err)
	}

	for name, accountID := range map[string]string{
		"missing": "", "personal": personal.ID, "source": source.ID, "disabled": disabled.ID, "unknown": "p115_missing",
	} {
		body := `{"key":"BIND_REJECT","name":"reject","p115PlaybackMode":"system","p115PlaybackAccountId":"` + accountID + `"}`
		recorder := harness.performAdminRequest(http.MethodPost, "/api/v1/admin/plan-groups", []byte(body))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s account accepted for system plan group: status=%d body=%s", name, recorder.Code, recorder.Body.String())
		}
	}

	created := harness.performAdminRequest(http.MethodPost, "/api/v1/admin/plan-groups",
		[]byte(`{"key":"BIND_A","name":"绑定 A","p115PlaybackMode":"system","p115PlaybackAccountId":"`+accountA.ID+`"}`))
	assertIntegrationHTTPStatus(t, created.Code, http.StatusOK, created.Body.String())
	if view := decodeIntegrationBoundPlanGroup(t, created.Body.Bytes()); view.P115PlaybackAccountID != accountA.ID || view.P115PlaybackAccountAlias != accountA.Alias {
		t.Fatalf("created plan group binding = %+v", view)
	}

	// 账号列表返回绑定分组；未被绑定的播放账号返回空数组。
	list := harness.performAdminRequest(http.MethodGet, "/api/v1/admin/p115-accounts", nil)
	assertIntegrationHTTPStatus(t, list.Code, http.StatusOK, list.Body.String())
	var accounts struct {
		Data []struct {
			ID              string `json:"id"`
			BoundPlanGroups []struct {
				Key  string `json:"key"`
				Name string `json:"name"`
			} `json:"boundPlanGroups"`
		} `json:"data"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &accounts); err != nil {
		t.Fatalf("decode account list: %v", err)
	}
	bound := map[string]int{}
	for _, account := range accounts.Data {
		bound[account.ID] = len(account.BoundPlanGroups)
		if account.ID == accountA.ID && (len(account.BoundPlanGroups) != 1 || account.BoundPlanGroups[0].Key != "BIND_A" || account.BoundPlanGroups[0].Name != "绑定 A") {
			t.Fatalf("account A bound groups = %+v", account.BoundPlanGroups)
		}
		if account.ID == accountB.ID && account.BoundPlanGroups == nil {
			t.Fatal("unbound playback account must return an empty boundPlanGroups array")
		}
	}
	if bound[accountA.ID] != 1 || bound[accountB.ID] != 0 {
		t.Fatalf("bound group counts = %+v", bound)
	}

	// 停用仍被绑定的账号照常成功；之后只改其他字段仍可保存，但不能新绑到已停用账号。
	setIntegrationP115AccountEnabled(t, harness, accountA.ID, false, http.StatusOK)
	renamed := harness.performAdminRequest(http.MethodPut, "/api/v1/admin/plan-groups/BIND_A",
		[]byte(`{"name":"绑定 A 改名","p115PlaybackMode":"system","p115PlaybackAccountId":"`+accountA.ID+`"}`))
	assertIntegrationHTTPStatus(t, renamed.Code, http.StatusOK, renamed.Body.String())
	rejected := harness.performAdminRequest(http.MethodPost, "/api/v1/admin/plan-groups",
		[]byte(`{"key":"BIND_LATE","name":"late","p115PlaybackMode":"system","p115PlaybackAccountId":"`+accountA.ID+`"}`))
	assertIntegrationHTTPStatus(t, rejected.Code, http.StatusBadRequest, rejected.Body.String())

	rebound := harness.performAdminRequest(http.MethodPut, "/api/v1/admin/plan-groups/BIND_A",
		[]byte(`{"p115PlaybackMode":"system","p115PlaybackAccountId":"`+accountB.ID+`"}`))
	assertIntegrationHTTPStatus(t, rebound.Code, http.StatusOK, rebound.Body.String())
	if view := decodeIntegrationBoundPlanGroup(t, rebound.Body.Bytes()); view.P115PlaybackAccountID != accountB.ID || view.P115PlaybackAccountAlias != accountB.Alias {
		t.Fatalf("rebound plan group = %+v", view)
	}

	groups := harness.performAdminRequest(http.MethodGet, "/api/v1/admin/plan-groups", nil)
	assertIntegrationHTTPStatus(t, groups.Code, http.StatusOK, groups.Body.String())
	var groupList struct {
		Data []integrationBoundPlanGroupView `json:"data"`
	}
	if err := json.Unmarshal(groups.Body.Bytes(), &groupList); err != nil {
		t.Fatalf("decode plan groups: %v", err)
	}
	for _, group := range groupList.Data {
		if group.Key == "BIND_A" && (group.P115PlaybackAccountID != accountB.ID || group.P115PlaybackAccountAlias != accountB.Alias) {
			t.Fatalf("listed plan group binding = %+v", group)
		}
		if group.Key == "DEFAULT" && (group.P115PlaybackAccountID != "" || group.P115PlaybackAccountAlias != "") {
			t.Fatalf("personal plan group exposes a binding: %+v", group)
		}
	}

	// 升级后未能回填的 system 分组：不选账号也能保存其他字段并保持未绑定。
	if err := harness.database.Exec(`INSERT INTO plan_groups (key, name, p115_playback_mode) VALUES ('BIND_LEGACY', 'legacy', 'system')`).Error; err != nil {
		t.Fatalf("insert unbound system plan group: %v", err)
	}
	legacy := harness.performAdminRequest(http.MethodPut, "/api/v1/admin/plan-groups/BIND_LEGACY",
		[]byte(`{"name":"legacy 改名","p115PlaybackMode":"system","p115PlaybackAccountId":""}`))
	assertIntegrationHTTPStatus(t, legacy.Code, http.StatusOK, legacy.Body.String())
	var legacyGroup models.PlanGroup
	if err := harness.database.Where("key = ?", "BIND_LEGACY").First(&legacyGroup).Error; err != nil {
		t.Fatalf("load legacy plan group: %v", err)
	}
	if legacyGroup.Name != "legacy 改名" || legacyGroup.P115PlaybackAccountID != nil {
		t.Fatalf("legacy unbound plan group = %+v", legacyGroup)
	}

	// 切回个人账号后绑定清空。
	cleared := harness.performAdminRequest(http.MethodPut, "/api/v1/admin/plan-groups/BIND_A",
		[]byte(`{"p115PlaybackMode":"personal","p115PlaybackAccountId":"`+accountB.ID+`"}`))
	assertIntegrationHTTPStatus(t, cleared.Code, http.StatusOK, cleared.Body.String())
	var stored models.PlanGroup
	if err := harness.database.Where("key = ?", "BIND_A").First(&stored).Error; err != nil {
		t.Fatalf("load plan group: %v", err)
	}
	if stored.P115PlaybackMode != models.P115PlaybackModePersonal || stored.P115PlaybackAccountID != nil {
		t.Fatalf("personal plan group kept binding: %+v", stored)
	}
}

func TestIntegrationP115AdminPlaybackAccountsMigrationBackfillsAndRelaxesPlaybackUniqueness(t *testing.T) {
	harness := newIntegrationHarnessWithP115Validator(t, &integrationFakeP115Validator{t: t})
	database := harness.database
	migration, err := os.ReadFile(filepath.Join(integrationMigrationsDir(t), "20261213_01_p115_admin_playback_accounts.sql"))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	runMigration := func() {
		t.Helper()
		for attempt := 0; attempt < 2; attempt++ {
			if err := database.Exec(string(migration)).Error; err != nil {
				t.Fatalf("execute migration attempt %d: %v", attempt+1, err)
			}
		}
	}
	binding := func(key string) *string {
		t.Helper()
		var group models.PlanGroup
		if err := database.Where("key = ?", key).First(&group).Error; err != nil {
			t.Fatalf("load plan group %s: %v", key, err)
		}
		return group.P115PlaybackAccountID
	}

	// 还原升级前的结构：没有绑定列，管理员每个角色只能启用一个账号。
	for _, statement := range []string{
		`ALTER TABLE plan_groups DROP COLUMN p115_playback_account_id`,
		`DROP INDEX uq_p115_accounts_enabled_shared_source`,
		`CREATE UNIQUE INDEX uq_p115_accounts_enabled_shared_role ON p115_accounts (role)
			WHERE enabled = true AND owner_user_id IS NULL AND status <> 'revoked'`,
		`INSERT INTO plan_groups (key, name, p115_playback_mode) VALUES ('MIG_SYSTEM', 'system', 'system'), ('MIG_PERSONAL', 'personal', 'personal')`,
	} {
		if err := database.Exec(statement).Error; err != nil {
			t.Fatalf("restore legacy schema: %v", err)
		}
	}

	// 没有已启用的管理员播放账号时保持未绑定。
	runMigration()
	if got := binding("MIG_SYSTEM"); got != nil {
		t.Fatalf("system plan group bound without an enabled account: %s", *got)
	}

	// 存在唯一启用的管理员播放账号时只回填 system 分组。
	only := seedIntegrationAdminPlaybackAccount(t, harness, "p115_mig_only", "911", true)
	runMigration()
	if got := binding("MIG_SYSTEM"); got == nil || *got != only.ID {
		t.Fatalf("system plan group backfill = %v, want %s", got, only.ID)
	}
	if got := binding("MIG_PERSONAL"); got != nil {
		t.Fatalf("personal plan group was backfilled: %s", *got)
	}

	// 升级后可启用第二个播放账号；此时重复执行不再给未绑定分组猜一个账号。
	seedIntegrationAdminPlaybackAccount(t, harness, "p115_mig_second", "912", true)
	if err := database.Exec(`INSERT INTO plan_groups (key, name, p115_playback_mode) VALUES ('MIG_LATER', 'later', 'system')`).Error; err != nil {
		t.Fatalf("insert later system plan group: %v", err)
	}
	runMigration()
	if got := binding("MIG_LATER"); got != nil {
		t.Fatalf("ambiguous backfill picked %s", *got)
	}
	if got := binding("MIG_SYSTEM"); got == nil || *got != only.ID {
		t.Fatalf("existing binding changed by re-run: %v", got)
	}

	var indexes []string
	if err := database.Raw(`SELECT indexname FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'p115_accounts'`).Scan(&indexes).Error; err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	joined := strings.Join(indexes, ",")
	if strings.Contains(joined, "uq_p115_accounts_enabled_shared_role") || !strings.Contains(joined, "uq_p115_accounts_enabled_shared_source") {
		t.Fatalf("unexpected p115_accounts indexes: %s", joined)
	}

	// 约束：personal 分组不能带绑定；绑定必须指向存在的账号；被绑定的账号不能被物理删除。
	if err := database.Exec(`UPDATE plan_groups SET p115_playback_account_id = ? WHERE key = 'MIG_PERSONAL'`, only.ID).Error; err == nil {
		t.Fatal("personal plan group accepted a playback account binding")
	}
	if err := database.Exec(`UPDATE plan_groups SET p115_playback_account_id = 'p115_missing' WHERE key = 'MIG_LATER'`).Error; err == nil {
		t.Fatal("binding to a missing account was accepted")
	}
	if err := database.Exec(`DELETE FROM p115_accounts WHERE id = ?`, only.ID).Error; err == nil {
		t.Fatal("bound playback account was deleted")
	}

	// 源账号仍只能启用一个。
	embyPrefix, sourceRoot := "/Media", "0"
	for index, id := range []string{"p115_mig_source_a", "p115_mig_source_b"} {
		source := integrationP115Account(id, models.P115AccountRoleSource, "cipher-"+id, []string{"921", "922"}[index])
		source.EmbyPathPrefix = &embyPrefix
		source.SourceRootID = &sourceRoot
		source.Status = models.P115AccountStatusActive
		source.Enabled = true
		err := database.Create(&source).Error
		if index == 0 && err != nil {
			t.Fatalf("first enabled source account rejected: %v", err)
		}
		if index == 1 && err == nil {
			t.Fatal("second enabled source account was accepted")
		}
	}
}
