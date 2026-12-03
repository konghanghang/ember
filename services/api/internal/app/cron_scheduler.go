package app

import (
	"log"
	"time"

	"github.com/robfig/cron/v3"
)

// cronLogger 将调度器 wrapper 的事件写入进程日志。
type cronLogger struct{}

// Info 记录任务因上一轮未结束而跳过等事件。
func (cronLogger) Info(msg string, keysAndValues ...interface{}) {
	log.Printf("[Cron] 调度事件 event=%s details=%v", msg, keysAndValues)
}

// Error 记录任务 panic 及其堆栈。
func (cronLogger) Error(err error, msg string, keysAndValues ...interface{}) {
	log.Printf("[Cron] 任务异常 event=%s err=%v details=%v", msg, err, keysAndValues)
}

// newCronScheduler 创建业务调度器：同一任务不重叠，单个任务 panic 不影响进程。
// Recover 必须在内层，否则 panic 会跳过 SkipIfStillRunning 的令牌归还，使任务永久被跳过。
func newCronScheduler(location *time.Location) *cron.Cron {
	logger := cronLogger{}
	return cron.New(
		cron.WithLocation(location),
		cron.WithChain(cron.SkipIfStillRunning(logger), cron.Recover(logger)),
	)
}
