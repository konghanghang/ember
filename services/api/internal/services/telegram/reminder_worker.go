package telegram

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	configpkg "github.com/konghang/ember/backend/internal/config"
	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	entitlementpkg "github.com/konghang/ember/backend/internal/services/entitlement"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	proactiveReminderAdvisoryLockKey int64 = 0x454d425252454d01
	defaultReminderRateLimitDelay          = 50 * time.Millisecond
)

type reminderConfigReader interface {
	IsTelegramExpiryReminderEnabled() bool
	GetTelegramExpiryReminderDays() []int
	IsTelegramRetentionReminderEnabled() bool
	GetTelegramRetentionReminderLeadDays() int
}

type reminderNotifier interface {
	NotifyExpiryReminder(ctx context.Context, data notifierint.ExpiryReminderNotification) (*notifierint.ReminderDeliveryResult, error)
	NotifyRetentionReminder(ctx context.Context, data notifierint.RetentionReminderNotification) (*notifierint.ReminderDeliveryResult, error)
}

// ExpiryReminderCandidate 是到期预警扫描得到的候选用户权益。
type ExpiryReminderCandidate struct {
	UserID        string
	Username      string
	TelegramID    int64
	PlanGroupKey  string
	PlanGroupName string
	ValidityType  string
	ExpiresAt     time.Time
}

// RetentionReminderCandidate 是保号临检扫描得到的候选用户权益。
type RetentionReminderCandidate struct {
	UserID                   string
	Username                 string
	EmbyID                   string
	TelegramID               int64
	PlanGroupKey             string
	PlanGroupName            string
	WatchRetentionDays       int
	WatchRetentionMinMinutes int
	WatchRetentionStartedAt  time.Time
}

// ReminderRunSummary 记录单轮主动预警的汇总计数。
type ReminderRunSummary struct {
	SkippedByLock    bool
	ExpiryScanned    int
	ExpirySent       int
	ExpirySkipped    int
	ExpiryFailed     int
	RetentionScanned int
	RetentionSent    int
	RetentionSkipped int
	RetentionFailed  int
}

// ProactiveReminderWorker 负责扫描即将到期权益与保号未达标用户，并通过 Bot 发送幂等私聊预警。
type ProactiveReminderWorker struct {
	DB                *gorm.DB
	Config            reminderConfigReader
	Notifier          reminderNotifier
	WatchQuery        entitlementpkg.RetentionQuery
	Location          *time.Location
	TimezoneName      string
	RetentionSchedule string
	RateLimitDelay    time.Duration

	// 测试注入点：为空时走默认数据库实现。
	TryLockFn                 func(ctx context.Context) (release func(), acquired bool, err error)
	LoadExpiryCandidatesFn    func(ctx context.Context, now time.Time) ([]ExpiryReminderCandidate, error)
	LoadRetentionCandidatesFn func(ctx context.Context) ([]RetentionReminderCandidate, error)
	HasReminderLogFn          func(ctx context.Context, reminderType, dedupeKey string) (bool, error)
	SaveReminderLogFn         func(ctx context.Context, entry *models.TelegramReminderLog) error
}

