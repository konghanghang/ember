package app

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	accounts "github.com/konghang/ember/backend/internal/services/p115account"
)

type simulatedScan struct{ cookie string }

func (s *simulatedScan) Start(_ context.Context, device string) (p115.QRChallenge, error) {
	return p115.QRChallenge{Device: device, UID: "mock-challenge", Sign: "mock-sign", PNG: []byte("mock-image")}, nil
}
func (s *simulatedScan) Poll(context.Context, p115.QRChallenge) (string, error) {
	return "confirmed", nil
}
func (s *simulatedScan) Finish(context.Context, p115.QRChallenge) (string, error) {
	return s.cookie, nil
}

// 只替换 115 网络边界，实际走 JWT、扫码 Redis 状态、密文验证和 PostgreSQL 提交。
func TestIntegrationP115QRBinding(t *testing.T) {
	const first = "UID=100001_A1_1700000000; CID=mock-first"
	const second = "UID=200002_A1_1700000001; CID=mock-second"
	v := &integrationFakeP115Validator{t: t, outcomes: map[string][]integrationP115ValidationOutcome{
		first: validP115Results("100001", 3), second: validP115Results("200002", 3),
	}}
	h := newIntegrationHarnessWithP115Validator(t, v)
	redis := miniredis.RunT(t)
	scan := &simulatedScan{cookie: first}
	key := os.Getenv("CONFIG_ENCRYPTION_KEY")
	svc, err := accounts.NewService(h.database, key, v)
	if err != nil {
		t.Fatal(err)
	}
	qr := accounts.NewQRBinding(svc, "redis://"+redis.Addr(), key, scan)
	t.Cleanup(func() { qr.Close() })
	h.qr.Service = qr
	member := h.seedUser(t, models.User{Username: "qrmember", Email: "qrmember@example.org"})
	token := integrationAdminToken(t, member)
	const root = "/api/v1/user/p115-account"
	call := func(verb, path, body string, want int) accounts.QRResult {
		t.Helper()
		r := h.performAuthenticatedRequest(verb, root+path, []byte(body), token)
		if r.Code != want {
			t.Fatalf("%s status %d want %d", path, r.Code, want)
		}
		var result accounts.QRResult
		if strings.HasPrefix(path, "/qr/") {
			if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{"UID=", "mock-challenge", "mock-sign", "mock-first", "mock-second", "100001", "200002"} {
				if strings.Contains(r.Body.String(), secret) {
					t.Fatal("sensitive QR response")
				}
			}
		}
		redis.FastForward(3 * time.Second)
		return result
	}
	start := func(id string) string {
		t.Helper()
		r := call("POST", "/qr/start", `{"device":"web","accountId":"`+id+`"}`, 200)
		if r.SessionID == "" || len(r.PNG) == 0 {
			t.Fatal("missing image")
		}
		return r.SessionID
	}
	step := func(id, action string) accounts.QRResult {
		t.Helper()
		return call("POST", "/qr/step", `{"sessionId":"`+id+`","action":"`+action+`"}`, 200)
	}
	get := func() models.P115Account {
		t.Helper()
		var a models.P115Account
		if err := h.database.Where("owner_user_id=?", member.ID).Take(&a).Error; err != nil {
			t.Fatal(err)
		}
		return a
	}
	// 二维码创建时尚无账号，中间完成手动绑定再解绑也不能让旧二维码重新绑定。
	stale := start("")
	call("POST", "", `{"cookie":"`+first+`"}`, 201)
	call("DELETE", "", "", 200)
	call("POST", "/qr/step", `{"sessionId":"`+stale+`","action":"poll"}`, 410)
	for _, admin := range []bool{false, true} {
		path, auth := root+"/qr/devices", token
		if admin {
			path, auth = "/api/v1/admin/p115-accounts/qr/devices", h.adminToken
		}
		res := h.performAuthenticatedRequest("GET", path, nil, auth)
		var list struct {
			DefaultDevice string
			Data          []struct{ Value, Label string }
		}
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &list) != nil || list.DefaultDevice != "web" || len(list.Data) != 10 {
			t.Fatalf("missing device options, HTTP %d", res.Code)
		}
		seen := map[string]bool{}
		for _, item := range list.Data {
			if item.Label == "" || seen[item.Value] {
				t.Fatal("invalid device option")
			}
			seen[item.Value] = true
		}
		if !seen["ios"] || !seen["ipad"] || !seen[list.DefaultDevice] {
			t.Fatal("expected phone, tablet and default")
		}
	}
	done := step(start(""), "poll")
	if done.Status != "completed" || done.AccountID == "" {
		t.Fatal("missing new account")
	}
	call("PUT", "/directory", `{"targetParentPath":"/media"}`, 200)
	call("PUT", "/concurrency", `{"maxConcurrentStreams":3}`, 200)
	before := get()
	if !before.Enabled || before.ProviderUserID == nil || *before.ProviderUserID != "100001" {
		t.Fatal("first activation failed")
	}
	scan.cookie = second
	id := start(done.AccountID)
	if step(id, "poll").Status != "confirm_change" || step(id, "cancel").Status != "cancelled" || get().ConfigVersion != before.ConfigVersion {
		t.Fatal("cancel changed binding")
	}
	id = start(done.AccountID)
	if step(id, "poll").Status != "confirm_change" || step(id, "confirm").Status != "completed" {
		t.Fatal("change not confirmed")
	}
	after := get()
	if !after.Enabled || after.ProviderUserID == nil || *after.ProviderUserID != "200002" || after.MaxConcurrentStreams == nil || *after.MaxConcurrentStreams != 3 || after.TargetParentPath == nil || *after.TargetParentPath != "/media" || after.TargetParentID == nil {
		t.Fatal("changed identity or configuration incorrect")
	}
	if step(id, "confirm").Status != "completed" || get().ConfigVersion != after.ConfigVersion {
		t.Fatal("replayed write")
	}
}

