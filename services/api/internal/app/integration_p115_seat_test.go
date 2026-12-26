package app

import (
	"encoding/json"
	"strings"
	"testing"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
)

func TestIntegrationP115SeatLifecycle(t *testing.T) {
	const cookie = "UID=100_F1_1700000000; CID=seat-test"
	validator := &integrationFakeP115Validator{t: t, outcomes: map[string][]integrationP115ValidationOutcome{
		cookie: {{identity: p115integration.AccountIdentity{ProviderUserID: "100"}}},
	}}
	h := newIntegrationHarnessWithP115Validator(t, validator)
	seed := func(name string) string {
		return integrationAdminToken(t, h.seedUser(t, models.User{Username: name, Email: name + "@example.org"}))
	}
	owner := h.seedUser(t, models.User{Username: "seatowner", Email: "owner@example.org"})
	host := integrationAdminToken(t, owner)
	member := seed("seatmember")
	op := h.seedUser(t, models.User{Username: "seatoperator", Email: "op@example.org", IsOperator: true})
	operator := integrationAdminToken(t, op)
	const account = "/api/v1/user/p115-account"
	const team = "/api/v1/user/p115-seats/host"
	const seat = "/api/v1/user/p115-seat"
	const list = "/api/v1/admin/p115-seats"
	req := func(token, method, path, body string, status int) string {
		t.Helper()
		rec := h.performAuthenticatedRequest(method, path, []byte(body), token)
		if rec.Code != status {
			t.Fatalf("%s %s: got %d want %d", method, path, rec.Code, status)
		}
		return rec.Body.String()
	}
	req(member, "GET", list, "", 403)
	req(operator, "GET", list, "", 200)
	req(host, "PUT", team, `{}`, 400)
	req(host, "POST", account, `{"cookie":"`+cookie+`"}`, 201)
	req(host, "POST", account+"/validate", "", 200)
	req(host, "PUT", account+"/directory", `{"targetParentPath":"/Playback"}`, 200)
	req(host, "PUT", account+"/concurrency", `{"maxConcurrentStreams":2}`, 200)
	req(host, "PUT", account+"/enabled", `{"enabled":true}`, 200)
	req(host, "PUT", account+"/cleanup-capacity", `{"cleanupCapacityGb":200}`, 200)
	const enable = `{"sharingEnabled":true,"riskAcknowledged":true}`
	req(host, "PUT", team, enable, 403)
	groupPath := "/api/v1/admin/plan-groups/" + *owner.PlanGroup
	req(h.adminToken, "PUT", groupPath, `{"p115SeatHostEnabled":true}`, 200)
	req(host, "PUT", team, enable, 200)
	join := func() {
		t.Helper()
		var invite struct {
			InviteCode string `json:"inviteCode"`
		}
		if err := json.Unmarshal([]byte(req(host, "POST", team+"/invites", "", 200)), &invite); err != nil || invite.InviteCode == "" {
			t.Fatal("missing invitation")
		}
		req(member, "POST", seat+"/join", `{"inviteCode":"`+invite.InviteCode+`"}`, 200)
		if strings.Contains(req(operator, "GET", list, "", 200), invite.InviteCode) {
			t.Fatal("invitation exposed in list")
		}
	}
	join()
	// 分组开关只暂停共享，恢复后无需重新邀请。
	req(h.adminToken, "PUT", groupPath, `{"p115SeatHostEnabled":false}`, 200)
	req(host, "POST", team+"/invites", "", 403)
	var paused struct {
		Enabled   *bool `json:"hostEnabled"`
		Sharing   bool  `json:"sharingEnabled"`
		Available bool  `json:"serviceable"`
		Count     int   `json:"passengerCount"`
	}
	if err := json.Unmarshal([]byte(req(host, "GET", team, "", 200)), &paused); err != nil || paused.Enabled == nil || *paused.Enabled || !paused.Sharing || paused.Available || paused.Count != 1 {
		t.Fatal("disabled plan must retain membership and pause sharing")
	}
	if body := req(member, "GET", seat, "", 200); !strings.Contains(body, `"isPassenger":true`) || !strings.Contains(body, `"serviceable":false`) {
		t.Fatal("passenger not paused")
	}
	req(h.adminToken, "PUT", groupPath, `{"p115SeatHostEnabled":true}`, 200)
	if body := req(member, "GET", seat, "", 200); !strings.Contains(body, `"serviceable":true`) {
		t.Fatal("passenger did not recover")
	}
	req(host, "PUT", account+"/concurrency", `{"maxConcurrentStreams":1}`, 400)
	var id string
	active := func(want int64) {
		t.Helper()
		var n int64
		if err := h.database.Table("p115_seats").Where("host_user_id=? AND status='active'", owner.ID).Count(&n).Error; err != nil || n != want {
			t.Fatalf("active seats=%d err=%v", n, err)
		}
	}
	if err := h.database.Table("p115_seats").Select("id").Where("host_user_id=?", owner.ID).Scan(&id).Error; err != nil || id == "" {
		t.Fatal("missing active membership")
	}
	var summary struct {
		SeatID           string `json:"seatId"`
		SeatNumber       string `json:"seatNumber"`
		BusinessTimezone string `json:"businessTimezone"`
	}
	if err := json.Unmarshal([]byte(req(member, "GET", seat, "", 200)), &summary); err != nil || summary.SeatID != id || summary.BusinessTimezone == "" || len(summary.SeatNumber) != 6 || !strings.HasSuffix(id, summary.SeatNumber) {
		t.Fatal("member must be able to identify their own masked seat")
	}
	// 另一端的旧退车确认不能结束当前关系。
	req(member, "DELETE", seat+"?seatId=previous", "", 409)
	req(member, "DELETE", seat, "", 400)
	active(1)
	end := list + "/" + id + "/end"
	closeHost := list + "/hosts/" + owner.ID + "/close"
	req(operator, "POST", closeHost, "", 403)
	req(member, "POST", end, `{"reason":"not authorized"}`, 403)
	req(h.adminToken, "PUT", "/api/v1/admin/users/"+op.ID+"/operator", `{"isOperator":false}`, 200)
	req(operator, "POST", end, `{"reason":"stale session"}`, 403)
	req(h.adminToken, "PUT", "/api/v1/admin/users/"+op.ID+"/operator", `{"isOperator":true}`, 200)
	req(operator, "POST", end, `{"reason":" "}`, 400)
	active(1)
	req(operator, "POST", end, `{"reason":"车队纠纷"}`, 200)
	active(0)
	var entry models.AdminOperationLog
	if err := h.database.Where("action=? AND target_id=? AND result=?", "EndP115Seat", id, "success").Take(&entry).Error; err != nil || entry.Reason != "车队纠纷" || entry.OperatorID != op.ID {
		t.Fatalf("seat audit failed: %v", err)
	}
	join()
	// 另一端退出后重新加入，即使车主没变也不能重放原操作。
	seatID := func() string {
		t.Helper()
		var current struct {
			ID string `json:"seatId"`
		}
		if err := json.Unmarshal([]byte(req(member, "GET", seat, "", 200)), &current); err != nil || current.ID == "" {
			t.Fatal("missing current seat id")
		}
		return current.ID
	}
	oldSeat := seatID()
	req(member, "DELETE", seat+"?seatId="+oldSeat, "", 200)
	join()
	req(member, "DELETE", seat+"?seatId="+oldSeat, "", 409)
	active(1)
	// 管理列表和车主看到同一开启版本，解散后重开会生成新版本。
	version := func() string {
		t.Helper()
		var own struct {
			Version string `json:"sharingVersion"`
		}
		var page struct {
			Data []struct {
				Version string `json:"sharingVersion"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(req(host, "GET", team, "", 200)), &own); err != nil || own.Version == "" {
			t.Fatal("missing sharing version")
		}
		if err := json.Unmarshal([]byte(req(h.adminToken, "GET", list, "", 200)), &page); err != nil || len(page.Data) != 1 || page.Data[0].Version != own.Version {
			t.Fatal("inconsistent sharing version")
		}
		return own.Version
	}
	oldVersion := version()
	req(h.adminToken, "POST", closeHost, "", 400)
	req(host, "PUT", team, `{"sharingEnabled":false}`, 400)
	req(h.adminToken, "POST", closeHost, `{"sharingVersion":"`+oldVersion+`"}`, 200)
	active(0)
	req(host, "PUT", team, `{"sharingEnabled":true,"riskAcknowledged":true}`, 200)
	join()
	if version() == oldVersion {
		t.Fatal("reopened team reused old version")
	}
	req(h.adminToken, "POST", closeHost, `{"sharingVersion":"`+oldVersion+`"}`, 409)
	req(host, "PUT", team, `{"sharingEnabled":false,"sharingVersion":"`+oldVersion+`"}`, 409)
	active(1)
	req(host, "DELETE", account, "", 200)
	active(1)
	req(host, "GET", team, "", 200)
	req(h.adminToken, "DELETE", "/api/v1/admin/users/"+owner.ID, "", 200)
	active(0)
	var ended int64
	if err := h.database.Table("p115_seats").Where("status='ended'").Count(&ended).Error; err != nil || ended != 4 {
		t.Fatalf("ended seats=%d err=%v", ended, err)
	}
}
