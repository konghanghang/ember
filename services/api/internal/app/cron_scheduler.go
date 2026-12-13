package app

import (
	"context"
	"time"

	logpkg "github.com/konghang/ember/backend/internal/logging"
	"github.com/robfig/cron/v3"
)

// cronLogger 将调度器 wrapper 的事件写入进程日志。
type cronLogger struct{ ctx context.Context }

// Info 记录任务因上一轮未结束而跳过等事件。
func (cronLogger) Info(msg string, keysAndValues ...interface{}) {
	logpkg.InfoCtx(newCronRunContext(), "[Cron] 调度事件 event=%s details=%v", msg, keysAndValues)
}

// Error 记录任务 panic 及其堆栈。
func (l cronLogger) Error(err error, msg string, keysAndValues ...interface{}) {
	logpkg.InfoCtx(l.ctx, "[Cron] 任务异常 event=%s err=%v details=%v", msg, err, keysAndValues)
}

// newCronRunContext 为一次定时任务运行创建带独立 traceId 的根上下文。
func newCronRunContext() context.Context {
	return logpkg.WithNewTraceID(context.Background())
}

// addCronFunc 在防重入检查内创建单轮上下文，让 panic 与任务日志共用 traceId。
// Recover 必须在内层，确保 panic 后 SkipIfStillRunning 能归还令牌。
func addCronFunc(c *cron.Cron, schedule string, run func(context.Context)) (cron.EntryID, error) {
	return c.AddFunc(schedule, func() {
		ctx := newCronRunContext()
		job := cron.FuncJob(func() { run(ctx) })
		cron.Recover(cronLogger{ctx: ctx})(job).Run()
	})
}

func newCronScheduler(location *time.Location) *cron.Cron {
	return cron.New(
		cron.WithLocation(location),
		cron.WithChain(cron.SkipIfStillRunning(cronLogger{})),
	)
}
