package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
)

// 明确验证次数，防止重提确认时跳过候选凭证复核。
func validP115Results(id string, n int) []integrationP115ValidationOutcome {
	out := make([]integrationP115ValidationOutcome, n)
	for i := range out {
		out[i].identity.ProviderUserID = id
	}
	return out
}

// 换号确认前的响应只能包含脱敏身份，取消操作不能更改既有绑定。
func confirmedP115Change(t *testing.T, h *integrationHarness, token, path, cookie string) []byte {
	t.Helper()
	var before, after []models.P115Account
	if err := h.database.Order("id").Find(&before).Error; err != nil {
		t.Fatal(err)
	}
	response := h.performAuthenticatedRequest(http.MethodPut, path, []byte(`{"cookie":"`+cookie+`"}`), token)
	var change struct{ Code, Previous, Next, Confirmation string }
	if response.Code != http.StatusConflict || json.Unmarshal(response.Body.Bytes(), &change) != nil ||
		change.Code != "account_change_required" || !strings.HasPrefix(change.Previous, "****") ||
		!strings.HasPrefix(change.Next, "****") || change.Confirmation == "" || strings.Contains(response.Body.String(), cookie) {
		t.Fatalf("missing safe change confirmation: status=%d", response.Code)
	}
	if err := h.database.Order("id").Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 || len(after) != 1 || before[0].ConfigVersion != after[0].ConfigVersion || before[0].CookieCiphertext == nil ||
		after[0].CookieCiphertext == nil || *before[0].CookieCiphertext != *after[0].CookieCiphertext || before[0].Enabled != after[0].Enabled {
		t.Fatal("account changed before confirmation")
	}
	body, err := json.Marshal(map[string]string{"cookie": cookie, "confirmation": change.Confirmation})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// 失效只暂停使用，显式停用才撤销恢复意愿。凭证验证失败不能损坏已配置的账号。
func TestIntegrationP115ManualCredentialRecovery(t *testing.T) {
	const (
		path   = "/api/v1/user/p115-account"
		first  = "UID=441122_A1_1700000000; CID=first"
		second = "UID=441122_F1_1700000001; CID=second"
		third  = "UID=441122_F1_1700000002; CID=third"
		bad    = "UID=441122_F1_1700000003; CID=bad"
	)
	rejected := integrationP115ValidationOutcome{err: p115integration.ErrCredentialRejected}
	validator := &integrationFakeP115Validator{t: t, outcomes: map[string][]integrationP115ValidationOutcome{
		first:  append(validP115Results("441122", 1), rejected),
		second: append(validP115Results("441122", 1), rejected),
		third:  validP115Results("441122", 1),
		bad:    {rejected, rejected},
	}}
	h := newIntegrationHarnessWithP115Validator(t, validator)
	user := h.seedUser(t, models.User{Username: "manualowner", Email: "manualowner@example.org", IsOperator: true})
	token := integrationAdminToken(t, user)
	request := func(method, suffix, payload string, want int) []byte {
		t.Helper()
		res := h.performAuthenticatedRequest(method, path+suffix, []byte(payload), token)
		if res.Code != want || strings.Contains(res.Body.String(), "UID=") {
			t.Fatalf("%s %s got %d want %d or leaked credential", method, suffix, res.Code, want)
		}
		return res.Body.Bytes()
	}
	request("POST", "", `{"cookie":"`+bad+`"}`, 400)
	request("GET", "", "", 404)
	request("POST", "", `{"cookie":"`+first+`"}`, 201)
	request("PUT", "/directory", `{"targetParentPath":"/Playback"}`, 200)
	request("PUT", "/concurrency", `{"maxConcurrentStreams":3}`, 200)
	check := func(status models.P115AccountStatus, enabled, requested bool) models.P115Account {
		t.Helper()
		var row models.P115Account
		if err := h.database.Where("owner_user_id=?", user.ID).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.Status != status || row.Enabled != enabled || row.EnableRequested != requested || row.CookieCiphertext == nil ||
			row.TargetParentPath == nil || *row.TargetParentPath != "/Playback" || row.MaxConcurrentStreams == nil || *row.MaxConcurrentStreams != 3 {
			t.Fatalf("wrong binding state status=%s enabled=%v requested=%v", row.Status, row.Enabled, row.EnableRequested)
		}
		return row
	}
	before := check(models.P115AccountStatusActive, true, true)
	request("PUT", "/cookie", `{"cookie":"`+bad+`"}`, 400)
	after := check(models.P115AccountStatusActive, true, true)
	if *before.CookieCiphertext != *after.CookieCiphertext || before.ConfigVersion != after.ConfigVersion {
		t.Fatal("rejected candidate changed original account")
	}
	request("POST", "/validate", "", 200)
	check(models.P115AccountStatusExpired, false, true)
	request("PUT", "/cookie", `{"cookie":"`+second+`"}`, 200)
	check(models.P115AccountStatusActive, true, true)
	request("POST", "/validate", "", 200)
	request("PUT", "/enabled", `{"enabled":false}`, 200)
	check(models.P115AccountStatusExpired, false, false)
	request("PUT", "/cookie", `{"cookie":"`+third+`"}`, 200)
	check(models.P115AccountStatusActive, false, false)
}
