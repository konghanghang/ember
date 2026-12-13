package p115

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
)

// SourceDirectoryResolveTimeout is the shared parent-resolve plus full-page
// listing budget. DirectPlay must give ResolveFileByPath at least this long.
const SourceDirectoryResolveTimeout = 30 * time.Second

type sourceReadTimingKey struct{}
type sourceReadTiming struct {
	parent  time.Duration
	listing time.Duration
	pages   int
}

type sourceDirectoryFlight struct {
	done     chan struct{}
	cancel   context.CancelFunc
	waiters  int
	regulars int           // Regular-priority waiters; zero means only background warm-ups remain.
	yielded  bool          // Abandoned after its last regular waiter left; remaining warm-ups yield.
	yield    chan struct{} // Closed on abandonment so remaining warm-ups return without awaiting run.
	joined   int
	entries  []sourceListEntry // Immutable after done closes; callers return individual File copies.
	err      error
	priority *dataPlanePriority
}

type sourceDirectoryFlights struct {
	mu      sync.Mutex
	calls   map[[sha256.Size]byte]*sourceDirectoryFlight
	timeout time.Duration // Test seam; production uses the fixed total budget.
}

// sourceDirectoryKey isolates accounts, exact credentials and root-relative
// directories without retaining Cookie text in the flight map or logging keys.
func sourceDirectoryKey(credential Credential, rootID, parentPath string) [sha256.Size]byte {
	hash := sha256.New()
	for _, value := range []string{credential.AccountID, credential.Cookie, credential.AppType, credential.UserAgent, rootID, parentPath} {
		_, _ = fmt.Fprintf(hash, "%d:%s", len(value), value)
	}
	var key [sha256.Size]byte
	copy(key[:], hash.Sum(nil))
	return key
}

// do shares only unfinished reads. A regular caller that receives a background
// warm-up yield retries once with its own priority instead of failing playback.
func (group *sourceDirectoryFlights) do(ctx context.Context, key [sha256.Size]byte, resolve func(context.Context) ([]sourceListEntry, error)) ([]sourceListEntry, error) {
	entries, err := group.doOnce(ctx, key, resolve)
	if errors.Is(err, ErrDataPlaneBusy) && !BackgroundDataPlane(ctx) {
		return group.doOnce(ctx, key, resolve)
	}
	return entries, err
}

// doOnce shares only unfinished reads. Each waiter owns its cancellation; the last
// departing waiter removes and cancels the call so later requests can retry.
// A regular joiner makes the flight queue normally. When the last regular
// waiter leaves before completion, the flight is canceled and removed so any
// request already waiting in the FIFO leaves the queue; remaining warm-ups get
// ErrDataPlaneBusy and later regular callers start a new flight.
func (group *sourceDirectoryFlights) doOnce(ctx context.Context, key [sha256.Size]byte, resolve func(context.Context) ([]sourceListEntry, error)) ([]sourceListEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	background := BackgroundDataPlane(ctx)
	group.mu.Lock()
	call := group.calls[key]
	if call == nil {
		if group.calls == nil {
			group.calls = make(map[[sha256.Size]byte]*sourceDirectoryFlight)
		}
		budget := group.timeout
		if budget <= 0 {
			budget = SourceDirectoryResolveTimeout
		}
		priority := &dataPlanePriority{}
		priority.background.Store(background)
		sharedCtx, cancel := context.WithTimeout(context.WithValue(context.WithoutCancel(ctx), dataPlanePriorityKey{}, priority), budget)
		call = &sourceDirectoryFlight{done: make(chan struct{}), yield: make(chan struct{}), cancel: cancel, priority: priority}
		group.calls[key] = call
		go group.run(sharedCtx, key, call, resolve)
	}
	call.waiters++
	call.joined++
	if !background {
		call.regulars++
		call.priority.background.Store(false)
	}
	group.mu.Unlock()
	defer func() {
		group.mu.Lock()
		defer group.mu.Unlock()
		call.waiters--
		if !background {
			call.regulars--
		}
		if !background && call.regulars == 0 && call.waiters > 0 && !call.finished() {
			call.yielded = true
			close(call.yield)
			if group.calls[key] == call {
				delete(group.calls, key)
			}
			call.cancel()
			return
		}
		if call.waiters == 0 {
			if group.calls[key] == call {
				delete(group.calls, key)
			}
			call.cancel()
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-call.yield:
		return nil, ErrDataPlaneBusy
	case <-call.done:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return call.entries, call.err
	}
}

// finished 报告共享读取是否已发布结果；调用方须持有 group.mu。
func (call *sourceDirectoryFlight) finished() bool {
	select {
	case <-call.done:
		return true
	default:
		return false
	}
}

// run publishes only complete snapshots and always removes the flight before
// waking waiters. A canceled older call cannot remove a replacement flight.
func (group *sourceDirectoryFlights) run(ctx context.Context, key [sha256.Size]byte, call *sourceDirectoryFlight, resolve func(context.Context) ([]sourceListEntry, error)) {
	defer call.cancel()
	started := time.Now()
	readTiming := &sourceReadTiming{}
	ctx = context.WithValue(ctx, sourceReadTimingKey{}, readTiming)
	entries, err := resolve(ctx)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// Shared listing budget is a local acceleration limit, not a 115 outage.
		err = ErrSourceDirectoryTimeout
	} else if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		entries = nil
	}
	group.mu.Lock()
	if call.yielded {
		entries, err = nil, ErrDataPlaneBusy
	}
	call.entries, call.err = entries, err
	if group.calls[key] == call {
		delete(group.calls, key)
	}
	joined := call.joined
	close(call.done)
	group.mu.Unlock()
	logging.DebugCtx(ctx, "[P115] code=source_directory_resolved shared=%t callers=%d entries=%d parentResolveMs=%d listMs=%d listPages=%d durationMs=%d success=%t",
		joined > 1, joined, len(entries), readTiming.parent.Milliseconds(), readTiming.listing.Milliseconds(), readTiming.pages,
		time.Since(started).Milliseconds(), err == nil)
}
