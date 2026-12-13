// Package async 提供火忘式后台任务的安全封装。
//
// 业务里大量"通知 Bot / 推送排行榜 / 注册成功事件"这类副作用调用，
// 不希望阻塞主流程，但裸 `go fn()` 一旦 fn panic 会直接 crash 整个 API 进程。
//
// SafeGoCtx 在独立 goroutine 中执行 fn，捕获 panic 并以结构化日志记录调用点、
// 耗时与堆栈，调用方主流程不会受影响。
package async

import (
	"context"
	"runtime/debug"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
)

// SafeGoCtx 在新 goroutine 中执行任务，继承调用方的 traceId。
// 新 goroutine 不继承调用方的取消与超时：请求结束后任务照常跑完。
// panic 日志的首行带 traceId。
func SafeGoCtx(ctx context.Context, name string, fn func(ctx context.Context)) {
	if fn == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		start := time.Now()
		defer func() {
			if r := recover(); r != nil {
				logging.InfoCtx(ctx, "[async.SafeGo] panic name=%s elapsed=%s recovered=%v\nstack=%s",
					name, time.Since(start), r, debug.Stack())
			}
		}()
		fn(ctx)
	}()
}
