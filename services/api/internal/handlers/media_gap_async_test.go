package handlers

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	mediagappkg "github.com/konghang/ember/backend/internal/services/mediagap"
)

// fakeScanRecorder 模拟 advisory lock + 持久化记录，用于不连接真实 DB 的单测。
type fakeScanRecorder struct {
	mu          sync.Mutex
	busy        bool
	finishes    []models.MediaGapScanStatus
	holder      *mediagappkg.MediaGapScanLockHandleHolder
	finalizeCtx context.Context
	finalizeErr error
	done        chan struct{}
	doneOnce    sync.Once
}

func (f *fakeScanRecorder) AcquireAndRecord(ctx context.Context) (*mediagappkg.MediaGapScanLockHandleHolder, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy {
		return nil, "", mediagappkg.ErrMediaGapScanInProgress
	}
	f.busy = true
	f.holder = &mediagappkg.MediaGapScanLockHandleHolder{}
	return f.holder, "scan-fake-id", nil
}

func (f *fakeScanRecorder) FinishAndReleaseHolder(ctx context.Context, holder *mediagappkg.MediaGapScanLockHandleHolder, scanID string, status models.MediaGapScanStatus, errMsg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finishes = append(f.finishes, status)
	f.finalizeCtx = ctx
	if ctx != nil {
		f.finalizeErr = ctx.Err()
	}
	f.busy = false
	f.holder = nil
	if f.done != nil {
		f.doneOnce.Do(func() { close(f.done) })
	}
}

// waitForFinish observes the recorder boundary only. Production updates the
// manager status after this point, so tests that assert Status must also wait
// through waitForManagerIdle.
func (f *fakeScanRecorder) waitForFinish(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	if len(f.finishes) > 0 {
		f.mu.Unlock()
		return
	}
	if f.done == nil {
		f.done = make(chan struct{})
	}
	done := f.done
	f.mu.Unlock()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scan finalization")
	}
}

func (f *fakeScanRecorder) finalization() (context.Context, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.finalizeCtx, len(f.finishes), f.finalizeErr
}

// waitForManagerIdle polls the manager under its Status lock until run has
// finished both recorder finalization and the in-memory status transition.
func waitForManagerIdle(t *testing.T, manager *mediaGapScanManager) mediaGapAsyncScanStatus {
	t.Helper()
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		status := manager.Status()
		if !status.Running {
			return status
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("timed out waiting for scan manager to become idle")
		}
	}
}

func TestMediaGapScanManagerStartAndComplete(t *testing.T) {
	done := make(chan struct{})
	manager := newMediaGapScanManagerWithRecorder(func(ctx context.Context, req mediagappkg.ScanRequest) (*mediagappkg.ScanResult, error) {
		defer close(done)
		if strings.TrimSpace(req.TMDBID) != "123" {
			t.Fatalf("expected tmdbId to be passed through, got %q", req.TMDBID)
		}
		if !req.Force {
			t.Fatal("expected force flag to be passed through")
		}
		return &mediagappkg.ScanResult{
			ScannedSeries:    2,
			SkippedSeries:    0,
			ExaminedEpisodes: 8,
			Created:          3,
			Updated:          2,
			Ingested:         1,
		}, nil
	}, &fakeScanRecorder{})

	status, started := manager.Start(context.Background(), mediagappkg.ScanRequest{TMDBID: "123", Force: true})
	if !started {
		t.Fatal("expected scan to start")
	}
	if status.Status != mediaGapScanStateRunning {
		t.Fatalf("expected running status, got %s", status.Status)
	}
	if !status.Running {
		t.Fatal("expected running flag to be true")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async scan to finish")
	}
	recorder := manager.recorder.(*fakeScanRecorder)
	recorder.waitForFinish(t)

	finalStatus := waitForManagerIdle(t, manager)
	if finalStatus.Status != mediaGapScanStateSucceeded {
		t.Fatalf("expected succeeded status, got %s", finalStatus.Status)
	}
	if finalStatus.Running {
		t.Fatal("expected running flag to be false after completion")
	}
	if finalStatus.Count != 6 {
		t.Fatalf("expected count=6, got %d", finalStatus.Count)
	}
	if finalStatus.FinishedAt == nil {
		t.Fatal("expected finishedAt to be populated")
	}
}

func TestMediaGapScanManagerRejectsConcurrentStart(t *testing.T) {
	block := make(chan struct{})
	recorder := &fakeScanRecorder{}
	manager := newMediaGapScanManagerWithRecorder(func(ctx context.Context, req mediagappkg.ScanRequest) (*mediagappkg.ScanResult, error) {
		<-block
		return &mediagappkg.ScanResult{}, nil
	}, recorder)

	firstStatus, started := manager.Start(context.Background(), mediagappkg.ScanRequest{})
	if !started {
		t.Fatal("expected first scan to start")
	}

	secondStatus, started := manager.Start(context.Background(), mediagappkg.ScanRequest{TMDBID: "456"})
	if started {
		t.Fatal("expected second start to be rejected while running")
	}
	if secondStatus.ScanID != firstStatus.ScanID {
		t.Fatal("expected concurrent start to return the current scan status")
	}

	close(block)
	// 让第一次扫描结束，避免 goroutine 泄漏到下一个测试。
	recorder.waitForFinish(t)
	waitForManagerIdle(t, manager)
}

