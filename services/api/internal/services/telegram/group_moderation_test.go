package telegram

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/models"
	authpkg "github.com/konghang/ember/backend/internal/services/auth"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type stubModerationConfig struct {
	values         map[string]string
	miniAppReady   bool
	timeoutSeconds int
	timeoutAction  string
	banSeconds     int
}

func (c *stubModerationConfig) GetString(key string) string {
	return c.values[key]
}

func (c *stubModerationConfig) IsTelegramMiniAppReady() bool {
	return c.miniAppReady
}

func (c *stubModerationConfig) GetTelegramGroupVerifyTimeoutSeconds() int {
	if c.timeoutSeconds <= 0 {
		return 120
	}
	return c.timeoutSeconds
}

func (c *stubModerationConfig) GetTelegramGroupVerifyTimeoutAction() string {
	if c.timeoutAction == "" {
		return "kick"
	}
	return c.timeoutAction
}

func (c *stubModerationConfig) GetTelegramGroupVerifyBanSeconds() int {
	return c.banSeconds
}

type stubModerationTurnstile struct {
	lastPayload authpkg.TurnstileVerifyPayload
	err         error
}

func (s *stubModerationTurnstile) VerifyLogin(_ context.Context, payload authpkg.TurnstileVerifyPayload) error {
	s.lastPayload = payload
	return s.err
}

type stubModerationNotifier struct {
	passCalls    []notifier.GroupVerifyPassRequest
	expireCalls  []notifier.GroupVerifyExpireRequest
	unbanCalls   []notifier.GroupBanUnbanRequest
	refreshCount int
	passErr      error
	expireErr    error
	unbanErr     error
}

func (n *stubModerationNotifier) NotifyGroupJoinRequest(context.Context, int64, int64, string, string) error {
	return errors.New("unexpected join request")
}

func (n *stubModerationNotifier) NotifyGroupVerifyPass(_ context.Context, data notifier.GroupVerifyPassRequest) error {
	n.passCalls = append(n.passCalls, data)
	return n.passErr
}

func (n *stubModerationNotifier) NotifyGroupVerifyBan(context.Context, int64, int64) error {
	return errors.New("unexpected manual ban")
}

func (n *stubModerationNotifier) NotifyGroupVerifyExpire(_ context.Context, data notifier.GroupVerifyExpireRequest) (bool, error) {
	n.expireCalls = append(n.expireCalls, data)
	return false, n.expireErr
}

func (n *stubModerationNotifier) NotifyGroupBanUnban(_ context.Context, data notifier.GroupBanUnbanRequest) error {
	n.unbanCalls = append(n.unbanCalls, data)
	return n.unbanErr
}

func (n *stubModerationNotifier) NotifyKeywordRulesRefresh(_ context.Context) {
	n.refreshCount++
}

func openModerationMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock, func()) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	gormDB, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		_ = sqlDB.Close()
		t.Fatalf("failed to open gorm db: %v", err)
	}
	return gormDB, mock, func() { _ = sqlDB.Close() }
}

func TestValidateAndNormalizeKeywordRule(t *testing.T) {
	enabled := true
	valid, err := validateAndNormalizeKeywordRule(UpsertKeywordRuleRequest{
		Name:      "  新片通知  ",
		MatchType: "REGEX",
		Pattern:   `(?i)求片|新片`,
		ReplyText: "请使用 <b>/search</b> 搜索片源",
		ReplyButtons: []KeywordReplyButton{
			{Text: "帮助", URL: "https://example.com/help"},
		},
		CooldownSeconds:    15,
		DeleteAfterSeconds: 60,
		Priority:           10,
		Enabled:            &enabled,
	})
	if err != nil {
		t.Fatalf("expected valid rule, got %v", err)
	}
	if valid.MatchType != models.TelegramKeywordMatchRegex || valid.Name != "新片通知" || valid.Priority != 10 {
		t.Fatalf("unexpected normalized rule: %+v", valid)
	}

	if _, err := validateAndNormalizeKeywordRule(UpsertKeywordRuleRequest{
		Name:      "非法正则",
		MatchType: "regex",
		Pattern:   "[unclosed",
		ReplyText: "hi",
	}); !errors.Is(err, ErrKeywordRuleInvalid) {
		t.Fatalf("expected ErrKeywordRuleInvalid for bad regex, got %v", err)
	}

	if _, err := validateAndNormalizeKeywordRule(UpsertKeywordRuleRequest{
		Name:      "超长正则",
		MatchType: "regex",
		Pattern:   strings.Repeat("a", maxKeywordRegexLength+1),
		ReplyText: "hi",
	}); !errors.Is(err, ErrKeywordRuleInvalid) {
		t.Fatalf("expected ErrKeywordRuleInvalid for oversized regex, got %v", err)
	}

	if _, err := validateAndNormalizeKeywordRule(UpsertKeywordRuleRequest{
		Name:      "非法按钮链接",
		MatchType: "exact",
		Pattern:   "hello",
		ReplyText: "world",
		ReplyButtons: []KeywordReplyButton{
			{Text: "坏链接", URL: "javascript:alert(1)"},
		},
	}); !errors.Is(err, ErrKeywordRuleInvalid) {
		t.Fatalf("expected ErrKeywordRuleInvalid for non-http button url, got %v", err)
	}
}

