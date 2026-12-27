package db

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/envbootstrap"
	logpkg "github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var DB *gorm.DB

// InitDB 初始化数据库连接
func InitDB() {
	// Unified cmd/ember loads dotenv before logging. This silent once-only call
	// preserves direct InitDB users such as the Web integration helper.
	_ = envbootstrap.Load()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("❌ DATABASE_URL 环境变量未设置；本地启动请确认 .env 或 services/api/.env 存在，或先 export DATABASE_URL")
	}
	dsn = withConnectTimeout(dsn, "8")

	newLogger := newGORMLogger(logpkg.Writer())

	var err error
	log.Println("ℹ️  正在连接 PostgreSQL...")
	DB, err = gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: newLogger,

		NowFunc: func() time.Time {
			return time.Now().UTC()
		},

		// 开启预编译语句缓存
		PrepareStmt: true,

		// 查询时包含字段名
		QueryFields: true,
	})
	if err != nil {
		log.Fatalf("❌ 无法连接数据库：%v", err)
	}

	sqlDB, err := DB.DB()
	if err != nil {
		log.Fatalf("❌ 无法获取 SQL DB：%v", err)
	}

	// 连接池配置
	sqlDB.SetMaxIdleConns(15)
	sqlDB.SetMaxOpenConns(30)
	sqlDB.SetConnMaxLifetime(time.Hour)
	sqlDB.SetConnMaxIdleTime(10 * time.Minute)

	// 测试连接
	pingCtx, pingCancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer pingCancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		log.Fatalf("❌ 数据库无法 ping 通：%v", err)
	}

	// 获取 PostgreSQL 版本
	var pgVersion string
	DB.Raw("SHOW server_version").Scan(&pgVersion)
	fmt.Printf("✅ PostgreSQL 版本：%s\n", pgVersion)

	fmt.Println("✅ 数据库连接成功")
}