// Run 执行一轮到期预警与保号临检预警扫描，严格使用 CRON_TIMEZONE 并通过 advisory lock 防止多副本重复发送。
func (w *ProactiveReminderWorker) Run(ctx context.Context, now time.Time) (*ReminderRunSummary, error) {
	summary := &ReminderRunSummary{}
	if w.Config == nil {
		w.Config = configpkg.NewConfigService()
	}
	expiryEnabled := w.Config.IsTelegramExpiryReminderEnabled()
	retentionEnabled := w.Config.IsTelegramRetentionReminderEnabled()
	if !expiryEnabled && !retentionEnabled {
		logging.InfoCtx(ctx, "[TelegramReminder] 两项主动预警均未启用，跳过本轮扫描")
		return summary, nil
	}

	loc := w.Location
	if loc == nil {
		loc = configpkg.LoadConfiguredTimezone()
	}
	tzName := strings.TrimSpace(w.TimezoneName)
	if tzName == "" {
		tzName = loc.String()
	}

	release, acquired, err := w.acquireLock(ctx)
	if err != nil {
		return summary, err
	}
	if !acquired {
		summary.SkippedByLock = true
		logging.InfoCtx(ctx, "[TelegramReminder] 其他实例正在执行预警扫描，跳过本轮")
		return summary, nil
	}
	defer release()

	if expiryEnabled {
		if err := w.runExpiryReminders(ctx, now, loc, tzName, summary); err != nil {
			logging.InfoCtx(ctx, "[TelegramReminder] 到期预警扫描异常 err=%v", err)
		}
	}
	if retentionEnabled {
		if err := w.runRetentionReminders(ctx, now, loc, tzName, summary); err != nil {
			logging.InfoCtx(ctx, "[TelegramReminder] 保号临检预警扫描异常 err=%v", err)
		}
	}

	logging.InfoCtx(ctx,
		"[TelegramReminder] 本轮完成 timezone=%s expiry(scanned=%d sent=%d skipped=%d failed=%d) retention(scanned=%d sent=%d skipped=%d failed=%d)",
		tzName,
		summary.ExpiryScanned, summary.ExpirySent, summary.ExpirySkipped, summary.ExpiryFailed,
		summary.RetentionScanned, summary.RetentionSent, summary.RetentionSkipped, summary.RetentionFailed,
	)
	return summary, nil
}

func (w *ProactiveReminderWorker) runExpiryReminders(
	ctx context.Context,
	now time.Time,
	loc *time.Location,
	tzName string,
	summary *ReminderRunSummary,
) error {
	tiers := w.Config.GetTelegramExpiryReminderDays()
	tierSet := make(map[int]struct{}, len(tiers))
	for _, d := range tiers {
		tierSet[d] = struct{}{}
	}

	candidates, err := w.loadExpiryCandidates(ctx, now)
	if err != nil {
		return err
	}
	summary.ExpiryScanned = len(candidates)

	for _, c := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if strings.EqualFold(c.ValidityType, "permanent") || !c.ExpiresAt.After(now) {
			summary.ExpirySkipped++
			continue
		}

		remainingDays := calendarDaysUntil(now, c.ExpiresAt, loc)
		if _, matched := tierSet[remainingDays]; !matched {
			summary.ExpirySkipped++
			continue
		}

		entitlementID := c.UserID + ":" + c.PlanGroupKey
		targetDate := c.ExpiresAt.In(loc).Format("2006-01-02")
		dedupeKey := fmt.Sprintf("%s:%s:%d", entitlementID, targetDate, remainingDays)

		exists, err := w.hasReminderLog(ctx, models.ReminderTypeEntitlementExpiringSoon, dedupeKey)
		if err != nil {
			summary.ExpiryFailed++
			logging.InfoCtx(ctx, "[TelegramReminder] 查询到期预警去重记录失败 userId=%s err=%v", c.UserID, err)
			continue
		}
		if exists {
			summary.ExpirySkipped++
			continue
		}

		groupName := strings.TrimSpace(c.PlanGroupName)
		if groupName == "" {
			groupName = c.PlanGroupKey
		}

		delivery, sendErr := w.Notifier.NotifyExpiryReminder(ctx, notifierint.ExpiryReminderNotification{
			TelegramID:       c.TelegramID,
			Username:         c.Username,
			PlanGroupName:    groupName,
			ExpiresAt:        c.ExpiresAt.In(loc).Format(time.RFC3339),
			RemainingDays:    remainingDays,
			BusinessTimezone: tzName,
		})

		status, errCode := classifyReminderDelivery(delivery, sendErr)
		var sentAt *time.Time
		if status == models.ReminderStatusSent {
			t := now
			sentAt = &t
			summary.ExpirySent++
		} else {
			summary.ExpiryFailed++
			logging.InfoCtx(ctx, "[TelegramReminder] 到期预警发送失败 userId=%s telegramId=%d errorCode=%s", c.UserID, c.TelegramID, errCode)
		}

		if err := w.saveReminderLog(ctx, &models.TelegramReminderLog{
			ID:            newReminderLogID(),
			UserID:        c.UserID,
			EntitlementID: entitlementID,
			ReminderType:  models.ReminderTypeEntitlementExpiringSoon,
			DedupeKey:     dedupeKey,
			Status:        status,
			ErrorCode:     optionalStringPtr(errCode),
			SentAt:        sentAt,
		}); err != nil {
			logging.InfoCtx(ctx, "[TelegramReminder] 写入到期预警审计记录失败 userId=%s err=%v", c.UserID, err)
		}

		w.sleepRateLimit(ctx)
	}
	return nil
}

