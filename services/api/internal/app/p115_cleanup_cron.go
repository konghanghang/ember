package app

import (
	"context"
	"io"
	"log"
	"os"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/konghang/ember/backend/internal/db"
	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	p115accountpkg "github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/p115alert"
	"github.com/konghang/ember/backend/internal/services/p115ops"
	"github.com/konghang/ember/backend/internal/services/p115quota"
)

const (
	// p115CleanupSchedule 每天业务时区 04:00 执行 playback 容量清理。
	p115CleanupSchedule = "0 4 * * *"
	p115CleanupTimeout  = 2 * time.Hour
)

// registerP115CleanupCron 组装带 Redis 租约与告警的账号服务并注册容量清理；依赖不可用时只记日志不注册。
// 返回值需在调度器停止后关闭。
func registerP115CleanupCron(c *cron.Cron, location *time.Location) io.Closer {
	redisURL := os.Getenv("REDIS_URL")
	provider := p115integration.NewCookieProvider()
	leaseStore, leaseCloser := p115quota.NewLeaseStoreFromURL(redisURL)
	accounts, err := p115accountpkg.NewServiceWithLeaseStore(db.DB, os.Getenv("CONFIG_ENCRYPTION_KEY"), provider, leaseStore, location)
	if err != nil {
		log.Printf("[P115Cleanup] 初始化失败，未注册容量清理 errorType=%T", err)
		if leaseCloser != nil {
			_ = leaseCloser.Close()
		}
		return nil
	}
	alerts, alertCloser := p115alert.NewDispatcherFromURL(redisURL)
	accounts.SetAlertSink(alerts)
	cleanup := p115ops.NewCleanupService(accounts, provider)

	closers := multiCloser{leaseCloser, alertCloser}
	if _, err := addCronFunc(c, p115CleanupSchedule, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, p115CleanupTimeout)
		defer cancel()
		cleanup.Run(ctx)
	}); err != nil {
		log.Printf("定时任务注册失败（115 容量清理 schedule=%q）：%v", p115CleanupSchedule, err)
		_ = closers.Close()
		return nil
	}
	log.Printf("[P115Cleanup] 容量清理已注册 schedule=%q timezone=%s", p115CleanupSchedule, location)
	return closers
}