// VerifySchema 在启动期检查所有业务表、关键列与关键索引是否存在。
//
// schema 由 infrastructure/database/ 下的 SQL migration 维护，启动期不再调用
// AutoMigrate；如果运维漏跑某条 SQL，本函数会在第一时间 fail-fast，避免 API
// 跑到第一次查询时才报错。
//
// 校验分三层：
//  1. 表存在：覆盖 baseline 与"新建表"型增量 migration
//  2. 关键列：覆盖"在已有表上加列"型增量 migration（仅检查每条 migration 引入的有代表性列）
//  3. 关键索引：覆盖"加约束 / 加 partial unique"型增量 migration
//
// 列与索引指纹按 migration 文件维护；新增顶层 SQL 时必须在 schemaFingerprints
// 中追加对应条目，否则该 migration 漏跑不会被本函数发现。
func VerifySchema() error {
	tableChecks := []struct {
		name  string
		model interface{}
	}{
		{"users", &models.User{}},
		{"admin_operation_logs", &models.AdminOperationLog{}},
		{"user_entitlements", &models.UserEntitlement{}},
		{"entitlement_events", &models.EntitlementEvent{}},
		{"watch_retention_checks", &models.WatchRetentionCheck{}},
		{"watch_retention_scan_states", &models.WatchRetentionScanState{}},
		{"redemption_codes", &models.RedemptionCode{}},
		{"redemptions", &models.Redemption{}},
		{"settings", &models.Setting{}},
		{"plan_groups", &models.PlanGroup{}},
		{"plans", &models.Plan{}},
		{"payments", &models.Payment{}},
		{"subscriptions", &models.Subscription{}},
		{"media_gaps", &models.MediaGap{}},
		{"playback_rankings", &models.PlaybackRanking{}},
		{"playback_ranking_batches", &models.PlaybackRankingBatch{}},
		{"media_quality_caches", &models.MediaQualityCache{}},
		{"p115_accounts", &models.P115Account{}},
		{"user_point_balances", &models.UserPointBalance{}},
		{"point_ledger", &models.PointLedger{}},
		{"hidden_library_configs", &models.HiddenLibraryConfig{}},
		{"hidden_library_members", &models.HiddenLibraryMember{}},
		{"user_hidden_library_history", &models.UserHiddenLibraryHistory{}},
		{"user_hidden_library_grants", &models.UserHiddenLibraryGrant{}},
		{"resource_submissions", &models.ResourceSubmission{}},
		{"resource_transfer_attempts", &models.ResourceTransferAttempt{}},
		{"p115_seat_hosts", &models.P115SeatHost{}},
		{"p115_seats", &models.P115Seat{}},
		{"p115_seat_invites", &models.P115SeatInvite{}},
		{"p115_seat_join_attempts", &models.P115SeatJoinAttempt{}},
		{"p115_seat_notifications", &models.P115SeatNotification{}},
		{"playback_transfer_tasks", &models.PlaybackTransferTask{}},
		{"client_blacklists", &models.ClientBlacklist{}},
		{"device_actions", &models.DeviceAction{}},
		{"email_verifications", &models.EmailVerification{}},
		{"emby_access_tokens", &models.EmbyAccessToken{}},
		{"telegram_bind_codes", &models.TelegramBindCode{}},
		{"telegram_reminder_logs", &models.TelegramReminderLog{}},
		{"telegram_group_verifications", &models.TelegramGroupVerification{}},
		{"telegram_keyword_rules", &models.TelegramKeywordRule{}},
		{"telegram_group_bans", &models.TelegramGroupBan{}},
		{"tv_calendar_sources", &models.TVCalendarSource{}},
		{"tv_calendar_items", &models.TVCalendarItem{}},
		{"tv_calendar_subscriptions", &models.TVCalendarSubscription{}},
		{"tmdb_cache", &models.TMDBCache{}},
		{"failed_emby_async_ops", &models.FailedEmbyAsyncOp{}},
		{"stripe_webhook_events", &models.StripeWebhookEvent{}},
		{"media_gap_scans", &models.MediaGapScan{}},
		{"bot_pending_reject_requests", &models.BotPendingRejectRequest{}},
		{"bot_runtime_locks", &models.BotRuntimeLock{}},
		{"subscription_admin_notifications", &models.SubscriptionAdminNotification{}},
		{"plan_group_media_libraries", &models.PlanGroupMediaLibrary{}},
		{"plan_group_emby_policy_templates", &models.PlanGroupEmbyPolicyTemplate{}},
		{"user_media_library_preferences", &models.UserMediaLibraryPreference{}},
		{"emby_policy_sync_batches", &models.EmbyPolicySyncBatch{}},
		{"emby_policy_sync_tasks", &models.EmbyPolicySyncTask{}},
	}

	modelByTable := make(map[string]interface{}, len(tableChecks))
	var missingTables []string
	for _, c := range tableChecks {
		modelByTable[c.name] = c.model
		if !DB.Migrator().HasTable(c.model) {
			missingTables = append(missingTables, c.name)
		}
	}
	if len(missingTables) > 0 {
		return fmt.Errorf("数据库缺少必要的表：%s；请按 infrastructure/database/README.md 执行 SQL migration（本地空库可直接 `go run ./cmd/ember api`，启动期会自动应用）", strings.Join(missingTables, ", "))
	}

	// PostgreSQL 视图不能用 HasTable 校验，按视图名检查列指纹。
	modelByTable["user_hidden_library_access"] = "user_hidden_library_access"
	var missingColumns []string
	for _, c := range schemaFingerprintColumns {
		model, ok := modelByTable[c.table]
		if !ok {
			return fmt.Errorf("schemaFingerprintColumns 引用未注册的表 %q", c.table)
		}
		if !DB.Migrator().HasColumn(model, c.column) {
			missingColumns = append(missingColumns, fmt.Sprintf("%s.%s（来自 %s）", c.table, c.column, c.migration))
		}
	}
	if len(missingColumns) > 0 {
		return fmt.Errorf("数据库缺少必要的列：%s；请按 infrastructure/database/README.md 执行 SQL migration", strings.Join(missingColumns, ", "))
	}

	var missingIndexes []string
	for _, c := range schemaFingerprintIndexes {
		model, ok := modelByTable[c.table]
		if !ok {
			return fmt.Errorf("schemaFingerprintIndexes 引用未注册的表 %q", c.table)
		}
		if !DB.Migrator().HasIndex(model, c.index) {
			missingIndexes = append(missingIndexes, fmt.Sprintf("%s.%s（来自 %s）", c.table, c.index, c.migration))
		}
	}
	if len(missingIndexes) > 0 {
		return fmt.Errorf("数据库缺少必要的索引：%s；请按 infrastructure/database/README.md 执行 SQL migration", strings.Join(missingIndexes, ", "))
	}

	log.Println("✅ 数据库 schema 校验通过")
	return nil
}

