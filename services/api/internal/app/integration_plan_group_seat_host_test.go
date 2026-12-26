package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/konghang/ember/backend/internal/models"
)

func TestIntegrationPlanGroupSeatHostPolicy(t *testing.T) {
	h := newIntegrationHarness(t)
	// 基线 SQL 在新增列之前已写入默认分组，升级时不应自动获得车主资格。
	var legacy models.PlanGroup
	if err := h.database.Where("is_default").First(&legacy).Error; err != nil || legacy.P115SeatHostEnabled {
		t.Fatalf("existing default group must not allow hosting, err=%v", err)
	}
	const groups = "/api/v1/admin/plan-groups"
	const target = groups + "/SEAT_POLICY"
	request := func(token, method, path, body string, want int) []byte {
		t.Helper()
		resp := h.performAuthenticatedRequest(method, path, []byte(body), token)
		if resp.Code != want {
			t.Fatalf("%s %s status=%d want=%d", method, path, resp.Code, want)
		}
		return resp.Body.Bytes()
	}
	type group struct {
		Key     string `json:"key"`
		Enabled *bool  `json:"p115SeatHostEnabled"`
	}
	check := func(body []byte, want bool) {
		t.Helper()
		var v group
		if err := json.Unmarshal(body, &v); err != nil || v.Enabled == nil || *v.Enabled != want {
			t.Fatalf("unexpected owner permission, want %v, err=%v", want, err)
		}
	}
	check(request(h.adminToken, "POST", groups, `{"key":"SEAT_POLICY","name":"Seat policy"}`, 200), false)
	check(request(h.adminToken, "POST", groups, `{"key":"SEAT_ON","name":"Seat on","p115SeatHostEnabled":true}`, 200), true)
	check(request(h.adminToken, "PUT", target, `{"p115SeatHostEnabled":true}`, 200), true)
	migration, err := os.ReadFile(filepath.Join(integrationMigrationsDir(t), "20261226_03_plan_group_p115_seat_host.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.database.Exec(string(migration)).Error; err != nil {
		t.Fatal(err)
	}
	member := integrationAdminToken(t, h.seedUser(t, models.User{Username: "seatmember", Email: "seatmember@example.org"}))
	op := h.seedUser(t, models.User{Username: "seatoperator", Email: "seatoperator@example.org", IsOperator: true})
	operator := integrationAdminToken(t, op)
	var list struct {
		Data []group `json:"data"`
	}
	if err := json.Unmarshal(request(operator, "GET", groups, "", 200), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range list.Data {
		if v.Key == "SEAT_POLICY" && v.Enabled != nil && *v.Enabled {
			found = true
		}
	}
	if !found {
		t.Fatal("operator cannot see enabled group after migration replay")
	}
	request(member, "GET", groups, "", 403)
	var generated struct {
		Data struct {
			APIKey string `json:"apiKey"`
		} `json:"data"`
	}
	if err := json.Unmarshal(request(h.adminToken, "POST", "/api/v1/admin/external-api-key", "", 200), &generated); err != nil || generated.Data.APIKey == "" {
		t.Fatal("could not create test key")
	}
	for _, token := range []string{member, operator, generated.Data.APIKey} {
		request(token, "POST", groups, `{"key":"BLOCKED","name":"Blocked","p115SeatHostEnabled":true}`, 403)
		request(token, "PUT", target, `{"p115SeatHostEnabled":false}`, 403)
	}
	request(h.adminToken, "PUT", "/api/v1/admin/users/"+op.ID+"/operator", `{"isOperator":false}`, 200)
	request(operator, "GET", groups, "", 403)
	check(request(generated.Data.APIKey, "PUT", target, `{"name":"Legacy client"}`, 200), true)
	check(request(h.adminToken, "PUT", target, `{"p115SeatHostEnabled":false}`, 200), false)
	check(request(h.adminToken, "PUT", target, `{"description":"Disabled"}`, 200), false)
	var denials int64
	if err := h.database.Model(&models.AdminOperationLog{}).Where("action = ? AND target_id = ? AND result = ?", "UpdatePlanGroup", "SEAT_POLICY", "denied").Count(&denials).Error; err != nil || denials != 3 {
		t.Fatalf("group update denials=%d err=%v", denials, err)
	}
}