func TestSubmitPublicVerificationPassesAndNotifiesBot(t *testing.T) {
	gormDB, mock, cleanup := openModerationMockDB(t)
	defer cleanup()

	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	token := "raw-token-123"
	msgID := int64(888)

	rows := sqlmock.NewRows([]string{
		"id", "chat_id", "telegram_user_id", "telegram_username", "telegram_display_name",
		"token_hash", "prompt_message_id", "status", "resolved_by_telegram_id", "expires_at", "resolved_at", "created_at", "updated_at",
	}).AddRow(
		"ver_1", int64(-100123), int64(42), "alice", "Alice",
		hashVerifyToken(token), msgID, models.TelegramGroupVerifyStatusPending, nil, now.Add(time.Minute), nil, now, now,
	)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "telegram_group_verifications" WHERE token_hash = $1`)).
		WithArgs(hashVerifyToken(token), 1).
		WillReturnRows(rows)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "telegram_group_verifications" SET`)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	turnstile := &stubModerationTurnstile{}
	botNotifier := &stubModerationNotifier{}
	cfg := &stubModerationConfig{
		values: map[string]string{
			"turnstile_site_key":          "site_key",
			"turnstile_expected_hostname": "ember.example.com",
		},
		miniAppReady: false,
	}

	svc := NewGroupModerationServiceWithDeps(gormDB, cfg, turnstile, botNotifier, func() time.Time { return now })
	_, err := svc.SubmitPublicVerification(context.Background(), token, SubmitGroupVerificationRequest{
		TurnstileToken: "cf_token_ok",
		ClientIP:       "1.2.3.4",
	})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if turnstile.lastPayload.ExpectedAction != turnstileGroupVerifyAction {
		t.Fatalf("expected action %q, got %q", turnstileGroupVerifyAction, turnstile.lastPayload.ExpectedAction)
	}
	if turnstile.lastPayload.ExpectedHostname != "ember.example.com" {
		t.Fatalf("expected hostname ember.example.com, got %q", turnstile.lastPayload.ExpectedHostname)
	}
	if len(botNotifier.passCalls) != 1 || botNotifier.passCalls[0].TelegramUserID != 42 || botNotifier.passCalls[0].ChatID != -100123 {
		t.Fatalf("unexpected bot pass calls: %+v", botNotifier.passCalls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestSubmitPublicVerificationRevertsToPendingWhenBotCallbackFails(t *testing.T) {
	gormDB, mock, cleanup := openModerationMockDB(t)
	defer cleanup()

	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	token := "raw-token-retry"

	rows := sqlmock.NewRows([]string{
		"id", "chat_id", "telegram_user_id", "telegram_username", "telegram_display_name",
		"token_hash", "prompt_message_id", "status", "resolved_by_telegram_id", "expires_at", "resolved_at", "created_at", "updated_at",
	}).AddRow(
		"ver_1", int64(-100123), int64(42), "alice", "Alice",
		hashVerifyToken(token), nil, models.TelegramGroupVerifyStatusPending, nil, now.Add(time.Minute), nil, now, now,
	)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "telegram_group_verifications" WHERE token_hash = $1`)).
		WithArgs(hashVerifyToken(token), 1).
		WillReturnRows(rows)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "telegram_group_verifications" SET`)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	// 解禁回调失败后记录回到 pending，用户可在到期前重新提交
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "telegram_group_verifications" SET "resolved_at"=$1,"status"=$2,"updated_at"=$3 WHERE id = $4 AND status = $5`)).
		WithArgs(nil, models.TelegramGroupVerifyStatusPending, now, "ver_1", models.TelegramGroupVerifyStatusPassed).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	botNotifier := &stubModerationNotifier{passErr: errors.New("bot unavailable")}
	svc := NewGroupModerationServiceWithDeps(gormDB, &stubModerationConfig{}, &stubModerationTurnstile{}, botNotifier, func() time.Time { return now })

	_, err := svc.SubmitPublicVerification(context.Background(), token, SubmitGroupVerificationRequest{TurnstileToken: "tok"})
	if !errors.Is(err, ErrGroupVerificationSyncFailed) {
		t.Fatalf("expected ErrGroupVerificationSyncFailed, got %v", err)
	}
	if len(botNotifier.passCalls) != 1 {
		t.Fatalf("unexpected bot pass calls: %+v", botNotifier.passCalls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestSubmitPublicVerificationRejectsExpiredAndTurnstileError(t *testing.T) {
	gormDB, mock, cleanup := openModerationMockDB(t)
	defer cleanup()

	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	token := "expired-token"

	expiredRows := sqlmock.NewRows([]string{
		"id", "chat_id", "telegram_user_id", "telegram_username", "telegram_display_name",
		"token_hash", "prompt_message_id", "status", "resolved_by_telegram_id", "expires_at", "resolved_at", "created_at", "updated_at",
	}).AddRow(
		"ver_exp", int64(-100123), int64(42), "alice", "Alice",
		hashVerifyToken(token), nil, models.TelegramGroupVerifyStatusPending, nil, now.Add(-time.Second), nil, now.Add(-2*time.Minute), now,
	)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "telegram_group_verifications" WHERE token_hash = $1`)).
		WithArgs(hashVerifyToken(token), 1).
		WillReturnRows(expiredRows)

	svc := NewGroupModerationServiceWithDeps(gormDB, &stubModerationConfig{}, &stubModerationTurnstile{}, &stubModerationNotifier{}, func() time.Time { return now })
	if _, err := svc.SubmitPublicVerification(context.Background(), token, SubmitGroupVerificationRequest{TurnstileToken: "tok"}); !errors.Is(err, ErrGroupVerificationExpired) {
		t.Fatalf("expected ErrGroupVerificationExpired, got %v", err)
	}

	token2 := "bad-cf-token"
	validRows := sqlmock.NewRows([]string{
		"id", "chat_id", "telegram_user_id", "telegram_username", "telegram_display_name",
		"token_hash", "prompt_message_id", "status", "resolved_by_telegram_id", "expires_at", "resolved_at", "created_at", "updated_at",
	}).AddRow(
		"ver_2", int64(-100123), int64(42), "alice", "Alice",
		hashVerifyToken(token2), nil, models.TelegramGroupVerifyStatusPending, nil, now.Add(time.Minute), nil, now, now,
	)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "telegram_group_verifications" WHERE token_hash = $1`)).
		WithArgs(hashVerifyToken(token2), 1).
		WillReturnRows(validRows)

	svc2 := NewGroupModerationServiceWithDeps(gormDB, &stubModerationConfig{}, &stubModerationTurnstile{err: errors.New("rejected")}, &stubModerationNotifier{}, func() time.Time { return now })
	if _, err := svc2.SubmitPublicVerification(context.Background(), token2, SubmitGroupVerificationRequest{TurnstileToken: "tok"}); !errors.Is(err, ErrGroupVerificationTurnstile) {
		t.Fatalf("expected ErrGroupVerificationTurnstile, got %v", err)
	}
}

func TestLookupGroupBanReturnsRecordWithoutChangingStatus(t *testing.T) {
	gormDB, mock, cleanup := openModerationMockDB(t)
	defer cleanup()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "telegram_group_bans" WHERE id = $1`)).
		WithArgs("ban_1", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "chat_id", "telegram_user_id", "status"}).
			AddRow("ban_1", int64(-100123), int64(4242), models.TelegramGroupBanStatusActive))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "telegram_group_bans" WHERE id = $1`)).
		WithArgs("ban_missing", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	svc := NewGroupModerationServiceWithDeps(gormDB, &stubModerationConfig{}, nil, &stubModerationNotifier{}, nil)

	record, err := svc.LookupGroupBan(" ban_1 ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if record.TelegramUserID != 4242 || record.ChatID != -100123 || record.Status != models.TelegramGroupBanStatusActive {
		t.Fatalf("unexpected record: %+v", record)
	}
	if _, err := svc.LookupGroupBan("ban_missing"); !errors.Is(err, ErrGroupBanNotFound) {
		t.Fatalf("expected ErrGroupBanNotFound, got %v", err)
	}
	if _, err := svc.LookupGroupBan("  "); !errors.Is(err, ErrGroupBanNotFound) {
		t.Fatalf("expected ErrGroupBanNotFound for empty id, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestProcessExpiredGroupVerificationsKickPath(t *testing.T) {
	gormDB, mock, cleanup := openModerationMockDB(t)
	defer cleanup()

	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	msgID := int64(900)
	rows := sqlmock.NewRows([]string{
		"id", "chat_id", "telegram_user_id", "telegram_username", "telegram_display_name",
		"token_hash", "prompt_message_id", "status", "resolved_by_telegram_id", "expires_at", "resolved_at", "created_at", "updated_at",
	}).AddRow(
		"ver_kick", int64(-100999), int64(77), "botuser", "BotUser",
		"hash1", msgID, models.TelegramGroupVerifyStatusPending, nil, now.Add(-10*time.Second), nil, now.Add(-3*time.Minute), now,
	)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "telegram_group_verifications" WHERE status = $1 AND expires_at <= $2`)).
		WithArgs(models.TelegramGroupVerifyStatusPending, now, 50).
		WillReturnRows(rows)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "telegram_group_verifications" SET`)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	botNotifier := &stubModerationNotifier{}
	cfg := &stubModerationConfig{timeoutAction: "kick", banSeconds: 0}
	svc := NewGroupModerationServiceWithDeps(gormDB, cfg, nil, botNotifier, func() time.Time { return now })

	processed, err := svc.ProcessExpiredGroupVerifications(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if processed != 1 {
		t.Fatalf("expected 1 processed, got %d", processed)
	}
	if len(botNotifier.expireCalls) != 1 || botNotifier.expireCalls[0].Action != "kick" || botNotifier.expireCalls[0].TelegramUserID != 77 {
		t.Fatalf("unexpected expire calls: %+v", botNotifier.expireCalls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func expectExpiredVerificationScan(mock sqlmock.Sqlmock, now, expiresAt time.Time) {
	rows := sqlmock.NewRows([]string{
		"id", "chat_id", "telegram_user_id", "telegram_username", "telegram_display_name",
		"token_hash", "prompt_message_id", "status", "resolved_by_telegram_id", "expires_at", "resolved_at", "created_at", "updated_at",
	}).AddRow(
		"ver_retry", int64(-100999), int64(77), "botuser", "BotUser",
		"hash1", int64(900), models.TelegramGroupVerifyStatusPending, nil, expiresAt, nil, expiresAt.Add(-2*time.Minute), now,
	)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "telegram_group_verifications" WHERE status = $1 AND expires_at <= $2`)).
		WithArgs(models.TelegramGroupVerifyStatusPending, now, 50).
		WillReturnRows(rows)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "telegram_group_verifications" SET`)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
}

func TestProcessExpiredGroupVerificationsRequeuesWhenBotCallbackFails(t *testing.T) {
	gormDB, mock, cleanup := openModerationMockDB(t)
	defer cleanup()

	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	expectExpiredVerificationScan(mock, now, now.Add(-10*time.Second))

	// 回调失败后记录回到 pending 等待下一轮扫描，且不写入封禁名单
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "telegram_group_verifications" SET "resolved_at"=$1,"status"=$2,"updated_at"=$3 WHERE id = $4 AND status = $5`)).
		WithArgs(nil, models.TelegramGroupVerifyStatusPending, now, "ver_retry", models.TelegramGroupVerifyStatusExpiredBanned).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	botNotifier := &stubModerationNotifier{expireErr: errors.New("bot unavailable")}
	cfg := &stubModerationConfig{timeoutAction: "ban", banSeconds: 3600}
	svc := NewGroupModerationServiceWithDeps(gormDB, cfg, nil, botNotifier, func() time.Time { return now })

	processed, err := svc.ProcessExpiredGroupVerifications(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if processed != 0 {
		t.Fatalf("expected 0 processed, got %d", processed)
	}
	if len(botNotifier.expireCalls) != 1 || botNotifier.expireCalls[0].Action != "ban" {
		t.Fatalf("unexpected expire calls: %+v", botNotifier.expireCalls)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}

func TestProcessExpiredGroupVerificationsStopsRetryAfterWindow(t *testing.T) {
	gormDB, mock, cleanup := openModerationMockDB(t)
	defer cleanup()

	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	expectExpiredVerificationScan(mock, now, now.Add(-groupVerifyExpireRetryWindow))

	botNotifier := &stubModerationNotifier{expireErr: errors.New("bot unavailable")}
	cfg := &stubModerationConfig{timeoutAction: "ban", banSeconds: 3600}
	svc := NewGroupModerationServiceWithDeps(gormDB, cfg, nil, botNotifier, func() time.Time { return now })

	processed, err := svc.ProcessExpiredGroupVerifications(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if processed != 0 {
		t.Fatalf("expected 0 processed, got %d", processed)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sql expectations: %v", err)
	}
}
