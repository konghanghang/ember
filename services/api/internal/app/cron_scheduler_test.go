package app

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
)

// wrappedCronJob 返回经调度器真实 chain 包装后的任务，不启动定时器。
func wrappedCronJob(t *testing.T, fn func()) cron.Job {
	t.Helper()
	scheduler := newCronScheduler(time.UTC)
	if _, err := scheduler.AddFunc("@every 1h", fn); err != nil {
		t.Fatalf("AddFunc(): %v", err)
	}
	return scheduler.Entries()[0].WrappedJob
}

// TestCronSchedulerRecoversPanicAndKeepsRunning 保护进程不因任务 panic 退出，且该任务后续仍可触发。
func TestCronSchedulerRecoversPanicAndKeepsRunning(t *testing.T) {
	var runs int32
	job := wrappedCronJob(t, func() {
		if atomic.AddInt32(&runs, 1) == 1 {
			panic("boom")
		}
	})
	job.Run()
	job.Run()
	if got := atomic.LoadInt32(&runs); got != 2 {
		t.Fatalf("runs=%d, want 2", got)
	}
}

// TestCronSchedulerSkipsOverlappingRun 保护同一任务不会并发执行。
func TestCronSchedulerSkipsOverlappingRun(t *testing.T) {
	var runs int32
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	job := wrappedCronJob(t, func() {
		if atomic.AddInt32(&runs, 1) == 1 {
			close(started)
			<-release
		}
	})
	go func() {
		defer close(done)
		job.Run()
	}()
	<-started
	job.Run()
	if got := atomic.LoadInt32(&runs); got != 1 {
		t.Fatalf("overlapping runs=%d, want 1", got)
	}
	close(release)
	<-done
	job.Run()
	if got := atomic.LoadInt32(&runs); got != 2 {
		t.Fatalf("runs after release=%d, want 2", got)
	}
}