func TestMediaGapScanManagerMarksFailure(t *testing.T) {
	done := make(chan struct{})
	manager := newMediaGapScanManagerWithRecorder(func(ctx context.Context, req mediagappkg.ScanRequest) (*mediagappkg.ScanResult, error) {
		defer close(done)
		return nil, errors.New("scan failed")
	}, &fakeScanRecorder{})

	_, started := manager.Start(context.Background(), mediagappkg.ScanRequest{})
	if !started {
		t.Fatal("expected scan to start")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for failed async scan")
	}
	recorder := manager.recorder.(*fakeScanRecorder)
	recorder.waitForFinish(t)

	status := waitForManagerIdle(t, manager)
	if status.Status != mediaGapScanStateFailed {
		t.Fatalf("expected failed status, got %s", status.Status)
	}
	if status.Error != "scan failed" {
		t.Fatalf("expected error message to be preserved, got %q", status.Error)
	}
}

// 扫描和终态写入各自使用独立超时，同时保留已结束请求的链路标识。
func TestMediaGapScanManagerFinalizesWithFreshContext(t *testing.T) {
	request, cancel := context.WithCancel(logging.WithTraceID(context.Background(), "scan-trace"))
	cancel()
	done := make(chan struct{})
	recorder := &fakeScanRecorder{}
	manager := newMediaGapScanManagerWithRecorder(func(ctx context.Context, req mediagappkg.ScanRequest) (*mediagappkg.ScanResult, error) {
		defer close(done)
		if ctx.Err() != nil || logging.TraceID(ctx) != "scan-trace" {
			t.Errorf("scan context: trace=%q err=%v", logging.TraceID(ctx), ctx.Err())
		}
		return nil, nil
	}, recorder)
	_, started := manager.Start(request, mediagappkg.ScanRequest{})
	if !started {
		t.Fatal("expected scan to start")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scanFn to return")
	}
	recorder.waitForFinish(t)

	finalizeCtx, finishCount, finalizeErr := recorder.finalization()
	if finalizeCtx == nil {
		t.Fatal("recorder did not receive a finalize context")
	}
	if logging.TraceID(finalizeCtx) != "scan-trace" {
		t.Errorf("finalize trace=%q", logging.TraceID(finalizeCtx))
	}
	if finalizeErr != nil {
		t.Fatalf("finalize context must be live at call time; got err=%v", finalizeErr)
	}
	if finishCount != 1 {
		t.Fatalf("expected exactly 1 finalize call, got %d", finishCount)
	}
}

// TestMediaGapScanPanicFinalizes 验证 panic 也会释放锁、落失败终态，允许再次扫描。
func TestMediaGapScanPanicFinalizes(t *testing.T) {
	recorder := &fakeScanRecorder{}
	manager := newMediaGapScanManagerWithRecorder(func(context.Context, mediagappkg.ScanRequest) (*mediagappkg.ScanResult, error) {
		panic("private upstream detail")
	}, recorder)
	manager.Start(context.Background(), mediagappkg.ScanRequest{})
	recorder.waitForFinish(t)
	status := waitForManagerIdle(t, manager)
	if status.Status != mediaGapScanStateFailed || strings.Contains(status.Error, "private") {
		t.Fatalf("unexpected status: %+v", status)
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if recorder.busy || len(recorder.finishes) != 1 {
		t.Fatal("scan lock not released exactly once")
	}
}

// TestMediaGapScanIncompleteResults 部分失败不能冒充成功，全失败不能冒充部分成功。
func TestMediaGapScanIncompleteResults(t *testing.T) {
	for _, successes := range []int{0, 1} {
		recorder := &fakeScanRecorder{}
		manager := newMediaGapScanManagerWithRecorder(func(context.Context, mediagappkg.ScanRequest) (*mediagappkg.ScanResult, error) {
			return &mediagappkg.ScanResult{ScannedSeries: successes, SkippedSeries: 1, Failures: []mediagappkg.ScanFailure{{TmdbID: "123", Reason: "季元数据获取失败"}}}, nil
		}, recorder)
		manager.Start(context.Background(), mediagappkg.ScanRequest{})
		recorder.waitForFinish(t)
		status := waitForManagerIdle(t, manager)
		want := mediaGapScanStatePartial
		if successes == 0 {
			want = mediaGapScanStateFailed
		}
		if status.Status != want || status.SkippedSeries != 1 || len(status.Failures) != 1 {
			t.Fatalf("unexpected status: %+v", status)
		}
		recorder.mu.Lock()
		if recorder.finishes[0] != models.MediaGapScanStatusFailed {
			t.Error("incomplete scan persisted as success")
		}
		recorder.mu.Unlock()
	}
}
