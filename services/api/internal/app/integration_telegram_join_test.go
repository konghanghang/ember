package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/common"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/auth"
	tg "github.com/konghang/ember/backend/internal/services/telegram"
)

type joinDependencies struct {
	tg.GroupModerationNotifier
	key                 map[string]string
	approvals, declines atomic.Int32
	onApprove           func() error
}

func (f *joinDependencies) GetString(k string) string                                    { return f.key[k] }
func (f *joinDependencies) IsTelegramMiniAppReady() bool                                 { return f.key["mini"] == "true" }
func (*joinDependencies) GetTelegramGroupVerifyTimeoutSeconds() int                      { return 120 }
func (*joinDependencies) GetTelegramGroupVerifyTimeoutAction() string                    { return "kick" }
func (*joinDependencies) GetTelegramGroupVerifyBanSeconds() int                          { return 0 }
func (*joinDependencies) VerifyLogin(context.Context, auth.TurnstileVerifyPayload) error { return nil }
func (f *joinDependencies) NotifyGroupJoinRequest(_ context.Context, chat, user int64, id, action string) error {
	if chat != -100 || user <= 0 || id == "" {
		return errors.New("invalid join request")
	}
	switch action {
	case "approve":
		f.approvals.Add(1)
		if f.onApprove != nil {
			return f.onApprove()
		}
	case "decline":
		f.declines.Add(1)
	default:
		return errors.New("unknown action")
	}
	return nil
}

// 仅签发本地测试账号的 Mini App 载荷，走实际验签和本人身份检查。
func joinTestInitData(now time.Time, user int64) string {
	body := fmt.Sprintf(`{"id":%d,"first_name":"Test"}`, user)
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte("fixture-bot"))
	signature := hmac.New(sha256.New, secret.Sum(nil))
	fmt.Fprintf(signature, "auth_date=%d\nuser=%s", now.Unix(), body)
	return fmt.Sprintf("auth_date=%d&user=%s&hash=%x", now.Unix(), url.QueryEscape(body), signature.Sum(nil))
}