func (w *ProactiveReminderWorker) runRetentionReminders(
	ctx context.Context,
	now time.Time,
	loc *time.Location,
	tzName string,
	summary *ReminderRunSummary,
) error {
	if w.WatchQuery == nil {
		return fmt.Errorf("保号观看时长查询器未配置")
	}
	leadDays := w.Config.GetTelegramRetentionReminderLeadDays()
	scheduleExpr := strings.TrimSpace(w.RetentionSchedule)
	if scheduleExpr == "" {
		scheduleExpr = "0 2 * * *"
	}
	parsedSchedule, err := configpkg.ParseWatchRetentionSchedule(scheduleExpr)
	if err != nil {
		return fmt.Errorf("保号调度表达式无效: %w", err)
	}

	candidates, err := w.loadRetentionCandidates(ctx)
	if err != nil {
		return err
	}
	summary.RetentionScanned = len(candidates)

	for _, c := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if c.EmbyID == "" || c.WatchRetentionDays < 1 || c.WatchRetentionMinMinutes <= 0 || c.WatchRetentionStartedAt.IsZero() {
			summary.RetentionSkipped++
			continue
		}

		firstCheck, err := entitlementpkg.FirstWatchRetentionCheck(c.WatchRetentionStartedAt, c.WatchRetentionDays, scheduleExpr, loc)
		if err != nil {
			summary.RetentionSkipped++
			continue
		}

		entitlementID := c.UserID + ":" + c.PlanGroupKey
		var nextCheckAt time.Time
		var dedupeKey string
		if now.Before(firstCheck) {
			nextCheckAt = firstCheck
			daysUntil := calendarDaysUntil(now, nextCheckAt, loc)
			if daysUntil < 0 || daysUntil > leadDays {
				summary.RetentionSkipped++
				continue
			}
			dedupeKey = fmt.Sprintf("%s:first:%s", entitlementID, firstCheck.In(loc).Format("2006-01-02"))
		} else {
			nextCheckAt = parsedSchedule.Next(now.In(loc))
			if nextCheckAt.IsZero() {
				summary.RetentionSkipped++
				continue
			}
			daysUntil := calendarDaysUntil(now, nextCheckAt, loc)
			if daysUntil < 0 || daysUntil > leadDays {
				summary.RetentionSkipped++
				continue
			}
			elapsedDays := calendarDaysUntil(firstCheck, nextCheckAt, loc)
			if elapsedDays < 0 {
				elapsedDays = 0
			}
			bucket := elapsedDays / maxInt(leadDays, 1)
			dedupeKey = fmt.Sprintf("%s:rolling:%s:%s", entitlementID, firstCheck.In(loc).Format("2006-01-02"), strconv.Itoa(bucket))
		}

		exists, err := w.hasReminderLog(ctx, models.ReminderTypeWatchRetentionWarning, dedupeKey)
		if err != nil {
			summary.RetentionFailed++
			logging.InfoCtx(ctx, "[TelegramReminder] 查询保号预警去重记录失败 userId=%s err=%v", c.UserID, err)
			continue
		}
		if exists {
			summary.RetentionSkipped++
			continue
		}

		windowStart := entitlementpkg.WatchRetentionWindowStart(now, c.WatchRetentionDays, loc)
		seconds, queryErr := w.WatchQuery(ctx, c.EmbyID, windowStart, now, loc)
		if queryErr != nil || seconds < 0 {
			// Emby / Playback Reporting 异常时严禁把未知当成 0 分钟误报警。
			summary.RetentionSkipped++
			logging.InfoCtx(ctx, "[TelegramReminder] 读取观看时长失败，跳过保号预警 userId=%s group=%s err=%v", c.UserID, c.PlanGroupKey, queryErr)
			continue
		}

		watchedMinutes := int(seconds / 60)
		if watchedMinutes >= c.WatchRetentionMinMinutes {
			summary.RetentionSkipped++
			continue
		}

		groupName := strings.TrimSpace(c.PlanGroupName)
		if groupName == "" {
			groupName = c.PlanGroupKey
		}

		delivery, sendErr := w.Notifier.NotifyRetentionReminder(ctx, notifierint.RetentionReminderNotification{
			TelegramID:           c.TelegramID,
			Username:             c.Username,
			PlanGroupName:        groupName,
			CheckAt:              nextCheckAt.In(loc).Format(time.RFC3339),
			PeriodDays:           c.WatchRetentionDays,
			RequiredWatchMinutes: c.WatchRetentionMinMinutes,
			WatchedMinutes:       watchedMinutes,
			WatchMeasuredAt:      now.In(loc).Format(time.RFC3339),
			BusinessTimezone:     tzName,
		})

		status, errCode := classifyReminderDelivery(delivery, sendErr)
		var sentAt *time.Time
		if status == models.ReminderStatusSent {
			t := now
			sentAt = &t
			summary.RetentionSent++
		} else {
			summary.RetentionFailed++
			logging.InfoCtx(ctx, "[TelegramReminder] 保号预警发送失败 userId=%s telegramId=%d errorCode=%s", c.UserID, c.TelegramID, errCode)
		}

		if err := w.saveReminderLog(ctx, &models.TelegramReminderLog{
			ID:            newReminderLogID(),
			UserID:        c.UserID,
			EntitlementID: entitlementID,
			ReminderType:  models.ReminderTypeWatchRetentionWarning,
			DedupeKey:     dedupeKey,
			Status:        status,
			ErrorCode:     optionalStringPtr(errCode),
			SentAt:        sentAt,
		}); err != nil {
			logging.InfoCtx(ctx, "[TelegramReminder] 写入保号预警审计记录失败 userId=%s err=%v", c.UserID, err)
		}

		w.sleepRateLimit(ctx)
	}
	return nil
}

