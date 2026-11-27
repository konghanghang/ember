package directplay

import (
	"context"
	"sync"
)

// requestGate serializes overlapping work for an opaque key without keeping
// completed entries or allowing canceled waiters to consume a resource slot.
type requestGate struct {
	mu      sync.Mutex
	entries map[string]*requestGateEntry
}

type requestGateEntry struct {
	permit chan struct{}
	refs   int
}

// acquire returns a release function only after this caller owns the key.
func (gate *requestGate) acquire(ctx context.Context, key string) (func(), error) {
	release, _, err := gate.acquireWithWait(ctx, key)
	return release, err
}

// acquireWithWait 在 acquire 的基础上额外报告本次获取是否经历了并发等待。
func (gate *requestGate) acquireWithWait(ctx context.Context, key string) (func(), bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	gate.mu.Lock()
	if gate.entries == nil {
		gate.entries = make(map[string]*requestGateEntry)
	}
	entry := gate.entries[key]
	if entry == nil {
		entry = &requestGateEntry{permit: make(chan struct{}, 1)}
		entry.permit <- struct{}{}
		gate.entries[key] = entry
	}
	entry.refs++
	gate.mu.Unlock()
	waited := false
	select {
	case <-entry.permit:
	default:
		waited = true
		select {
		case <-ctx.Done():
			gate.forget(key, entry)
			return nil, false, ctx.Err()
		case <-entry.permit:
		}
	}
	var once sync.Once
	release := func() { once.Do(func() { entry.permit <- struct{}{}; gate.forget(key, entry) }) }
	if err := ctx.Err(); err != nil {
		release()
		return nil, false, err
	}
	return release, waited, nil
}

// forget drops idle keys after both owners and canceled waiters leave.
func (gate *requestGate) forget(key string, entry *requestGateEntry) {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	entry.refs--
	if entry.refs == 0 {
		delete(gate.entries, key)
	}
}