func TestIntegrationTelegramJoinRequest(t *testing.T) {
	h := newIntegrationHarness(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	f := &joinDependencies{key: map[string]string{"telegram_group_verify_enabled": "true", "TELEGRAM_GROUP_CHAT_ID": "-100", "telegram_group_verify_skip_premium": "true"}}
	service := func() *tg.GroupModerationService {
		return tg.NewGroupModerationServiceWithDeps(h.database, f, f, f, func() time.Time { return now })
	}
	s := service()
	create := func(user, event int64, premium bool) *tg.JoinRequestResult {
		t.Helper()
		r, err := s.CreateJoinRequest(ctx, tg.CreateJoinRequestInput{ChatID: -100, TelegramUserID: user, UpdateID: event, RequestedAt: now.Unix(), IsPremium: premium})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	deliver := func(r *tg.JoinRequestResult, user int64, ok bool) {
		t.Helper()
		if _, err := s.DeliverJoinRequest(ctx, tg.JoinDeliveryInput{ID: r.ID, TelegramUserID: user, Delivered: &ok, PrivateMessageID: 99}); err != nil {
			t.Fatal(err)
		}
	}
	submission := tg.SubmitGroupVerificationRequest{TurnstileToken: "fixture"}
	old, err := s.CreateGroupVerification(tg.CreateGroupVerificationRequest{ChatID: -100, TelegramUserID: 1})
	if err != nil {
		t.Fatal(err)
	}
	// 同秒内先处理的直接入群不能被迟到的旧申请撤销。
	direct, err := s.CreateGroupVerification(tg.CreateGroupVerificationRequest{ChatID: -100, TelegramUserID: 22, EventAt: now.Unix(), UpdateID: 89})
	if err != nil {
		t.Fatal(err)
	}
	if r := create(22, 88, false); !r.Duplicate {
		t.Error("迟到的旧申请不应投递")
	}
	if info, err := s.GetPublicVerification(direct.Token); err != nil || info.Status != "pending" {
		t.Fatal("旧申请误清理较新的群内验证单")
	}
	if _, err := s.ResolveGroupVerification(ctx, tg.ResolveGroupVerificationRequest{ID: direct.ID, Status: "left"}); err != nil {
		t.Fatal(err)
	}
	first := create(1, 10, false)
	if first.Status != "join_delivering" || first.Token == "" {
		t.Fatal("普通申请未进入投递阶段")
	}
	if previous, err := s.GetPublicVerification(old.Token); err != nil || previous.Status != "left" {
		t.Fatal("未清理先前直接入群验证")
	}
	dup := create(1, 10, false)
	if !dup.Duplicate || dup.Token != "" {
		t.Fatal("重复更新再次投递")
	}
	deliver(first, 1, true)
	newer := create(1, 11, false)
	deliver(newer, 1, true)
	if _, err := s.SubmitPublicVerification(ctx, first.Token, submission); !errors.Is(err, tg.ErrGroupVerificationCompleted) {
		t.Fatalf("旧令牌 %v", err)
	}
	if _, err := s.ResolveGroupVerification(ctx, tg.ResolveGroupVerificationRequest{ID: newer.ID, Status: "manual_passed"}); err == nil {
		t.Fatal("群内放行误用申请单")
	}
	if _, err := s.LookupVerificationByToken(newer.Token); !errors.Is(err, tg.ErrGroupVerificationNotFound) {
		t.Error("旧版私聊入口可读取申请单")
	}
	if err := s.AttachVerificationMessage(newer.ID, 34); err == nil {
		t.Fatal("群消息关联到申请单")
	}
	if err := s.BanGroupVerification(ctx, tg.BanGroupVerificationRequest{VerificationID: newer.ID, ChatID: -100, PromptMessageID: 34}, 7); err == nil {
		t.Fatal("群内封禁误用申请单")
	}
	if n, err := s.ProcessExpiredGroupVerifications(ctx); err != nil || n != 0 {
		t.Fatal("直接入群超时任务处理了申请")
	}
	info, err := s.GetPublicVerification(newer.Token)
	if err != nil || info.Source != "join_request" || info.Status != "join_pending" {
		t.Fatal("验证页来源或状态错误")
	}
	if err := h.database.Model(&models.TelegramGroupVerification{}).Where("id = ?", newer.ID).Update("expires_at", now.Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	s = service()
	if _, err := s.ProcessExpiredJoinRequests(ctx); err != nil || f.declines.Load() != 1 {
		t.Fatalf("重启后拒绝到期申请 %v", err)
	}
	undelivered := create(2, 20, false)
	deliver(undelivered, 2, false)
	now = now.Add(3 * time.Minute)
	if _, err := s.ProcessExpiredJoinRequests(ctx); err != nil || f.declines.Load() != 1 {
		t.Fatal("未送达不应自动拒绝")
	}

	member := func(user, update int64, joined, approved bool) *tg.JoinRequestResult {
		t.Helper()
		event, err := s.ObserveJoinMember(ctx, tg.JoinMemberInput{ChatID: -100, TelegramUserID: user, UpdateID: update, EventAt: now.Unix(), Joined: &joined, ViaJoinRequest: approved, ActorTelegramID: 555})
		if err != nil {
			t.Fatal(err)
		}
		return event
	}
	ordinary := create(3, 30, false)
	deliver(ordinary, 3, true)
	if status, err := s.SubmitPublicVerification(ctx, ordinary.Token, submission); err != nil || status != "join_confirm" || f.approvals.Load() != 0 {
		t.Fatalf("网页不应代替本人确认 %s %v", status, err)
	}
	confirm := tg.JoinConfirmInput{ID: ordinary.ID, TelegramUserID: 4, PrivateMessageID: 99}
	if _, err := s.ConfirmJoinRequest(ctx, confirm); !errors.Is(err, tg.ErrGroupVerificationUserMismatch) {
		t.Fatal("其他账号确认成功")
	}
	confirm.TelegramUserID = 3
	f.onApprove = func() error {
		event := member(3, 31, true, true)
		if !event.SkipVerification || !event.Welcome {
			t.Error("抢先到达的成员事件未正确消费")
		}
		return nil
	}
	r, err := s.ConfirmJoinRequest(ctx, confirm)
	if err != nil || r.Status != "join_joined" {
		t.Fatalf("成员事件被覆盖 %+v %v", r, err)
	}
	if r := member(3, 31, true, true); !r.SkipVerification || r.Welcome {
		t.Fatal("重复欢迎")
	}
	member(3, 32, false, false)
	if member(3, 33, true, false).SkipVerification {
		t.Fatal("直接重新加入不应免验")
	}
	f.onApprove = nil
	if r := create(4, 40, true); r.Status != "join_approved" || r.Token != "" {
		t.Fatal("Premium 审批失败")
	}
	if !member(4, 41, true, true).Welcome {
		t.Fatal("批准后未欢迎")
	}
	if f.approvals.Load() != 2 {
		t.Fatal("重复批准")
	}
	manual := create(5, 50, false)
	deliver(manual, 5, true)
	if !member(5, 51, true, true).Welcome {
		t.Fatal("人工批准后未欢迎")
	}
	if _, err := s.SubmitPublicVerification(ctx, manual.Token, submission); !errors.Is(err, tg.ErrGroupVerificationCompleted) {
		t.Fatal("人工批准后旧链接仍可用")
	}

	now = now.Add(8 * 24 * time.Hour)
	if member(4, 1, true, false).SkipVerification {
		t.Error("更新 ID 回绕后新入群事件被旧单豁免")
	}
	failed := create(6, 61, false)
	deliver(failed, 6, true)
	if _, err := s.SubmitPublicVerification(ctx, failed.Token, submission); err != nil {
		t.Fatal(err)
	}
	confirm = tg.JoinConfirmInput{ID: failed.ID, TelegramUserID: 6, PrivateMessageID: 99}
	f.onApprove = func() error { return errors.New("lost reply") }
	if _, err := s.ConfirmJoinRequest(ctx, confirm); !errors.Is(err, tg.ErrJoinRequestUnknown) {
		t.Fatalf("未保留未知结果 %v", err)
	}
	if got, err := s.ConfirmJoinRequest(ctx, confirm); err != nil || got.Status != "join_review" || f.approvals.Load() != 3 {
		t.Error("未知审批被重复执行")
	}
	f.onApprove = nil
	paused := create(7, 71, false)
	deliver(paused, 7, true)
	f.key["telegram_group_verify_enabled"] = "false"
	if _, err := s.SubmitPublicVerification(ctx, paused.Token, submission); !errors.Is(err, tg.ErrJoinRequestDisabled) {
		t.Error("已关闭仍允许提交")
	}
	if _, err := s.ProcessExpiredJoinRequests(ctx); err != nil {
		t.Fatal(err)
	}
	f.key["telegram_group_verify_enabled"] = "true"
	if info, err := s.GetPublicVerification(paused.Token); err != nil || info.Status != "join_paused" {
		t.Error("旧单未隔离")
	}
	// 同一私聊的并发点击只能发起一次批准。
	concurrent := create(8, 80, false)
	deliver(concurrent, 8, true)
	if _, err := s.SubmitPublicVerification(ctx, concurrent.Token, submission); err != nil {
		t.Fatal(err)
	}
	confirm = tg.JoinConfirmInput{ID: concurrent.ID, TelegramUserID: 8, PrivateMessageID: 99}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := s.ConfirmJoinRequest(ctx, confirm); results <- err }()
	}
	for range 2 {
		if err := <-results; err != nil && !errors.Is(err, tg.ErrGroupVerificationCompleted) {
			t.Fatal(err)
		}
	}
	if f.approvals.Load() != 4 {
		t.Fatal("并发确认重复批准")
	}

	// Bot 最后一次核验时，申请人若已重申，旧审批不得命中新单。
	stale := create(9, 90, false)
	deliver(stale, 9, true)
	if _, err := s.SubmitPublicVerification(ctx, stale.Token, submission); err != nil {
		t.Fatal(err)
	}
	check := tg.JoinCheckInput{ChatID: -100, TelegramUserID: 9, VerificationID: stale.ID, Action: "approve"}
	f.onApprove = func() error {
		if out, err := s.CheckJoinRequest(ctx, check); err != nil || !out.Allowed {
			t.Fatal("无法确认有效批次")
		}
		create(9, 91, false)
		if out, err := s.CheckJoinRequest(ctx, check); err == nil && out.Allowed {
			t.Fatal("旧批次仍能批准")
		}
		return errors.New("superseded")
	}
	if out, err := s.ConfirmJoinRequest(ctx, tg.JoinConfirmInput{ID: stale.ID, TelegramUserID: 9, PrivateMessageID: 99}); err != nil || out.Status != "join_superseded" {
		t.Fatalf("重申结果错误 %v", err)
	}
	f.onApprove = nil
	create(10, 100, true)
	if member(10, 101, true, false).SkipVerification {
		t.Fatal("来源不明的入群不能使用历史申请")
	}
	f.key["TELEGRAM_BOT_TOKEN"] = "fixture-bot"
	verified := create(11, 110, false)
	deliver(verified, 11, true)
	submission.InitData = joinTestInitData(now, 11)
	if got, err := s.SubmitPublicVerification(ctx, verified.Token, submission); err != nil || got != "join_confirm" {
		t.Errorf("普通网页需要私聊本人确认 %s err=%v", got, err)
	}
	f.key["mini"] = "true"
	mini := create(12, 120, false)
	if !mini.RequireInitData {
		t.Fatal("未要求 Mini App 验签")
	}
	deliver(mini, 12, true)
	if _, err := s.SubmitPublicVerification(ctx, mini.Token, submission); !errors.Is(err, tg.ErrGroupVerificationUserMismatch) {
		t.Fatalf("非本人验证 %v", err)
	}
	submission.InitData = joinTestInitData(now, 12)
	if got, err := s.SubmitPublicVerification(ctx, mini.Token, submission); err != nil || got != "join_approved" {
		t.Fatalf("本人 Mini App 验证 %s err=%v", got, err)
	}
	joined := true
	if event, err := s.ObserveJoinMember(ctx, tg.JoinMemberInput{ChatID: -100, TelegramUserID: 12, UpdateID: 121, EventAt: now.Unix(), Joined: &joined, ActorIsBot: true}); err != nil || !event.Welcome {
		t.Fatal("已确认 Bot 批准时不应二次验证")
	}

}

// 走真实路由和 InternalAuth，校验消息投递失败、审批来源和操作者投影。
func TestIntegrationTelegramJoinHTTP(t *testing.T) {
	t.Setenv("INTERNAL_API_SECRET", strings.Repeat("s", 32))
	if err := common.InitInternalAPISecret(); err != nil {
		t.Fatal(err)
	}
	h := newIntegrationHarness(t)
	h.setSetting(t, "TELEGRAM_GROUP_CHAT_ID", "-321")
	h.setSetting(t, "telegram_group_verify_enabled", "true")
	defer h.setSetting(t, "TELEGRAM_GROUP_CHAT_ID", "")
	defer h.setSetting(t, "telegram_group_verify_enabled", "false")
	request := func(action, body string, auth bool, want int) tg.JoinRequestResult {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/internal/telegram/join-request/"+action, strings.NewReader(body))
		if auth {
			req.Header.Set("X-Internal-Secret", common.InternalAPISecret())
		}
		w := httptest.NewRecorder()
		h.router.ServeHTTP(w, req)
		var res struct{ Data tg.JoinRequestResult }
		if w.Code != want || json.Unmarshal(w.Body.Bytes(), &res) != nil {
			t.Fatalf("action=%s status=%d want=%d", action, w.Code, want)
		}
		return res.Data
	}
	now := time.Now().Unix()
	body := fmt.Sprintf(`{"chatId":-321,"telegramUserId":1100110022,"requestedAt":%d,"updateId":51}`, now)
	request("create", body, false, 401)
	request("create", strings.Replace(body, "-321", "-123", 1), true, 403)
	event := request("create", body, true, 200)
	if event.Status != "join_delivering" || event.Token == "" {
		t.Fatal("未接收普通申请")
	}
	if !request("create", body, true, 200).Duplicate {
		t.Fatal("未去重")
	}
	delivery := fmt.Sprintf(`{"id":%q,"telegramUserId":1100110022,"delivered":false}`, event.ID)
	if request("delivery", delivery, true, 200).Status != "join_review" {
		t.Fatal("未送达应留人工处理")
	}
	check := fmt.Sprintf(`{"chatId":-321,"telegramUserId":1100110022,"verificationId":%q,"action":"approve"}`, event.ID)
	if request("check", check, true, 200).Allowed {
		t.Fatal("未授权审批")
	}
	if !request("member", fmt.Sprintf(`{"chatId":-321,"telegramUserId":1100110022,"eventAt":%d,"updateId":52,"joined":true,"viaJoinRequest":true}`, now), true, 200).Welcome {
		t.Fatal("原生审批丢失")
	}
	op := h.seedUser(t, models.User{Username: "joinOp", Email: "joinop@example.org", IsOperator: true})
	w := h.performUserRequest(t, op, "GET", "/api/v1/admin/telegram/verifications?status=join_joined", nil)
	result := w.Body.String()
	if w.Code != 200 || !strings.Contains(result, `"source":"join_request"`) || strings.Contains(result, "1100110022") || strings.Contains(result, event.Token) || strings.Contains(result, "requestUpdateId") {
		t.Fatal("运营投影异常")
	}
}
