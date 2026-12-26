package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

// 同一 JWT 跨越任免与过期状态，核对真实路由、迁移、审计及受保护的会员资料。
func TestIntegrationOperatorGrantAndRevoke(t *testing.T) {
	h := newIntegrationHarness(t)
	past := time.Now().Add(-time.Hour)
	user := h.seedUser(t, models.User{Username: "agent", Email: "agent@example.org", ExpiresAt: &past})
	token := integrationAdminToken(t, user)
	const users = "/api/v1/admin/users"
	change := users + "/" + user.ID + "/operator"
	request := func(method, path, body, credential string, want int) string {
		t.Helper()
		r := h.performAuthenticatedRequest(method, path, []byte(body), credential)
		if r.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, r.Code, want)
		}
		return r.Body.String()
	}
	request("GET", users, "", token, 403)
	request("PUT", change, `{"isOperator":true}`, h.adminToken, 200)
	// 迁移重放不得清空已任命的运营身份或破坏历史记录。
	migration, err := os.ReadFile(filepath.Join(integrationMigrationsDir(t), "20261226_01_operator_permissions.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err = h.database.Exec(string(migration)).Error; err != nil {
		t.Fatal(err)
	}
	if result := h.database.Model(&models.User{}).Where("id = ?", h.adminUser.ID).UpdateColumn("is_operator", true); result.Error == nil {
		t.Fatal("database allowed invalid role combination")
	}
	profile := request("GET", "/api/v1/profile", "", token, 200)
	if !strings.Contains(profile, `"isOperator":true`) || !strings.Contains(profile, `"user.read"`) || !strings.Contains(profile, `"role":"user"`) {
		t.Fatal("profile missing operator permissions")
	}
	if strings.Contains(request("GET", users, "", token, 200), user.Email) {
		t.Fatal("unmasked user email")
	}
	member := h.seedUser(t, models.User{Username: "member", Email: "member@example.org"})
	toggle := users + "/" + member.ID + "/toggle"
	request("PUT", toggle, `{}`, token, 400)
	request("PUT", users+"/"+h.adminUser.ID+"/toggle", `{"reason":"测试保护"}`, token, 403)
	request("PUT", toggle, `{"reason":"测试停用"}`, h.adminToken, 200)
	if result := request("PUT", toggle, `{"reason":"复核恢复"}`, token, 200); !strings.Contains(result, `"isActive":true`) || strings.Contains(result, member.Email) {
		t.Fatal("operator restore did not return the masked active user")
	}
	request("GET", "/api/v1/admin/configs", "", token, 403)
	request("PUT", change, `{"isOperator":false}`, token, 403)
	request("PUT", change, `{"isOperator":false}`, h.adminToken, 200)
	request("GET", users, "", token, 403)
	request("GET", "/api/v1/profile", "", token, 200)
	var page struct {
		Total int                        `json:"total"`
		Data  []models.AdminOperationLog `json:"data"`
	}
	body := request("GET", "/api/v1/admin/operation-logs?action=SetOperator&result=success", "", h.adminToken, 200)
	if err := json.Unmarshal([]byte(body), &page); err != nil || page.Total != 2 || len(page.Data) != 2 || page.Data[0].TargetID != user.ID || !page.Data[0].BeforeData["value"] || page.Data[0].AfterData["value"] {
		t.Fatalf("unexpected audit records count=%d err=%v", page.Total, err)
	}
	var restored models.AdminOperationLog
	if err := h.database.Where("action = ? AND operator_id = ? AND result = ?", "ToggleUserStatus", user.ID, "success").Take(&restored).Error; err != nil || restored.OperatorRole != "operator" || restored.Reason != "复核恢复" || restored.BeforeData["value"] || !restored.AfterData["value"] {
		t.Fatalf("missing restore audit: %v", err)
	}
	var denied int64
	if err := h.database.Model(&models.AdminOperationLog{}).Where("result = ? AND operator_id = ?", "denied", user.ID).Count(&denied).Error; err != nil || denied != 5 {
		t.Fatalf("denials=%d err=%v", denied, err)
	}
}

func TestIntegrationOperatorPlaybackDenied(t *testing.T) {
	h := newIntegrationHarness(t)
	actor := h.seedUser(t, models.User{Username: "playbackagent", Email: "playbackagent@example.org", IsOperator: true})
	token := integrationAdminToken(t, actor)
	profile := h.performAuthenticatedRequest("GET", "/api/v1/profile", nil, token)
	if profile.Code != 200 || !strings.Contains(profile.Body.String(), "device.read") || strings.Contains(profile.Body.String(), "playback.sessions.read") || strings.Contains(profile.Body.String(), "playback.history.lookup") {
		t.Fatal("unexpected operator profile permissions")
	}
	for _, path := range []string{"sessions", "playback-history?username=member", "playback-profiles", "users/" + actor.ID + "/profile"} {
		r := h.performAuthenticatedRequest("GET", "/api/v1/admin/"+path, nil, token)
		if r.Code != 403 {
			t.Fatalf("%s status %d", path, r.Code)
		}
	}
}
