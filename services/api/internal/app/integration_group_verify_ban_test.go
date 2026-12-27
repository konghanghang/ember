package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/telegram"
)

// 通过真实内部路由和模拟 Bot 验证封禁与放行竞争、审计和失败回滚。
func TestIntegrationGroupVerifyBan(t *testing.T) {
	t.Setenv("INTERNAL_API_SECRET", strings.Repeat("s", 32))
	if err := common.InitInternalAPISecret(); err != nil {
		t.Fatal(err)
	}
	h := newIntegrationHarness(t)
	var calls atomic.Int32
	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/group-verify/expire" {
			w.Write([]byte(`{"ok":true,"alreadyBanned":true}`))
			return
		}
		var data struct {
			ChatID int64 `json:"chatId"`
			UserID int64 `json:"telegramUserId"`
		}
		if r.Method != "POST" || r.URL.Path != "/internal/group-verify/ban" || r.Header.Get("X-Internal-Secret") != common.InternalAPISecret() || json.NewDecoder(r.Body).Decode(&data) != nil || data.ChatID != -100 || data.UserID != 300 {
			t.Error("错误的封禁回调")
			w.WriteHeader(400)
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(502)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer bot.Close()
	h.setSetting(t, "BOT_NOTIFY_URL", bot.URL)
	defer h.setSetting(t, "BOT_NOTIFY_URL", "")
	// Bot 通知地址在构造时加载。
	handlers, err := newAppHandlers()
	if err != nil {
		t.Fatal(err)
	}
	defer handlers.closer.Close()
	router := gin.New()
	registerInternalRoutes(router.Group("/api/v1"), handlers)
	post := func(path, body string) int {
		req := httptest.NewRequest("POST", "/api/v1/internal/telegram/group-verify/"+path, strings.NewReader(body))
		req.Header.Set("X-Internal-Secret", common.InternalAPISecret())
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	actor, prompt := int64(200), int64(32)
	op := h.seedUser(t, models.User{Username: "moderator", Email: "moderator@example.org", IsOperator: true, TelegramID: &actor})
	v := models.TelegramGroupVerification{ID: "v1", ChatID: -100, TelegramUserID: 300, PromptMessageID: &prompt, Status: "pending", TokenHash: "fake", ExpiresAt: time.Now().Add(time.Minute)}
	if err := h.database.Create(&v).Error; err != nil {
		t.Fatal(err)
	}
	const ban = `{"verificationId":"v1","chatId":-100,"promptMessageId":32,"adminTelegramId":200,"operatorOnly":true,"operatorName":"Mod"}`
	const approve = `{"id":"v1","chatId":-100,"promptMessageId":32,"adminTelegramId":200,"resolvedByTelegramId":200,"operatorOnly":true,"status":"manual_passed"}`
	check := func(path, body string, want int) {
		t.Helper()
		if code := post(path, body); code != want {
			t.Fatalf("%s got %d want %d", path, code, want)
		}
	}
	check("ban", strings.Replace(ban, "32", "33", 1), 409)
	check("resolve", strings.Replace(approve, "-100", "-101", 1), 409)
	check("ban", strings.Replace(ban, "200", "201", 1), 403)
	if err := h.database.Model(&v).Update("telegram_user_id", actor).Error; err != nil {
		t.Fatal(err)
	}
	check("ban", ban, 403)
	protected := int64(301)
	h.seedUser(t, models.User{Username: "protected", Email: "protected@example.org", IsOperator: true, TelegramID: &protected})
	if err := h.database.Model(&v).Update("telegram_user_id", protected).Error; err != nil {
		t.Fatal(err)
	}
	check("ban", ban, 403)
	if err := h.database.Model(&v).Update("telegram_user_id", 300).Error; err != nil {
		t.Fatal(err)
	}
	check("ban", ban, 502)
	var count int64
	if err := h.database.Model(&models.TelegramGroupBan{}).Count(&count).Error; err != nil || count != 0 || calls.Load() != 1 {
		t.Fatal("回调失败后不能留有封禁或自动重试")
	}
	done := make(chan int, 2)
	for range 2 {
		go func() { done <- post("ban", ban) }()
	}
	a, b := <-done, <-done
	if !((a == 200 && b == 409) || (a == 409 && b == 200)) || calls.Load() != 2 {
		t.Fatalf("重复执行 %d/%d calls=%d", a, b, calls.Load())
	}
	check("resolve", approve, 409)
	var saved models.TelegramGroupVerification
	var entry models.TelegramGroupBan
	if err := h.database.First(&saved, "id = ?", v.ID).Error; err != nil || saved.Status != "manual_banned" || saved.ResolvedByTelegramID == nil || *saved.ResolvedByTelegramID != actor {
		t.Fatalf("验证终态不正确 %v", err)
	}
	if err := h.database.First(&entry).Error; err != nil || entry.Source != "verify_manual" || entry.Status != "active" || entry.ExpiresAt != nil || entry.OperatorName != "Mod" || entry.TelegramUserID != 300 {
		t.Fatalf("封禁名单不正确 %v", err)
	}
	if err := h.database.Model(&models.AdminOperationLog{}).Where("operator_id=? AND source=? AND result=?", op.ID, "bot", "success").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("成功审计数 %d err=%v", count, err)
	}

	// 过期未扫描、已放行及网页已通过的验证单不得触发外部封禁。
	for _, state := range []string{"expired", "approved", "passed"} {
		v.ID, v.TokenHash, v.Status, v.ExpiresAt = state, state, "pending", time.Now().Add(time.Minute)
		if state == "expired" {
			v.ExpiresAt = time.Now().Add(-time.Second)
		}
		if state == "passed" {
			v.Status = "passed"
		}
		if err := h.database.Create(&v).Error; err != nil {
			t.Fatal(err)
		}
		if state == "approved" {
			check("resolve", strings.Replace(approve, "v1", state, 1), 200)
		}
		check("ban", strings.Replace(ban, "v1", state, 1), 409)
	}
	if calls.Load() != 2 {
		t.Fatal("失效按钮触发了封禁")
	}

	// Telegram 已封禁的成员不能被超时任务改写为系统限时封禁。
	h.setSetting(t, "telegram_group_verify_timeout_action", "ban")
	defer h.setSetting(t, "telegram_group_verify_timeout_action", "")
	if n, err := telegram.NewGroupModerationService().ProcessExpiredGroupVerifications(t.Context()); err != nil || n != 1 {
		t.Fatalf("超时处理 count=%d err=%v", n, err)
	}
	var after models.TelegramGroupBan
	if err := h.database.First(&after, "id = ?", entry.ID).Error; err != nil || after.OperatorName != "Mod" || after.ExpiresAt != nil {
		t.Fatal("超时任务覆盖了已有永久封禁")
	}
}
