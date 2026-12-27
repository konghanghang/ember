package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/mediagap"
)

// 通过真实鉴权、PG 扫描锁与模拟 Emby 空库存验证单剧范围，禁止访问外部服务。
func TestIntegrationMediaGapScanScope(t *testing.T) {
	h := newIntegrationHarness(t)
	actor := h.seedUser(t, models.User{Username: "scanop", Email: "scanop@example.org", IsOperator: true})
	token := integrationAdminToken(t, actor)
	member := integrationAdminToken(t, h.seedUser(t, models.User{Username: "scanmember", Email: "scanmember@example.org"}))
	const path = "/api/v1/admin/media-gaps/scan"
	post := func(auth, body string, want int) {
		t.Helper()
		r := h.performAuthenticatedRequest("POST", path, []byte(body), auth)
		if r.Code != want {
			t.Fatalf("scan %q: got %d want %d", body, r.Code, want)
		}
	}
	const single = `{"tmdbId":" 00123 ","force":true}`
	post(member, single, 403)
	for _, body := range []string{"", `{}`, `{"force":true}`, `{"tmdbId":"123","stockOnly":true}`} {
		post(token, body, 403)
	}
	for _, body := range []string{`{"tmdbId":" "}`, `{"tmdbId":null}`, `{"tmdbId":"0"}`, `{"tmdbId":"-1"}`, `{"tmdbId":"1,2"}`, `{"tmdbId":["1","2"]}`, `{"tmdbId":"9223372036854775808"}`} {
		post(token, body, 400)
		post(h.adminToken, body, 400)
	}
	var count int64
	if err := h.database.Model(&models.MediaGapScan{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("非法请求启动扫描")
	}
	profile := h.performAuthenticatedRequest("GET", "/api/v1/profile", nil, token)
	if !strings.Contains(profile.Body.String(), `"mediaGap.scanSeries"`) {
		t.Fatal("缺失运营单剧权限")
	}
	emby := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/emby/Items" || r.URL.Query().Get("AnyProviderIdEquals") != "Tmdb.123" {
			t.Error("扫描范围错误")
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"Items":[],"TotalRecordCount":0}`))
	}))
	defer emby.Close()
	h.setSetting(t, "EMBY_URL", emby.URL)
	h.setSetting(t, "EMBY_API_KEY", "integration-emby-key")
	h.setSetting(t, "TMDB_API_KEY", "integration-tmdb-key")
	defer h.setSetting(t, "TMDB_API_KEY", "")
	defer h.setSetting(t, "EMBY_API_KEY", "")
	defer h.setSetting(t, "EMBY_URL", "")
	// 模拟其他副本占有同一把扫描锁，本进程尚无 running 状态。
	func() {
		recorder := mediagap.NewMediaGapScanRecorder()
		holder, id, err := recorder.AcquireAndRecord(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer recorder.FinishAndReleaseHolder(t.Context(), holder, id, models.MediaGapScanStatusSuccess, "")
		r := h.performAuthenticatedRequest("POST", path, []byte(single), token)
		if r.Code != 409 || !strings.Contains(r.Body.String(), `"error":"已有缺集扫描`) {
			t.Errorf("争锁未返回明确的 409，status=%d", r.Code)
		}
	}()
	post(token, single, 202)
	for deadline := time.Now().Add(5 * time.Second); ; {
		w := h.performAuthenticatedRequest("GET", path+"-status", nil, token)
		var status struct {
			Data struct {
				Running, SeriesNotFound bool
				Status, Scope, Message  string
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil {
			t.Fatal("读取扫描状态失败")
		}
		if !status.Data.Running {
			if !status.Data.SeriesNotFound || status.Data.Scope != "series" || status.Data.Status != "succeeded" || !strings.Contains(status.Data.Message, "未找到") {
				t.Fatalf("空库存提示错误 %+v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("扫描未完成")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for action, result := range map[string]string{"ScanMediaGaps": "accepted", "MediaGapScanResult": "success"} {
		if err := h.database.Model(&models.AdminOperationLog{}).Where("operator_id=? AND action=? AND result=? AND target_id=?", actor.ID, action, result, "123").Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("审计 %s count=%d err=%v", action, count, err)
		}
	}

	if err := h.database.Model(&actor).Update("is_operator", false).Error; err != nil {
		t.Fatal(err)
	}
	post(token, single, 403)
	if err := h.database.Model(&models.MediaGapScan{}).Count(&count).Error; err != nil || count != 2 {
		t.Fatal("撤权后启动了新任务")
	}
}