func (w *ProactiveReminderWorker) acquireLock(ctx context.Context) (func(), bool, error) {
	if w.TryLockFn != nil {
		return w.TryLockFn(ctx)
	}
	if w.DB == nil {
		return func() {}, true, nil
	}
	sqlDB, err := w.DB.DB()
	if err != nil {
		return nil, false, err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	var acquired bool
	if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", proactiveReminderAdvisoryLockKey).Scan(&acquired); err != nil {
		_ = conn.Close()
		return nil, false, err
	}
	if !acquired {
		_ = conn.Close()
		return func() {}, false, nil
	}
	release := func() {
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", proactiveReminderAdvisoryLockKey)
		_ = conn.Close()
	}
	return release, true, nil
}

func (w *ProactiveReminderWorker) loadExpiryCandidates(ctx context.Context, now time.Time) ([]ExpiryReminderCandidate, error) {
	if w.LoadExpiryCandidatesFn != nil {
		return w.LoadExpiryCandidatesFn(ctx, now)
	}
	if w.DB == nil {
		return nil, nil
	}
	var rows []ExpiryReminderCandidate
	err := w.DB.WithContext(ctx).
		Table("users u").
		Select(`u.id AS user_id, u.username AS username, u.telegram_id AS telegram_id,
			ue.plan_group AS plan_group_key, pg.name AS plan_group_name,
			ue.validity_type AS validity_type, ue.expires_at AS expires_at`).
		Joins("JOIN user_entitlements ue ON ue.user_id = u.id AND ue.plan_group = u.plan_group").
		Joins("JOIN plan_groups pg ON pg.key = ue.plan_group").
		Where("u.role = 'user' AND u.is_active = true AND u.resource_access_granted = true AND u.emby_access_disabled = false AND u.telegram_id IS NOT NULL").
		Where("ue.validity_type <> 'permanent' AND ue.expires_at IS NOT NULL AND ue.expires_at > ? AND ue.watch_retention_invalidated_at IS NULL", now).
		Order("u.id ASC").
		Scan(&rows).Error
	return rows, err
}