// 同一套真实路由校验两个系统角色。完成或失败后的回查不能增加写审计。
func TestIntegrationP115AdminQRReplay(t *testing.T) {
	const source = "UID=310001_A1_1700000000; CID=mock-source"
	const shared = "UID=310002_A1_1700000001; CID=mock-play"
	const invalid = "UID=310003_A1_1700000002; CID=mock-bad"
	v := &integrationFakeP115Validator{t: t, outcomes: map[string][]integrationP115ValidationOutcome{
		source: validP115Results("310001", 1), shared: validP115Results("310002", 1), invalid: {{err: p115.ErrCredentialRejected}},
	}}
	h := newIntegrationHarnessWithP115Validator(t, v)
	redis := miniredis.RunT(t)
	scan := &simulatedScan{}
	key := os.Getenv("CONFIG_ENCRYPTION_KEY")
	svc, err := accounts.NewService(h.database, key, v)
	if err != nil {
		t.Fatal(err)
	}
	qr := accounts.NewQRBinding(svc, "redis://"+redis.Addr(), key, scan)
	t.Cleanup(func() { qr.Close() })
	h.qr.Service = qr
	call := func(path, body string, want int) accounts.QRResult {
		t.Helper()
		r := h.performAdminRequest("POST", "/api/v1/admin/p115-accounts/qr/"+path, []byte(body))
		var result accounts.QRResult
		if r.Code != want || json.Unmarshal(r.Body.Bytes(), &result) != nil {
			t.Fatalf("%s got %d want %d", path, r.Code, want)
		}
		redis.FastForward(3 * time.Second)
		return result
	}
	for _, tc := range []struct {
		role, cookie string
		want         int
	}{
		{"source", source, 200}, {"playback", shared, 200}, {"playback", invalid, 400},
	} {
		scan.cookie = tc.cookie
		body := `{"role":"` + tc.role + `","alias":"test","device":"web","userAgent":"test"`
		if tc.role == "source" {
			body += `,"embyPathPrefix":"/mnt/demo","sourceRootId":"0"`
		}
		start := call("start", body+"}", 200)
		poll := `{"sessionId":"` + start.SessionID + `","action":"poll"}`
		result := call("step", poll, tc.want)
		replay := call("step", poll, 200)
		if tc.want != 200 {
			if replay.Status != "failed" {
				t.Fatal("failed operation not terminal")
			}
			continue
		}
		var a models.P115Account
		if replay.Status != "completed" || replay.AccountID != result.AccountID || h.database.Where("id=?", result.AccountID).Take(&a).Error != nil ||
			a.OwnerUserID != nil || string(a.Role) != tc.role || a.Enabled != (tc.role == "source") {
			t.Fatal("wrong admin account state")
		}
	}
	for result, want := range map[string]int64{"success": 2, "failed": 1} {
		var count int64
		if err = h.database.Model(&models.AdminOperationLog{}).Where("action=? AND result=?", "StepP115QR", result).Count(&count).Error; err != nil || count != want {
			t.Fatalf("%s audit count %d want %d", result, count, want)
		}
	}
}
