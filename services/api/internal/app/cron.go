package app

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/konghang/ember/backend/internal/async"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	logpkg "github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	accountpkg "github.com/konghang/ember/backend/internal/services/account"
	devicepkg "github.com/konghang/ember/backend/internal/services/device"
	emailpkg "github.com/konghang/ember/backend/internal/services/email"
	entitlementpkg "github.com/konghang/ember/backend/internal/services/entitlement"
	mediagappkg "github.com/konghang/ember/backend/internal/services/mediagap"
	paymentpkg "github.com/konghang/ember/backend/internal/services/payment"
	playbackpkg "github.com/konghang/ember/backend/internal/services/playback"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
	"github.com/konghang/ember/backend/internal/services/resourcepoints"
	systempkg "github.com/konghang/ember/backend/internal/services/system"
	telegrampkg "github.com/konghang/ember/backend/internal/services/telegram"
	tvcalendarpkg "github.com/konghang/ember/backend/internal/services/tvcalendar"
	"github.com/robfig/cron/v3"
)

// 单轮任务的总时限，防止上游阻塞时长期占用调度槽位。
const (
	embyCompensationTimeout = 9 * time.Minute
	tvCalendarSyncTimeout   = 30 * time.Minute
)

func initCronJobs() func() {
	configService := configpkg.NewConfigService()

	cronEnabledStr := configService.GetString("CRON_ENABLED")
	if cronEnabledStr == "" {
		cronEnabledStr = "true"
	}
	cronEnabled, err := strconv.ParseBool(cronEnabledStr)
	if err != nil {
		log.Printf("[Cron] CRON_ENABLED 配置无效（%q），回退为 true：%v", cronEnabledStr, err)
		cronEnabled = true
	}
	retentionExpression := configService.GetString("WATCH_RETENTION_SCHEDULE")
	if retentionExpression == "" {
		retentionExpression = "0 2 * * *"
	}
	entitlementpkg.RegisterRetentionSchedule(context.Background(), retentionExpression, configpkg.LoadConfiguredTimezone(), cronEnabled)
	if !cronEnabled {
		log.Printf("[WatchRetention] 调度未启用 reason=cron_disabled schedule=%q timezone=%s", retentionExpression, configpkg.LoadConfiguredTimezone())
		return func() {}
	}

	expiredSchedule := configService.GetString("CRON_SCHEDULE")
	if expiredSchedule == "" {
		expiredSchedule = "0 2 * * *"
	}

	rankingCronEnabledStr := configService.GetString("RANKING_CRON_ENABLED")
	if rankingCronEnabledStr == "" {
		rankingCronEnabledStr = "false"
	}
	rankingCronEnabled, err := strconv.ParseBool(rankingCronEnabledStr)
	if err != nil {
		log.Printf("[Cron] RANKING_CRON_ENABLED 配置无效（%q），回退为 false：%v", rankingCronEnabledStr, err)
		rankingCronEnabled = false
	}

	rankingDailySchedule := configService.GetString("RANKING_DAILY_SCHEDULE")
	if rankingDailySchedule == "" {
		rankingDailySchedule = "0 20 * * *"
	}

	rankingWeeklySchedule := configService.GetString("RANKING_WEEKLY_SCHEDULE")
	if rankingWeeklySchedule == "" {
		rankingWeeklySchedule = "30 20 * * 0"
	}

	tvCalendarSyncSchedule := configService.GetString("TV_CALENDAR_SYNC_SCHEDULE")
	if tvCalendarSyncSchedule == "" {
		tvCalendarSyncSchedule = "0 */12 * * *"
	}

	tvCalendarStartupSyncEnabledStr := configService.GetString("TV_CALENDAR_STARTUP_SYNC_ENABLED")
	if tvCalendarStartupSyncEnabledStr == "" {
		tvCalendarStartupSyncEnabledStr = "true"
	}
	tvCalendarStartupSyncEnabled, err := strconv.ParseBool(tvCalendarStartupSyncEnabledStr)
	if err != nil {
		log.Printf("[Cron] TV_CALENDAR_STARTUP_SYNC_ENABLED 配置无效（%q），回退为 true：%v", tvCalendarStartupSyncEnabledStr, err)
		tvCalendarStartupSyncEnabled = true
	}

	tzName := configService.GetString("CRON_TIMEZONE")
	if tzName == "" {
		tzName = "Asia/Shanghai"
	}

	tz, err := time.LoadLocation(tzName)
	if err != nil {
		log.Printf("时区解析失败，使用 UTC：%v", err)
		tz = time.UTC
	}

	c := newCronScheduler(tz)

	systemService := systempkg.NewSystemService()
	emailService := emailpkg.NewEmailService()
	telegramService := telegrampkg.NewDefaultService()
	tvCalendarService := tvcalendarpkg.NewTVCalendarService()
	embyCompensation := accountpkg.NewEmbyCompensation(nil)
	policyService := policypkg.NewService(embyint.GetSharedService())
	mediaGapScanRecorder := mediagappkg.NewMediaGapScanRecorder()
	var rankingService *playbackpkg.PlaybackRankingService
	if rankingCronEnabled {
		rankingService = playbackpkg.NewPlaybackRankingService()
	}

	taskRegistered := false
	retentionSchedule := retentionExpression
	retentionWorker := &entitlementpkg.WatchRetentionWorker{
		DB:       db.DB,
		Location: tz,
		Schedule: retentionSchedule,
		Query:    embyint.GetSharedService().WatchRetentionSeconds,
		Sync:     policyService.ProcessPendingUserPolicySync,
	}
	if entitlementpkg.RegisteredRetentionSchedule().Enabled {
		if registerWatchRetentionCron(c, retentionWorker, time.Now()) {
			taskRegistered = true
		} else {
			entitlementpkg.RegisterRetentionSchedule(context.Background(), retentionSchedule, tz, false)
		}
	}

	if _, err := addCronFunc(c, "0 3 * * *", func(ctx context.Context) {
		count, err := emailService.CleanupExpired()
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] 清理过期验证码失败：%v", err)
		} else if count > 0 {
			logpkg.InfoCtx(ctx, "[Cron] 已清理 %d 条过期验证码", count)
		}

		telegramCount, telegramErr := telegramService.CleanupExpiredBindCodes()
		if telegramErr != nil {
			logpkg.InfoCtx(ctx, "[Cron] 清理过期 Telegram 绑定码失败：%v", telegramErr)
		} else if telegramCount > 0 {
			logpkg.InfoCtx(ctx, "[Cron] 已清理 %d 条过期 Telegram 绑定码", telegramCount)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（验证码清理）：%v", err)
	} else {
		taskRegistered = true
	}

	if _, err := addCronFunc(c, expiredSchedule, func(ctx context.Context) {
		logpkg.InfoCtx(ctx, "[Cron] 开始检查过期用户...")
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()

		result, err := systemService.CheckExpiredUsersWithContext(ctx)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] 检查失败：%v", err)
			return
		}
		if result.Canceled {
			logpkg.InfoCtx(ctx, "[Cron] 过期检查被中断，已处理 %d/%d 个用户，本轮新封禁 %d 个", result.Processed, result.TotalExpired, result.DisabledCount)
			return
		}
		logpkg.InfoCtx(ctx, "[Cron] 完成，封禁 %d/%d 个用户", result.DisabledCount, result.TotalExpired)
	}); err != nil {
		log.Printf("定时任务注册失败（过期检查）：%v", err)
	} else {
		taskRegistered = true
	}

	reminderSchedule := configService.GetString("TELEGRAM_REMINDER_SCHEDULE")
	if reminderSchedule == "" {
		reminderSchedule = "30 19 * * *"
	}
	reminderWorker := &telegrampkg.ProactiveReminderWorker{
		DB:                db.DB,
		Config:            configService,
		Notifier:          notifierint.GetSharedBotNotifier(),
		WatchQuery:        embyint.GetSharedService().WatchRetentionSeconds,
		Location:          tz,
		TimezoneName:      tzName,
		RetentionSchedule: retentionSchedule,
		RateLimitDelay:    50 * time.Millisecond,
	}
	if _, err := addCronFunc(c, reminderSchedule, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if _, err := reminderWorker.Run(ctx, time.Now()); err != nil {
			logpkg.InfoCtx(ctx, "[Cron] Telegram 主动预警扫描失败：%v", err)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（Telegram 主动预警 schedule=%q）：%v", reminderSchedule, err)
	} else {
		taskRegistered = true
	}

	if _, err := addCronFunc(c, "@every 10m", func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, embyCompensationTimeout)
		defer cancel()
		result, err := embyCompensation.Process(ctx)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] Emby 补偿队列处理失败：%v", err)
			return
		}
		if result.Processed > 0 || result.Failed > 0 {
			logpkg.InfoCtx(ctx, "[Cron] Emby 补偿队列：成功 %d 条，失败 %d 条", result.Processed, result.Failed)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（Emby 补偿队列）：%v", err)
	} else {
		taskRegistered = true
	}

	runPolicySyncWorker := func(ctx context.Context, source string) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()

		result, err := policyService.ProcessPendingEmbyPolicySyncTasks(ctx, 20)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] Emby Policy 同步任务处理失败（%s）：%v", source, err)
			return
		}
		if result.Recovered > 0 || result.Claimed > 0 || result.Failed > 0 {
			logpkg.InfoCtx(ctx, "[Cron] Emby Policy 同步任务（%s）：回收 %d 条，领取 %d 条，成功 %d 条，失败 %d 条",
				source, result.Recovered, result.Claimed, result.Succeeded, result.Failed)
		}
	}

	time.AfterFunc(15*time.Second, func() {
		async.SafeGoCtx(newCronRunContext(), "cron.startupPolicySync", func(ctx context.Context) {
			runPolicySyncWorker(ctx, "启动补偿")
		})
	})

	if _, err := addCronFunc(c, "@every 1m", func(ctx context.Context) {
		runPolicySyncWorker(ctx, "定时")
	}); err != nil {
		log.Printf("定时任务注册失败（Emby Policy 同步）：%v", err)
	} else {
		taskRegistered = true
	}

	if _, err := addCronFunc(c, "@weekly", func(ctx context.Context) {
		removed, err := mediaGapScanRecorder.CleanupOldScans(ctx)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] 清理 media_gap_scans 历史记录失败：%v", err)
			return
		}
		if removed > 0 {
			logpkg.InfoCtx(ctx, "[Cron] 清理 media_gap_scans 历史记录 %d 条", removed)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（media_gap_scans 清理）：%v", err)
	} else {
		taskRegistered = true
	}

	if rankingCronEnabled {
		if _, err := addCronFunc(c, rankingDailySchedule, func(ctx context.Context) {
			logpkg.InfoCtx(ctx, "[Cron] 开始生成播放日榜...")
			if err := rankingService.GenerateRanking(ctx, models.RankingDaily, nil, nil); err != nil {
				logpkg.InfoCtx(ctx, "[Cron] 日榜生成失败：%v", err)
				return
			}
			logpkg.InfoCtx(ctx, "[Cron] 日榜生成完成")
		}); err != nil {
			log.Printf("定时任务注册失败（日榜）：%v", err)
		} else {
			taskRegistered = true
		}

		if _, err := addCronFunc(c, rankingWeeklySchedule, func(ctx context.Context) {
			logpkg.InfoCtx(ctx, "[Cron] 开始生成播放周榜...")
			if err := rankingService.GenerateRanking(ctx, models.RankingWeekly, nil, nil); err != nil {
				logpkg.InfoCtx(ctx, "[Cron] 周榜生成失败：%v", err)
				return
			}
			logpkg.InfoCtx(ctx, "[Cron] 周榜生成完成")
		}); err != nil {
			log.Printf("定时任务注册失败（周榜）：%v", err)
		} else {
			taskRegistered = true
		}
	}

	if tvCalendarService.SyncAvailable() {
		if tvCalendarStartupSyncEnabled {
			time.AfterFunc(15*time.Second, func() {
				async.SafeGoCtx(newCronRunContext(), "cron.startupTVCalendarSync", func(ctx context.Context) {
					ctx, cancel := context.WithTimeout(ctx, tvCalendarSyncTimeout)
					defer cancel()
					count, err := tvCalendarService.SyncCalendar(ctx, tvcalendarpkg.DefaultTVCalendarWeekOffsets(), nil, false)
					if err != nil {
						logpkg.InfoCtx(ctx, "[TV Calendar] 启动补偿同步失败：%v", err)
						return
					}
					logpkg.InfoCtx(ctx, "[TV Calendar] 启动补偿同步完成，处理 %d 条记录", count)
				})
			})
		} else {
			log.Printf("[TV Calendar] 启动补偿同步已禁用")
		}

		if _, err := addCronFunc(c, tvCalendarSyncSchedule, func(ctx context.Context) {
			logpkg.InfoCtx(ctx, "[Cron] 开始同步追剧日历...")
			ctx, cancel := context.WithTimeout(ctx, tvCalendarSyncTimeout)
			defer cancel()
			count, err := tvCalendarService.SyncCalendar(ctx, tvcalendarpkg.DefaultTVCalendarWeekOffsets(), nil, false)
			if err != nil {
				logpkg.InfoCtx(ctx, "[Cron] 追剧日历同步失败：%v", err)
				return
			}
			logpkg.InfoCtx(ctx, "[Cron] 追剧日历同步完成，处理 %d 条记录", count)
		}); err != nil {
			log.Printf("定时任务注册失败（追剧日历同步）：%v", err)
		} else {
			taskRegistered = true
		}
	} else {
		log.Printf("追剧日历自动同步未启用：缺少 Emby 或 TMDB 配置")
	}

	if _, err := addCronFunc(c, "0 9 * * *", func(ctx context.Context) {
		if err := resourcepoints.RemindHiddenLibraries(ctx, db.DB, tz, notifierint.GetSharedBotNotifier()); err != nil {
			logpkg.InfoCtx(ctx, "[HiddenLibrary] 临期扫描异常 errorType=%T", err)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（隐藏库临期提醒）：%v", err)
	} else {
		taskRegistered = true
	}

	// 关闭兑换入口后仍需按期回收存量授权。
	if _, err := addCronFunc(c, "*/30 * * * *", func(ctx context.Context) {
		if err := resourcepoints.ExpireHiddenLibraries(ctx, db.DB, policyService); err != nil {
			logpkg.InfoCtx(ctx, "[HiddenLibrary] 定期回收异常 errorType=%T", err)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（隐藏库回收）：%v", err)
	} else {
		taskRegistered = true
	}

	// 遗留转存只转待核对，禁止定时任务重发外部接收请求。
	if _, err := addCronFunc(c, "* * * * *", func(ctx context.Context) {
		if err := resourcepoints.Recover(ctx, db.DB); err != nil {
			logpkg.InfoCtx(ctx, "[Submission] 恢复转存失败 errorType=%T", err)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（投稿转存恢复）：%v", err)
	} else {
		taskRegistered = true
	}

	if !taskRegistered {
		return func() {}
	}

	p115CleanupCloser := registerP115CleanupCron(c, tz)

	// device-actions-cleanup（每日凌晨 5 点，保留 90 天）
	if _, err := addCronFunc(c, "0 5 * * *", func(ctx context.Context) {
		removed, err := devicepkg.CleanupOldDeviceActions(ctx, 90)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] device-actions-cleanup 失败：%v", err)
		} else if removed > 0 {
			logpkg.InfoCtx(ctx, "[Cron] device-actions-cleanup：清理 %d 条", removed)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（device-actions-cleanup）：%v", err)
	} else {
		taskRegistered = true
	}

	// playback-rankings-cleanup（每周日凌晨 5 点，保留 90 天）
	if _, err := addCronFunc(c, "0 5 * * 0", func(ctx context.Context) {
		removed, err := playbackpkg.CleanupOldRankings(ctx, 90)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] playback-rankings-cleanup 失败：%v", err)
		} else if removed > 0 {
			logpkg.InfoCtx(ctx, "[Cron] playback-rankings-cleanup：清理 %d 条", removed)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（playback-rankings-cleanup）：%v", err)
	} else {
		taskRegistered = true
	}

	// payments-expire-pending（每 5 分钟推进 pending → expired）
	if _, err := addCronFunc(c, "@every 5m", func(ctx context.Context) {
		expired, err := paymentpkg.ExpirePendingPayments(ctx)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] payments-expire-pending 失败：%v", err)
		} else if expired > 0 {
			logpkg.InfoCtx(ctx, "[Cron] payments-expire-pending：推进 %d 条 pending → expired", expired)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（payments-expire-pending）：%v", err)
	} else {
		taskRegistered = true
	}

	// media-quality-inflight-sweep（每 30 分钟清理残留的 inflight 标记）
	if _, err := addCronFunc(c, "@every 30m", func(ctx context.Context) {
		result := db.DB.Exec(`UPDATE media_quality_caches SET "inflight_until" = NULL WHERE "inflight_until" < now() - interval '1 hour'`)
		if result.Error != nil {
			logpkg.InfoCtx(ctx, "[Cron] media-quality-inflight-sweep 失败：%v", result.Error)
		} else if result.RowsAffected > 0 {
			logpkg.InfoCtx(ctx, "[Cron] media-quality-inflight-sweep：清理 %d 条残留 inflight", result.RowsAffected)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（media-quality-inflight-sweep）：%v", err)
	}

	// tmdb-cache-gc（每日凌晨 4 点，删除超期 7 天的过期缓存）
	if _, err := addCronFunc(c, "0 4 * * *", func(ctx context.Context) {
		removed, err := tvcalendarpkg.RunTMDBCacheGC(ctx)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] tmdb-cache-gc 失败：%v", err)
		} else if removed > 0 {
			logpkg.InfoCtx(ctx, "[Cron] tmdb-cache-gc：删除 %d 条过期缓存", removed)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（tmdb-cache-gc）：%v", err)
	}

	// bot-pending-reject-cleanup（每 30 分钟清理过期的拒绝待确认记录）
	if _, err := addCronFunc(c, "@every 30m", func(ctx context.Context) {
		removed, err := telegrampkg.CleanupExpiredPendingRejects(ctx)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] bot-pending-reject-cleanup 失败：%v", err)
		} else if removed > 0 {
			logpkg.InfoCtx(ctx, "[Cron] bot-pending-reject-cleanup：清理 %d 条过期记录", removed)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（bot-pending-reject-cleanup）：%v", err)
	}

	// telegram-group-verify-expire（每 30 秒扫描并清理超时的入群网页验证记录）
	groupModerationService := telegrampkg.NewGroupModerationService()
	if _, err := addCronFunc(c, "@every 30s", func(ctx context.Context) {
		processed, err := groupModerationService.ProcessExpiredGroupVerifications(ctx)
		if err != nil {
			logpkg.InfoCtx(ctx, "[Cron] telegram-group-verify-expire 失败：%v", err)
		} else if processed > 0 {
			logpkg.InfoCtx(ctx, "[Cron] telegram-group-verify-expire：处理 %d 条超时验证", processed)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（telegram-group-verify-expire）：%v", err)
	}

	if _, err := addCronFunc(c, "@every 30s", func(ctx context.Context) {
		if _, err := groupModerationService.ProcessExpiredJoinRequests(ctx); err != nil {
			logpkg.InfoCtx(ctx, "[Cron] telegram-join-request-expire 失败 errorType=%T", err)
		}
	}); err != nil {
		log.Printf("定时任务注册失败（telegram-join-request-expire）：%v", err)
	}

	c.Start()
	if rankingCronEnabled {
		log.Printf(
			"定时任务已启用：过期检查(%s), 日榜(%s), 周榜(%s), 追剧日历(%s) (%s)",
			expiredSchedule,
			rankingDailySchedule,
			rankingWeeklySchedule,
			tvCalendarSyncSchedule,
			tzName,
		)
	} else {
		log.Printf("定时任务已启用：过期检查(%s), 追剧日历(%s) (%s)", expiredSchedule, tvCalendarSyncSchedule, tzName)
	}

	return func() {
		waitForCron(c.Stop().Done(), apiCronShutdownTimeout)
		if p115CleanupCloser != nil {
			_ = p115CleanupCloser.Close()
		}
	}
}

// registerWatchRetentionCron logs the scheduler's actual entry and next business-time run after successful registration.
// Registration does not start the scheduler; failed registration must still disable the published schedule in the caller.
func registerWatchRetentionCron(c *cron.Cron, worker *entitlementpkg.WatchRetentionWorker, now time.Time) bool {
	id, err := addCronFunc(c, worker.Schedule, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		if err := worker.Run(ctx, time.Now()); err != nil {
			logpkg.InfoCtx(ctx, "[WatchRetention] 任务未全部完成 errorType=%T", err)
		}
	})
	if err != nil {
		log.Printf("[WatchRetention] 调度注册失败 schedule=%q timezone=%s errorType=%T", worker.Schedule, worker.Location, err)
		return false
	}
	next := c.Entry(id).Schedule.Next(now.In(worker.Location))
	log.Printf("[WatchRetention] 调度注册成功 schedule=%q timezone=%s nextRun=%s", worker.Schedule, worker.Location, next.In(worker.Location).Format(time.RFC3339))
	return true
}