func (w *ProactiveReminderWorker) loadRetentionCandidates(ctx context.Context) ([]RetentionReminderCandidate, error) {
	if w.LoadRetentionCandidatesFn != nil {
		return w.LoadRetentionCandidatesFn(ctx)
	}
	if w.DB == nil {
		return nil, nil
	}
	var rows []RetentionReminderCandidate
	err := w.DB.WithContext(ctx).
		Table("users u").
		Select(`u.id AS user_id, u.username AS username, u.emby_id AS emby_id, u.telegram_id AS telegram_id,
			ue.plan_group AS plan_group_key, pg.name AS plan_group_name,
			pg.watch_retention_days AS watch_retention_days, pg.watch_retention_min_minutes AS watch_retention_min_minutes,
			ue.watch_retention_started_at AS watch_retention_started_at`).
		Joins("JOIN user_entitlements ue ON ue.user_id = u.id AND ue.plan_group = u.plan_group").
		Joins("JOIN plan_groups pg ON pg.key = ue.plan_group").
		Where("u.role = 'user' AND u.is_active = true AND u.resource_access_granted = true AND u.emby_access_disabled = false AND u.telegram_id IS NOT NULL AND u.emby_id <> ''").
		Where("pg.watch_retention_enabled = true AND pg.watch_retention_min_minutes > 0").
		Where("ue.watch_retention_invalidated_at IS NULL AND ue.watch_retention_started_at IS NOT NULL").
		Order("u.id ASC").
		Scan(&rows).Error
	return rows, err
}

// hasReminderLog 判断该去重键是否已成功发送；失败记录不算，留给下一轮重试。
func (w *ProactiveReminderWorker) hasReminderLog(ctx context.Context, reminderType, dedupeKey string) (bool, error) {
	if w.HasReminderLogFn != nil {
		return w.HasReminderLogFn(ctx, reminderType, dedupeKey)
	}
	if w.DB == nil {
		return false, nil
	}
	var count int64
	err := w.DB.WithContext(ctx).
		Model(&models.TelegramReminderLog{}).
		Where("reminder_type = ? AND dedupe_key = ? AND status = ?", reminderType, dedupeKey, models.ReminderStatusSent).
		Count(&count).Error
	return count > 0, err
}

// saveReminderLog 按去重键写入发送结果，同键已有记录时以本次结果覆盖。
func (w *ProactiveReminderWorker) saveReminderLog(ctx context.Context, entry *models.TelegramReminderLog) error {
	if w.SaveReminderLogFn != nil {
		return w.SaveReminderLogFn(ctx, entry)
	}
	if w.DB == nil {
		return nil
	}
	return w.DB.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "reminder_type"}, {Name: "dedupe_key"}},
			DoUpdates: clause.AssignmentColumns([]string{"status", "error_code", "sent_at"}),
		}).
		Create(entry).Error
}

func (w *ProactiveReminderWorker) sleepRateLimit(ctx context.Context) {
	delay := w.RateLimitDelay
	if delay <= 0 {
		return
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func calendarDaysUntil(now, target time.Time, loc *time.Location) int {
	n := now.In(loc)
	t := target.In(loc)
	startNow := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	startTarget := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	return int(startTarget.Sub(startNow).Hours() / 24)
}

func classifyReminderDelivery(delivery *notifierint.ReminderDeliveryResult, err error) (string, string) {
	if err != nil {
		return models.ReminderStatusFailed, "bot_request_failed"
	}
	if delivery != nil && delivery.OK && delivery.Sent {
		return models.ReminderStatusSent, ""
	}
	if delivery != nil && strings.TrimSpace(delivery.ErrorCode) != "" {
		return models.ReminderStatusFailed, strings.TrimSpace(delivery.ErrorCode)
	}
	return models.ReminderStatusFailed, "bot_delivery_rejected"
}

func newReminderLogID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("rem_%d", time.Now().UnixNano())
	}
	return "rem_" + hex.EncodeToString(buf)
}

func optionalStringPtr(v string) *string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