// schemaFingerprintColumn 描述某条 SQL migration 引入的代表性列，
// 用于在启动期 VerifySchema 中 fail-fast 漏跑情况。
type schemaFingerprintColumn struct {
	table     string
	column    string
	migration string
}

// schemaFingerprintIndex 描述某条 SQL migration 引入的代表性索引，
// 同样用于启动期 fail-fast。
type schemaFingerprintIndex struct {
	table     string
	index     string
	migration string
}

// schemaFingerprintColumns 列出当前 build 时间所有顶层增量 migration 引入的代表性列。
//
// 维护规则：每次在 infrastructure/database/ 新增顶层 migration 后，把其中"在已有表上 ADD COLUMN"
// 的代表性列追加到这里；漏维护会导致 VerifySchema 放过缺该 migration 的环境。
var schemaFingerprintColumns = []schemaFingerprintColumn{
	{"plan_groups", "p115_seat_host_enabled", "20261226_03_plan_group_p115_seat_host"},
	{"resource_submissions", "bonus_points", "20261226_06_resource_points"},
	{"resource_submissions", "awarded_points", "20261226_06_resource_points"},
	{"resource_submissions", "reviewed_at", "20261226_06_resource_points"},
	{"admin_operation_logs", "point_details", "20261226_06_resource_points"},
	{"user_point_balances", "balance", "20261226_06_resource_points"},
	{"point_ledger", "delta", "20261226_06_resource_points"},
	{"point_ledger", "request_hash", "20261226_06_resource_points"},
	{"hidden_library_configs", "config_version", "20261226_08_hidden_library_packages"},
	{"hidden_library_members", "package_id", "20261226_08_hidden_library_packages"},
	{"hidden_library_members", "library_id", "20261226_08_hidden_library_packages"},
	{"hidden_library_members", "library_name", "20261226_08_hidden_library_packages"},
	{"hidden_library_members", "library_type", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_history", "user_id", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_history", "library_id", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_access", "user_id", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_access", "library_id", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_access", "library_name", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_access", "library_type", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_access", "active", "20261226_08_hidden_library_packages"},
	{"hidden_library_configs", "points_per_month", "20261226_07_hidden_libraries"},
	{"hidden_library_configs", "unavailable", "20261226_07_hidden_libraries"},
	{"user_hidden_library_grants", "version", "20261226_07_hidden_libraries"},
	{"user_hidden_library_grants", "expires_at", "20261226_07_hidden_libraries"},
	{"user_hidden_library_grants", "expiry_notified_for", "20261226_07_hidden_libraries"},
	{"point_ledger", "redemption", "20261226_07_hidden_libraries"},
	{"resource_submissions", "share_ciphertext", "20261226_05_resource_submissions"},
	{"resource_submissions", "share_id_hash", "20261226_05_resource_submissions"},
	{"resource_submissions", "items", "20261226_05_resource_submissions"},
	{"resource_submissions", "base_points", "20261226_05_resource_submissions"},
	{"resource_submissions", "selected_ids", "20261226_05_resource_submissions"},
	{"resource_submissions", "received_ids", "20261226_05_resource_submissions"},
	{"resource_submissions", "failed_ids", "20261226_05_resource_submissions"},
	{"resource_submissions", "attempt_id", "20261226_05_resource_submissions"},
	{"resource_transfer_attempts", "item_ids", "20261226_05_resource_submissions"},
	{"resource_transfer_attempts", "submission_id", "20261226_05_resource_submissions"},
	{"resource_transfer_attempts", "evidence", "20261226_05_resource_submissions"},
	{"p115_seat_hosts", "sharing_enabled", "20261226_02_p115_shared_seats"},
	{"p115_seats", "passenger_user_id", "20261226_02_p115_shared_seats"},
	{"p115_seat_invites", "used_at", "20261226_02_p115_shared_seats"},
	{"p115_seat_join_attempts", "locked_until", "20261226_02_p115_shared_seats"},
	{"p115_seat_notifications", "dedupe_key", "20261226_02_p115_shared_seats"},
	{"users", "is_operator", "20261226_01_operator_permissions"},
	{"admin_operation_logs", "issue_details", "20261226_04_redemption_issue_audit"},
	{"admin_operation_logs", "trace_id", "20261226_01_operator_permissions"},
	{"media_gaps", "category", "20261224_01_media_gap_classification"},
	{"plan_groups", "p115_playback_account_id", "20261213_01_p115_admin_playback_accounts"},
	{"email_verifications", "failed_attempts", "20261203_01_email_verification_failed_attempts"},
	{"telegram_group_verifications", "token_hash", "20261202_02_telegram_group_moderation"},
	{"telegram_group_verifications", "source", "20261227_01_telegram_join_requests"},
	{"telegram_group_verifications", "request_update_id", "20261227_01_telegram_join_requests"},
	{"telegram_group_verifications", "requested_at", "20261227_01_telegram_join_requests"},
	{"telegram_group_verifications", "private_message_id", "20261227_01_telegram_join_requests"},
	{"telegram_group_verifications", "member_update_id", "20261227_01_telegram_join_requests"},
	{"telegram_group_verifications", "member_event_at", "20261227_01_telegram_join_requests"},
	{"telegram_keyword_rules", "reply_buttons", "20261202_02_telegram_group_moderation"},
	{"telegram_group_bans", "unbanned_by", "20261202_02_telegram_group_moderation"},
	{"telegram_reminder_logs", "dedupe_key", "20261202_01_add_telegram_reminder_logs"},
	{"watch_retention_scan_states", "last_attempt_at", "20261011_01_watch_retention_scan_progress"},
	{"plan_groups", "watch_retention_enabled", "20261008_01_watch_retention"},
	{"user_entitlements", "watch_retention_invalidated_at", "20261008_01_watch_retention"},
	{"watch_retention_checks", "watched_seconds", "20261008_01_watch_retention"},
	{"user_entitlements", "validity_type", "20261004_01_plan_group_entitlements"},
	{"entitlement_events", "source_key", "20261004_01_plan_group_entitlements"},
	{"plan_groups", "entitlement_rank", "20261004_01_plan_group_entitlements"},
	{"plans", "validity_type", "20261004_01_plan_group_entitlements"},
	{"payments", "manual_review_reason", "20261004_01_plan_group_entitlements"},
	{"users", "resource_access_granted", "20261004_01_plan_group_entitlements"},
	{"redemption_codes", "legacy_invalidated", "20261004_01_plan_group_entitlements"},
	{"redemption_codes", "validity_type", "20261005_01_redemption_permanent_validity"},
	{"redemptions", "validity_type", "20261005_01_redemption_permanent_validity"},
	{"playback_ranking_batches", "total_duration", "20260929_01_playback_ranking_batches"},
	{"subscriptions", "reject_reason", "20260416_01_subscription_status_and_review_fields"},
	{"subscriptions", "reviewed_at", "20260416_01_subscription_status_and_review_fields"},
	{"subscriptions", "ingested_at", "20260416_01_subscription_status_and_review_fields"},
	{"subscriptions", "retry_from_id", "20260424_01_subscription_resubmission_after_rejection"},
	{"subscriptions", "ingest_progress", "20260426_05_subscriptions_ingest_progress"},
	{"media_gaps", "last_dispatch_error", "20260426_06_media_gaps_dispatch_failed"},
	{"media_gaps", "ignore_reason_code", "20260427_02_media_gaps_ignore_reason_code"},
	{"media_quality_caches", "inflight_until", "20260426_09_media_quality_caches_inflight"},
	{"tv_calendar_sources", "last_full_sync_at", "20260426_11_tv_calendar_sources_sync_markers"},
	{"bot_pending_reject_requests", "message_id", "20260427_04_bot_pending_reject_message_context"},
	{"users", "password_reset_required", "20260426_15_users_password_reset_required"},
	{"bot_runtime_locks", "expires_at", "20260427_01_bot_runtime_locks"},
	{"subscription_admin_notifications", "delivery_status", "20260519_01_subscription_admin_notifications"},
	{"users", "emby_access_disabled", "20260527_01_user_media_library_policy"},
	{"users", "applied_media_library_template_version", "20260707_02_plan_group_media_library_deferred_sync"},
	{"plan_groups", "subscription_auto_approve_daily_limit", "20260707_01_subscription_plan_group_auto_approval"},
	{"plan_groups", "media_library_template_version", "20260707_02_plan_group_media_library_deferred_sync"},
	{"plan_group_media_libraries", "library_id", "20260527_01_user_media_library_policy"},
	{"plan_group_emby_policy_templates", "simultaneous_stream_limit", "20260527_01_user_media_library_policy"},
	{"subscriptions", "review_source", "20260707_01_subscription_plan_group_auto_approval"},
	{"user_media_library_preferences", "enabled", "20260527_01_user_media_library_policy"},
	{"emby_policy_sync_batches", "failed_count", "20260527_01_user_media_library_policy"},
	{"emby_policy_sync_tasks", "next_retry_at", "20260527_01_user_media_library_policy"},
	{"p115_accounts", "enable_requested", "20261226_09_p115_enable_requested"},
	{"p115_accounts", "config_version", "20260912_01_p115_account_config_version"},
	{"p115_accounts", "cookie_ciphertext", "20260801_01_create_p115_accounts"},
	{"p115_accounts", "emby_path_prefix", "20260822_02_add_p115_source_location"},
	{"p115_accounts", "source_root_id", "20260822_02_add_p115_source_location"},
	{"plan_groups", "p115_playback_mode", "20260903_01_p115_personal_routing_and_quotas"},
	{"plan_groups", "p115_transfer_hourly_limit", "20260903_01_p115_personal_routing_and_quotas"},
	{"plan_groups", "p115_transfer_daily_limit", "20260903_01_p115_personal_routing_and_quotas"},
	{"p115_accounts", "owner_user_id", "20260903_01_p115_personal_routing_and_quotas"},
	{"p115_accounts", "target_parent_path", "20260903_01_p115_personal_routing_and_quotas"},
	{"p115_accounts", "max_concurrent_streams", "20260903_01_p115_personal_routing_and_quotas"},
	{"emby_access_tokens", "revoked_reason", "20260822_03_create_emby_access_tokens"},
	{"playback_transfer_tasks", "last_accessed_at", "20260822_01_create_playback_transfer_tasks"},
	{"p115_accounts", "cleanup_capacity_gb", "20261209_01_p115_playback_cleanup"},
	{"p115_accounts", "last_cleanup_at", "20261209_01_p115_playback_cleanup"},
	{"playback_transfer_tasks", "cleaned_at", "20261209_01_p115_playback_cleanup"},
	{"playback_transfer_tasks", "user_id", "20261213_02_playback_transfer_task_user"},
}

// schemaFingerprintIndexes 列出当前 build 时间所有顶层增量 migration 引入的代表性索引。
//
// 维护规则：每次在 infrastructure/database/ 新增顶层 migration 后，把其中"CREATE [UNIQUE] INDEX"
// 的代表性索引追加到这里；尤其是带业务约束（partial unique / 复合唯一）的索引必须列入。
var schemaFingerprintIndexes = []schemaFingerprintIndex{
	{"point_ledger", "uq_point_ledger_request", "20261226_06_resource_points"},
	{"point_ledger", "idx_point_ledger_user", "20261226_06_resource_points"},
	{"hidden_library_members", "hidden_library_members_pkey", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_history", "user_hidden_library_history_pkey", "20261226_08_hidden_library_packages"},
	{"user_hidden_library_grants", "uq_hidden_grant_user_library", "20261226_07_hidden_libraries"},
	{"user_hidden_library_grants", "idx_hidden_grant_expiry", "20261226_07_hidden_libraries"},
	{"resource_submissions", "uq_submission_active_share", "20261226_05_resource_submissions"},
	{"resource_submissions", "idx_submission_owner", "20261226_05_resource_submissions"},
	{"resource_submissions", "idx_submission_queue", "20261226_05_resource_submissions"},
	{"resource_submissions", "idx_submission_tmdb", "20261226_05_resource_submissions"},
	{"resource_transfer_attempts", "idx_transfer_attempt_account", "20261226_05_resource_submissions"},
	{"resource_transfer_attempts", "idx_transfer_attempt_submission", "20261226_05_resource_submissions"},
	{"p115_seats", "uq_p115_seats_active_passenger", "20261226_02_p115_shared_seats"},
	{"p115_seats", "idx_p115_seats_host_status", "20261226_02_p115_shared_seats"},
	{"p115_seat_invites", "uq_p115_seat_invites_code_hash", "20261226_02_p115_shared_seats"},
	{"p115_seat_invites", "idx_p115_seat_invites_host", "20261226_02_p115_shared_seats"},
	{"admin_operation_logs", "idx_admin_operation_logs_created", "20261226_01_operator_permissions"},
	{"plan_groups", "idx_plan_groups_p115_playback_account", "20261213_01_p115_admin_playback_accounts"},
	{"p115_accounts", "uq_p115_accounts_enabled_shared_source", "20261213_01_p115_admin_playback_accounts"},
	{"playback_transfer_tasks", "idx_playback_transfer_tasks_user_id", "20261213_02_playback_transfer_task_user"},
	{"playback_transfer_tasks", "idx_playback_transfer_tasks_physical", "20261226_02_p115_shared_seats"},
	{"playback_transfer_tasks", "idx_playback_transfer_tasks_cleanup", "20261209_01_p115_playback_cleanup"},
	{"playback_transfer_tasks", "idx_playback_transfer_tasks_started_at", "20261209_01_p115_playback_cleanup"},
	{"telegram_group_verifications", "uq_telegram_group_verifications_token_hash", "20261202_02_telegram_group_moderation"},
	{"telegram_group_verifications", "uq_telegram_group_verifications_request_update", "20261227_01_telegram_join_requests"},
	{"telegram_group_verifications", "idx_telegram_group_verifications_source_request", "20261227_01_telegram_join_requests"},
	{"telegram_keyword_rules", "idx_telegram_keyword_rules_enabled_priority", "20261202_02_telegram_group_moderation"},
	{"telegram_group_bans", "idx_telegram_group_bans_chat_user_status", "20261202_02_telegram_group_moderation"},
	{"telegram_reminder_logs", "uq_telegram_reminder_logs_type_dedupe", "20261202_01_add_telegram_reminder_logs"},
	{"plan_groups", "uq_plan_groups_entitlement_rank", "20261004_01_plan_group_entitlements"},
	{"user_entitlements", "idx_user_entitlements_expires_at", "20261004_01_plan_group_entitlements"},
	{"media_gaps", "uk_media_gap_episode", "20260418_01_media_gaps"},
	{"subscriptions", "uq_subscriptions_active_media", "20260424_01_subscription_resubmission_after_rejection"},
	{"subscriptions", "idx_subscriptions_retry_from_id", "20260424_01_subscription_resubmission_after_rejection"},
	// baseline 内置 + 由 20260425_01 在已有库补齐：新装环境从 baseline 已建，
	// 老线上库通过 20260425_01_baseline_normalization_indexes 补齐
	{"playback_rankings", "idx_ranking_lookup", "20260425_01_baseline_normalization_indexes"},
	{"redemptions", "uq_redemptions_user_code", "20260425_01_baseline_normalization_indexes"},
	{"telegram_bind_codes", "uq_telegram_bind_codes_user", "20260425_02_telegram_bind_codes_user_unique"},
	{"users", "uq_users_username_lower", "20260426_01_users_lower_unique_indexes"},
	{"users", "uq_users_email_lower", "20260426_01_users_lower_unique_indexes"},
	{"failed_emby_async_ops", "idx_failed_emby_async_ops_next", "20260426_02_failed_emby_async_ops"},
	{"stripe_webhook_events", "stripe_webhook_events_pkey", "20260426_03_stripe_webhook_events"},
	{"payments", "uq_payments_pending_user_plan", "20260426_04_payments_checkout_constraints"},
	{"payments", "idx_payments_stripe_session_id", "20260426_04_payments_checkout_constraints"},
	{"media_gap_scans", "idx_media_gap_scans_started", "20260426_07_media_gap_scans"},
	{"users", "uq_users_telegram_id", "20260426_13_schema_alignment"},
	{"playback_ranking_batches", "uq_playback_ranking_batches_period", "20260929_01_playback_ranking_batches"},
	{"playback_rankings", "uq_playback_rankings_batch_rank", "20260929_01_playback_ranking_batches"},
	{"device_actions", "idx_device_actions_operator", "20260426_10_device_actions_operator_id"},
	{"media_quality_caches", "idx_media_quality_caches_inflight", "20260426_09_media_quality_caches_inflight"},
	{"bot_pending_reject_requests", "idx_bot_pending_reject_requests_chat", "20260426_12_bot_pending_reject_requests"},
	{"bot_runtime_locks", "idx_bot_runtime_locks_expires", "20260427_01_bot_runtime_locks"},
	{"users", "uniq_users_emby_id", "20260504_00_users-emby-id-unique"},
	{"subscription_admin_notifications", "idx_subscription_admin_notifications_subscription", "20260519_01_subscription_admin_notifications"},
	{"subscription_admin_notifications", "uq_subscription_admin_notifications_message", "20260519_01_subscription_admin_notifications"},
	{"subscriptions", "idx_subscriptions_auto_quota_user_reviewed", "20260707_01_subscription_plan_group_auto_approval"},
	{"plan_group_media_libraries", "uq_plan_group_media_libraries_group_library", "20260527_01_user_media_library_policy"},
	{"user_media_library_preferences", "uq_user_media_library_preferences_user_library", "20260527_01_user_media_library_policy"},
	{"emby_policy_sync_tasks", "uq_emby_policy_sync_tasks_user_active", "20260527_01_user_media_library_policy"},
	{"p115_accounts", "uq_p115_accounts_non_revoked_provider_user", "20260903_01_p115_personal_routing_and_quotas"},
	{"p115_accounts", "uq_p115_accounts_current_owner", "20260903_01_p115_personal_routing_and_quotas"},
	{"p115_accounts", "idx_p115_accounts_status_cooldown", "20260801_01_create_p115_accounts"},
	{"playback_transfer_tasks", "uq_playback_transfer_tasks_active_content", "20260822_01_create_playback_transfer_tasks"},
	{"playback_transfer_tasks", "idx_playback_transfer_tasks_content_lookup", "20260822_01_create_playback_transfer_tasks"},
	{"playback_transfer_tasks", "idx_playback_transfer_tasks_last_accessed", "20260822_01_create_playback_transfer_tasks"},
	{"emby_access_tokens", "uq_emby_access_tokens_server_hash", "20260822_03_create_emby_access_tokens"},
	{"emby_access_tokens", "idx_emby_access_tokens_user_active", "20260822_03_create_emby_access_tokens"},
	{"emby_access_tokens", "idx_emby_access_tokens_device_active", "20260822_03_create_emby_access_tokens"},
	{"emby_access_tokens", "idx_emby_access_tokens_last_seen", "20260822_03_create_emby_access_tokens"},
}

// Bootstrap 写入默认管理员、默认 settings、默认 plan_groups 等启动期数据。
//
// 启动序列为 `InitDB → Migrate → VerifySchema → Bootstrap → Start`：先把 schema
// 应用齐再 seed，否则 seed 会因表不存在而失败；这一拆分同时让本地空库一步到位
// 由 `go run ./cmd/ember api` 自然接管。
func Bootstrap() {
	seedDefaultAdmin()
	seedDefaultSettings()
	seedDefaultPlanGroups()
	seedDefaultPlanGroupEmbyPolicyTemplates()
}

// withConnectTimeout 为 URL 形式的 PostgreSQL DSN 注入 connect_timeout（秒）
// 仅在未显式配置 connect_timeout 时追加，避免无响应网络导致长时间阻塞。
func withConnectTimeout(dsn string, seconds string) string {
	if strings.Contains(dsn, "connect_timeout=") {
		return dsn
	}
	if !strings.HasPrefix(dsn, "postgres://") && !strings.HasPrefix(dsn, "postgresql://") {
		return dsn
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return dsn
	}
	query := u.Query()
	query.Set("connect_timeout", seconds)
	u.RawQuery = query.Encode()
	return u.String()
}

// seedDefaultAdmin 初始化默认管理员账号
func seedDefaultAdmin() {
	var count int64
	DB.Model(&models.User{}).Where("role = ?", "admin").Count(&count)
	if count > 0 {
		return
	}

	username := os.Getenv("ADMIN_USERNAME")
	if username == "" {
		log.Println("⚠️  跳过 admin 初始化：ADMIN_USERNAME 未设置")
		return
	}

	password := os.Getenv("ADMIN_PASSWORD")
	password_reset_required := false
	if password == "" {
		// 生成随机临时口令，要求首次登录立即修改
		b := make([]byte, 12)
		_, _ = rand.Read(b)
		password = base64.StdEncoding.EncodeToString(b)
		password_reset_required = true
		log.Printf("⚠️  [Admin Seed] ADMIN_PASSWORD 未设置，已生成临时口令，请立即登录并修改密码：%s", password)
	}

	admin := models.User{
		Username:              username,
		Role:                  "admin",
		IsActive:              true,
		PasswordResetRequired: password_reset_required,
	}
	if err := admin.SetPassword(password); err != nil {
		log.Printf("❌ 创建默认管理员失败：%v", err)
		return
	}
	if err := DB.Create(&admin).Error; err != nil {
		log.Printf("❌ 创建默认管理员失败：%v", err)
		return
	}
	log.Printf("✅ 默认管理员已创建：%s", admin.Username)
}

func seedDefaultSettings() {
	// NOTE:
	// - FirstOrCreate 在多实例同时启动时会产生竞态：SELECT 未看到记录，随后 INSERT 冲突。
	// - 用 ON CONFLICT DO NOTHING 保证幂等并避免启动时刷错日志。
	defaultSettings := []models.Setting{
		{Key: "default_trial_days", Value: "7"},
		{Key: "registration_mode", Value: "open"},
		{Key: "notify_group_link", Value: ""},
		{Key: "email_verification", Value: "false"},
		{Key: "stripe_allowed_payment_methods", Value: ""},
		{Key: "telegram_approval_admin_ids", Value: ""},
	}

	for _, s := range defaultSettings {
		if err := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&s).Error; err != nil {
			log.Printf("⚠️  初始化 %s 失败：%v", s.Key, err)
		}
	}
}

func seedDefaultPlanGroups() {
	var defaultCount int64
	if err := DB.Model(&models.PlanGroup{}).Where(`"is_default" = ?`, true).Count(&defaultCount).Error; err != nil {
		log.Printf("⚠️  检查默认套餐分组失败：%v", err)
		return
	}
	if defaultCount > 0 {
		return
	}

	var group models.PlanGroup
	if err := DB.Where("key = ?", "DEFAULT").First(&group).Error; err == nil {
		if err := DB.Model(&models.PlanGroup{}).Where("key = ?", group.Key).Update(`"is_default"`, true).Error; err != nil {
			log.Printf("⚠️  修复默认套餐分组失败：%v", err)
		}
		return
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("⚠️  查询默认套餐分组失败：%v", err)
		return
	}

	group = models.PlanGroup{
		Key:                         "DEFAULT",
		Name:                        "默认分组",
		Description:                 "系统默认套餐分组",
		IsDefault:                   true,
		SortOrder:                   10,
		MediaLibraryTemplateVersion: 1,
	}
	if err := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&group).Error; err != nil {
		log.Printf("⚠️  初始化套餐分组 %s 失败：%v", group.Key, err)
	}
}

func seedDefaultPlanGroupEmbyPolicyTemplates() {
	var groups []models.PlanGroup
	if err := DB.Find(&groups).Error; err != nil {
		log.Printf("⚠️  查询套餐分组权益模板失败：%v", err)
		return
	}
	for _, group := range groups {
		template := models.PlanGroupEmbyPolicyTemplate{
			PlanGroupKey:                   group.Key,
			SimultaneousStreamLimit:        3,
			EnableContentDownloading:       false,
			EnableLiveTvAccess:             false,
			EnableSyncTranscoding:          false,
			EnableAudioPlaybackTranscoding: false,
			EnableVideoPlaybackTranscoding: false,
			EnablePlaybackRemuxing:         true,
			EnableRemoteAccess:             true,
		}
		if err := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&template).Error; err != nil {
			log.Printf("⚠️  初始化套餐分组权益模板失败：planGroup=%s err=%v", group.Key, err)
		}
	}
}

// Close 关闭数据库连接
func Close() error {
	sqlDB, err := DB.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}
