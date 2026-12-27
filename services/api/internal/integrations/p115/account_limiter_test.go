package p115

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseDataPlaneLimitConfigUsesConservativeDefaults(t *testing.T) {
	t.Setenv("P115_DATA_PLANE_RPS", "")
	t.Setenv("P115_DATA_PLANE_BURST", "")
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "")
	config := ParseDataPlaneLimitConfig()
	if config.RPS != defaultDataPlaneRPS || config.Burst != defaultDataPlaneBurst || config.MaxWait != defaultDataPlaneMaxWait {
		t.Fatalf("defaults = %+v", config)
	}
}

func TestParseDataPlaneLimitConfigAcceptsValidOverrides(t *testing.T) {
	t.Setenv("P115_DATA_PLANE_RPS", "1.5")
	t.Setenv("P115_DATA_PLANE_BURST", "3")
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "500ms")
	config := ParseDataPlaneLimitConfig()
	if config.RPS != 1.5 || config.Burst != 3 || config.MaxWait != 500*time.Millisecond {
		t.Fatalf("overrides = %+v", config)
	}
}

func TestParseDataPlaneLimitConfigKeepsDefaultsForInvalidValues(t *testing.T) {
	t.Setenv("P115_DATA_PLANE_RPS", "-1")
	t.Setenv("P115_DATA_PLANE_BURST", "nope")
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "forever")
	config := ParseDataPlaneLimitConfig()
	if config.RPS != defaultDataPlaneRPS || config.Burst != defaultDataPlaneBurst || config.MaxWait != defaultDataPlaneMaxWait {
		t.Fatalf("invalid override leaked: %+v", config)
	}
}

func TestParseDataPlaneLimitConfigRejectsNonPositiveBurstAndMaxWait(t *testing.T) {
	t.Setenv("P115_DATA_PLANE_RPS", "0")
	t.Setenv("P115_DATA_PLANE_BURST", "0")
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "0")
	config := ParseDataPlaneLimitConfig()
	if config.RPS != 0 {
		t.Fatalf("RPS 0 should disable waiting: %+v", config)
	}
	if config.Burst != defaultDataPlaneBurst {
		t.Fatalf("Burst 0 leaked as %d, want default %d", config.Burst, defaultDataPlaneBurst)
	}
	if config.MaxWait != defaultDataPlaneMaxWait {
		t.Fatalf("MaxWait 0 leaked as %s, want default %s", config.MaxWait, defaultDataPlaneMaxWait)
	}

	t.Setenv("P115_DATA_PLANE_RPS", "-0.5")
	t.Setenv("P115_DATA_PLANE_BURST", "-2")
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "-1s")
	config = ParseDataPlaneLimitConfig()
	if config.RPS != defaultDataPlaneRPS || config.Burst != defaultDataPlaneBurst || config.MaxWait != defaultDataPlaneMaxWait {
		t.Fatalf("negative override leaked: %+v", config)
	}
}

func TestParseDataPlaneLimitConfigRejectsNonFiniteRPS(t *testing.T) {
	for _, value := range []string{"Inf", "+Inf", "-Inf", "NaN", "nan"} {
		t.Setenv("P115_DATA_PLANE_RPS", value)
		t.Setenv("P115_DATA_PLANE_BURST", "")
		t.Setenv("P115_DATA_PLANE_MAX_WAIT", "")
		config := ParseDataPlaneLimitConfig()
		if config.RPS != defaultDataPlaneRPS {
			t.Fatalf("RPS %q leaked as %v, want default %v", value, config.RPS, defaultDataPlaneRPS)
		}
	}
}

func TestParseDataPlaneLimitConfigRejectsTinyRPS(t *testing.T) {
	t.Setenv("P115_DATA_PLANE_RPS", "1e-10")
	t.Setenv("P115_DATA_PLANE_BURST", "")
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "")
	config := ParseDataPlaneLimitConfig()
	if config.RPS != defaultDataPlaneRPS {
		t.Fatalf("tiny RPS leaked as %v, want default", config.RPS)
	}
}

func TestParseDataPlaneLimitConfigRejectsNegativeZeroRPS(t *testing.T) {
	for _, value := range []string{"-0", "-0.0", "-0.00"} {
		t.Setenv("P115_DATA_PLANE_RPS", value)
		t.Setenv("P115_DATA_PLANE_BURST", "")
		t.Setenv("P115_DATA_PLANE_MAX_WAIT", "")
		config := ParseDataPlaneLimitConfig()
		if config.RPS != defaultDataPlaneRPS {
			t.Fatalf("RPS %q leaked as %v, want default %v", value, config.RPS, defaultDataPlaneRPS)
		}
	}
}

func TestParseDataPlaneLimitConfigRejectsHugeBurst(t *testing.T) {
	for _, value := range []string{"1001", strconv.Itoa(math.MaxInt)} {
		t.Setenv("P115_DATA_PLANE_RPS", "")
		t.Setenv("P115_DATA_PLANE_BURST", value)
		t.Setenv("P115_DATA_PLANE_MAX_WAIT", "")
		config := ParseDataPlaneLimitConfig()
		if config.Burst != defaultDataPlaneBurst {
			t.Fatalf("Burst %q leaked as %d, want default %d", value, config.Burst, defaultDataPlaneBurst)
		}
	}
}

func TestParseDataPlaneLimitConfigAcceptsBurstUpperBound(t *testing.T) {
	t.Setenv("P115_DATA_PLANE_RPS", "")
	t.Setenv("P115_DATA_PLANE_BURST", strconv.Itoa(maxDataPlaneBurst))
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "")
	config := ParseDataPlaneLimitConfig()
	if config.Burst != maxDataPlaneBurst {
		t.Fatalf("Burst upper bound leaked as %d, want %d", config.Burst, maxDataPlaneBurst)
	}
}

func TestParseDataPlaneLimitConfigRejectsHugeRPS(t *testing.T) {
	for _, value := range []string{"100.1", "1e20", "1e308"} {
		t.Setenv("P115_DATA_PLANE_RPS", value)
		t.Setenv("P115_DATA_PLANE_BURST", "")
		t.Setenv("P115_DATA_PLANE_MAX_WAIT", "")
		config := ParseDataPlaneLimitConfig()
		if config.RPS != defaultDataPlaneRPS {
			t.Fatalf("RPS %q leaked as %v, want default %v", value, config.RPS, defaultDataPlaneRPS)
		}
	}
}

func TestParseDataPlaneLimitConfigAcceptsRPSUpperBound(t *testing.T) {
	t.Setenv("P115_DATA_PLANE_RPS", "100")
	t.Setenv("P115_DATA_PLANE_BURST", "")
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "")
	config := ParseDataPlaneLimitConfig()
	if config.RPS != maxDataPlaneRPS {
		t.Fatalf("RPS upper bound leaked as %v, want %v", config.RPS, maxDataPlaneRPS)
	}
}

func TestParseDataPlaneLimitConfigRejectsHugeMaxWait(t *testing.T) {
	for _, value := range []string{"1m1s", "2h", "2562047h"} {
		t.Setenv("P115_DATA_PLANE_RPS", "")
		t.Setenv("P115_DATA_PLANE_BURST", "")
		t.Setenv("P115_DATA_PLANE_MAX_WAIT", value)
		config := ParseDataPlaneLimitConfig()
		if config.MaxWait != defaultDataPlaneMaxWait {
			t.Fatalf("MaxWait %q leaked as %s, want default %s", value, config.MaxWait, defaultDataPlaneMaxWait)
		}
	}
}

func TestParseDataPlaneLimitConfigAcceptsMaxWaitUpperBound(t *testing.T) {
	t.Setenv("P115_DATA_PLANE_RPS", "")
	t.Setenv("P115_DATA_PLANE_BURST", "")
	t.Setenv("P115_DATA_PLANE_MAX_WAIT", "1m")
	config := ParseDataPlaneLimitConfig()
	if config.MaxWait != maxDataPlaneMaxWait {
		t.Fatalf("MaxWait upper bound leaked as %s, want %s", config.MaxWait, maxDataPlaneMaxWait)
	}
}

func TestHugeBurstFloat64DecrementIsNoOp(t *testing.T) {
	tokens := float64(math.MaxInt64)
	before := tokens
	tokens--
	if tokens != before {
		t.Fatalf("expected MaxInt64 float64 decrement to be a no-op, before=%v after=%v", before, tokens)
	}
	capped := float64(maxDataPlaneBurst)
	capped--
	if capped != float64(maxDataPlaneBurst-1) {
		t.Fatalf("capped burst decrement failed: %v", capped)
	}
}

func TestAccountRateLimiterCappedBurstStillConsumesTokens(t *testing.T) {
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: maxDataPlaneBurst, MaxWait: time.Millisecond})
	for i := 0; i < maxDataPlaneBurst; i++ {
		if err := limiter.Wait(context.Background(), "uid-burst"); err != nil {
			t.Fatalf("token %d: %v", i, err)
		}
	}
	if err := limiter.Wait(context.Background(), "uid-burst"); !errors.Is(err, ErrDataPlaneQueueLimited) {
		t.Fatalf("burst+1 = %v, want queue limit", err)
	}
}

func TestDurationFromSecondsDoesNotOverflow(t *testing.T) {
	if got := durationFromSeconds(1e10); got <= 0 {
		t.Fatalf("huge seconds overflowed to %s", got)
	}
	if got := durationFromSeconds(math.Inf(1)); got <= 0 {
		t.Fatalf("Inf seconds overflowed to %s", got)
	}
	if got := durationFromSeconds(-1); got != 0 {
		t.Fatalf("negative seconds = %s", got)
	}
}

func TestAccountRateLimiterRejectsWhenWaitExceedsMax(t *testing.T) {
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: time.Millisecond})
	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("first token: %v", err)
	}
	if err := limiter.Wait(context.Background(), "uid-1"); !errors.Is(err, ErrDataPlaneQueueLimited) || errors.Is(err, ErrProviderRateLimited) {
		t.Fatalf("second token error = %v, want local queue limit", err)
	}
	if err := limiter.Wait(context.Background(), "uid-2"); err != nil {
		t.Fatalf("other account was throttled: %v", err)
	}
}

func TestAccountRateLimiterCanceledWaitDoesNotBecomeRateLimit(t *testing.T) {
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: time.Second})
	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("first token: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !errors.Is(limiter.Wait(ctx, "uid-1"), context.Canceled) {
		t.Fatal("canceled wait lost context error")
	}
}

func TestAccountRateLimiterTinyRPSDoesNotBypassMaxWait(t *testing.T) {
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1e-10, Burst: 1, MaxWait: time.Second})
	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("burst token: %v", err)
	}
	if err := limiter.Wait(context.Background(), "uid-1"); !errors.Is(err, ErrDataPlaneQueueLimited) {
		t.Fatalf("tiny RPS error = %v, want queue limit not instant grant", err)
	}
}

func TestAccountRateLimiterCancelRestoresCapacityForNewArrival(t *testing.T) {
	clock := newManualClock(time.Unix(1_700_000_000, 0).UTC())
	limiter := newManualLimiter(clock, DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: 2 * time.Second})
	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("burst token: %v", err)
	}

	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- limiter.Wait(ctx, "uid-1") }()
		waitUntilQueued(t, limiter, "uid-1", 1)
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled waiter %d error = %v", i, err)
		}
	}

	done := make(chan error, 1)
	go func() { done <- limiter.Wait(context.Background(), "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 1)
	clock.Advance(time.Second)
	if err := <-done; err != nil {
		t.Fatalf("new request after cancels: %v", err)
	}
}

func TestAccountRateLimiterCanceledWaitersLeaveUniqueGrantSlots(t *testing.T) {
	clock := newManualClock(time.Unix(1_700_000_000, 0).UTC())
	limiter := newManualLimiter(clock, DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: 3 * time.Second})
	var grants []time.Time
	limiter.observeGrant = func(at time.Time) {
		grants = append(grants, at)
	}
	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("burst token: %v", err)
	}

	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	doneA := make(chan error, 1)
	doneB := make(chan error, 1)
	doneC := make(chan error, 1)
	go func() { doneA <- limiter.Wait(ctxA, "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 1)
	go func() { doneB <- limiter.Wait(ctxB, "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 2)

	cancelA()
	if err := <-doneA; !errors.Is(err, context.Canceled) {
		t.Fatalf("A error = %v", err)
	}
	waitUntilQueued(t, limiter, "uid-1", 1)

	go func() { doneC <- limiter.Wait(context.Background(), "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 2)

	clock.Advance(3 * time.Second)
	if err := <-doneB; err != nil {
		t.Fatalf("B error = %v", err)
	}
	if err := <-doneC; err != nil {
		t.Fatalf("C error = %v", err)
	}
	cancelB()

	delayed := grants[1:]
	assertUniqueGrantSpacing(t, delayed, time.Second)
}

func TestAccountRateLimiterStaggersQueueAndEnforcesMaxWait(t *testing.T) {
	clock := newManualClock(time.Unix(1_700_000_000, 0).UTC())
	limiter := newManualLimiter(clock, DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: 2 * time.Second})
	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("burst token: %v", err)
	}
	doneFirst := make(chan error, 1)
	doneSecond := make(chan error, 1)
	go func() { doneFirst <- limiter.Wait(context.Background(), "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 1)
	go func() { doneSecond <- limiter.Wait(context.Background(), "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 2)
	if err := limiter.Wait(context.Background(), "uid-1"); !errors.Is(err, ErrDataPlaneQueueLimited) {
		t.Fatalf("third waiter error = %v, want MaxWait reject", err)
	}
	clock.Advance(2 * time.Second)
	if err := <-doneFirst; err != nil {
		t.Fatalf("first waiter: %v", err)
	}
	if err := <-doneSecond; err != nil {
		t.Fatalf("second waiter: %v", err)
	}
}

// 固定回调顺序，分别验证截止时发牌、真正超时和取消时的令牌归属。
func TestAccountRateLimiterDeadlineBoundary(t *testing.T) {
	for _, tc := range []struct {
		name       string
		tokenFirst bool
		late       time.Duration
		wantErr    error
	}{
		{name: "deadline first"},
		{name: "token first", tokenFirst: true},
		{name: "past deadline", late: time.Nanosecond, wantErr: ErrDataPlaneQueueLimited},
		{name: "cancel at deadline", wantErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1_700_000_000, 0).UTC()
			sched := newTrackedScheduler()
			limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: time.Second})
			limiter.now = func() time.Time { return now }
			limiter.afterFunc = sched.AfterFunc
			if err := limiter.Wait(context.Background(), "uid"); err != nil {
				t.Fatal(err)
			}
			token := sched.createdCount()
			waiter, err := limiter.enqueue("uid")
			if err != nil || waiter == nil {
				t.Fatalf("enqueue: %v", err)
			}
			now = now.Add(time.Second + tc.late)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			switch {
			case tc.wantErr == context.Canceled:
				cancel()
			case tc.tokenFirst:
				sched.fireAt(token)
			default:
				sched.fireAt(token + 1)
			}
			if err := limiter.awaitWaiter(ctx, "uid", waiter); !errors.Is(err, tc.wantErr) {
				t.Fatalf("wait = %v, want %v", err, tc.wantErr)
			}
			sched.fireAt(token)
			if limiter.queuedWaiters("uid") != 0 || limiter.tryTake("uid") != (tc.wantErr != nil) {
				t.Fatal("unexpected queue or remaining token")
			}
		})
	}
}

func TestAccountRateLimiterRandomCancelKeepsGrantSpacing(t *testing.T) {
	const rps = 20.0
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: rps, Burst: 1, MaxWait: time.Second})
	var mu sync.Mutex
	var grants []time.Time
	limiter.observeGrant = func(at time.Time) {
		mu.Lock()
		grants = append(grants, at)
		mu.Unlock()
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if rand.New(rand.NewSource(seed)).Intn(2) == 0 {
				go func() {
					time.Sleep(time.Duration(rand.New(rand.NewSource(seed+99)).Intn(8)) * time.Millisecond)
					cancel()
				}()
			}
			_ = limiter.Wait(ctx, "uid-1")
		}(int64(i + 1))
	}
	close(start)
	wg.Wait()

	mu.Lock()
	got := append([]time.Time(nil), grants...)
	mu.Unlock()
	if len(got) == 0 {
		t.Fatal("random cancel granted nobody")
	}
	assertUniqueGrantSpacing(t, got, time.Duration(float64(time.Second)/rps)-2*time.Millisecond)
}

func TestAccountRateLimiterStaleTimerDoesNotReplaceSuccessor(t *testing.T) {
	sched := newTrackedScheduler()
	now := time.Unix(1_700_000_000, 0).UTC()
	var nowMu sync.Mutex
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: 5 * time.Second})
	limiter.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	limiter.afterFunc = sched.AfterFunc

	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("burst token: %v", err)
	}
	beforeWait := sched.createdCount() // Initial burst now arms idle refill cleanup.

	ctxA, cancelA := context.WithCancel(context.Background())
	doneA := make(chan error, 1)
	go func() { doneA <- limiter.Wait(ctxA, "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 1)
	if created := sched.createdCount() - beforeWait; created != 2 {
		t.Fatalf("first arm created %d timers, want token + MaxWait", created)
	}

	entered := make(chan struct{})
	released := make(chan struct{})
	sched.holdNext(entered, released)
	go sched.fireNext()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("old callback did not start")
	}

	cancelA()
	if err := <-doneA; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled waiter error = %v", err)
	}
	beforeSuccessor := sched.createdCount()

	doneB := make(chan error, 1)
	go func() { doneB <- limiter.Wait(context.Background(), "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 1)
	if created := sched.createdCount() - beforeSuccessor; created != 2 {
		t.Fatalf("re-arm created %d timers, want token + MaxWait", created)
	}
	beforeStaleCallback := sched.createdCount()

	close(released)
	sched.waitIdle(t)

	if created := sched.createdCount(); created != beforeStaleCallback {
		t.Fatalf("stale callback armed extra timer: created=%d", created)
	}
	if max := sched.maxActiveCount(); max > 2 {
		t.Fatalf("overlapping active token+deadline timers: max=%d", max)
	}
	if active := sched.activeCount(); active != 2 {
		t.Fatalf("successor timers lost: active=%d, want token + MaxWait", active)
	}

	nowMu.Lock()
	now = now.Add(time.Second)
	nowMu.Unlock()
	go sched.fireNext()
	select {
	case err := <-doneB:
		if err != nil {
			t.Fatalf("successor waiter: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("successor waiter was not granted")
	}
	sched.waitIdle(t)
	if active := sched.activeCount(); active != 1 {
		t.Fatalf("post-grant idle cleanup timers=%d, want 1", active)
	}
	nowMu.Lock()
	now = now.Add(time.Second)
	nowMu.Unlock()
	sched.fireNext()
	if active := sched.activeCount(); active != 0 {
		t.Fatalf("idle cleanup leaked timers: %d", active)
	}
}

func TestAccountRateLimiterLateTokenTimerHonorsMaxWaitDeadline(t *testing.T) {
	sched := newTrackedScheduler()
	now := time.Unix(1_700_000_000, 0).UTC()
	var nowMu sync.Mutex
	var grants atomic.Int32
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: time.Second})
	limiter.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	limiter.afterFunc = sched.AfterFunc
	limiter.observeGrant = func(time.Time) { grants.Add(1) }

	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("burst token: %v", err)
	}
	if grants.Load() != 1 {
		t.Fatalf("burst grants=%d", grants.Load())
	}
	beforeWait := sched.createdCount()

	done := make(chan error, 1)
	go func() { done <- limiter.Wait(context.Background(), "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 1)
	if created := sched.createdCount() - beforeWait; created != 2 {
		t.Fatalf("queued waiter created %d timers, want token + MaxWait", created)
	}

	sched.fireAt(beforeWait + 1)
	select {
	case err := <-done:
		if !errors.Is(err, ErrDataPlaneQueueLimited) || errors.Is(err, ErrProviderRateLimited) {
			t.Fatalf("late token error = %v, want local queue limit", err)
		}
	case <-time.After(time.Second):
		t.Fatal("MaxWait deadline did not unblock waiter")
	}
	if limiter.queuedWaiters("uid-1") != 0 {
		t.Fatal("expired waiter stayed queued")
	}
	if grants.Load() != 1 {
		t.Fatalf("expired waiter consumed a token: grants=%d", grants.Load())
	}

	sched.fireAt(beforeWait)
	sched.waitIdle(t)
	if grants.Load() != 1 {
		t.Fatalf("late token timer granted after expiry: grants=%d", grants.Load())
	}

	nowMu.Lock()
	now = now.Add(time.Second)
	nowMu.Unlock()
	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("follow-up after expiry: %v", err)
	}
	if grants.Load() != 2 {
		t.Fatalf("follow-up grants=%d, want 2", grants.Load())
	}
}

func TestAccountRateLimiterMaxWaitRaceUsesOrReturnsToken(t *testing.T) {
	sched := newTrackedScheduler()
	var grants atomic.Int32
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: time.Second})
	limiter.now = func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }
	limiter.afterFunc = sched.AfterFunc
	limiter.observeGrant = func(time.Time) { grants.Add(1) }

	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("burst token: %v", err)
	}
	beforeWait := sched.createdCount()

	done := make(chan error, 1)
	go func() { done <- limiter.Wait(context.Background(), "uid-1") }()
	waitUntilQueued(t, limiter, "uid-1", 1)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); sched.fireAt(beforeWait) }()
	go func() { defer wg.Done(); sched.fireAt(beforeWait + 1) }()
	wg.Wait()

	var err error
	select {
	case err = <-done:
	case <-time.After(time.Second):
		t.Fatal("grant/expiry race hung")
	}
	if err != nil && !errors.Is(err, ErrDataPlaneQueueLimited) {
		t.Fatalf("race error = %v", err)
	}
	got := grants.Load()
	if err == nil {
		if got != 2 {
			t.Fatalf("used token but grants=%d, want 2", got)
		}
		return
	}
	if got != 1 {
		t.Fatalf("returned token but grants=%d, want 1", got)
	}
	if limiter.queuedWaiters("uid-1") != 0 {
		t.Fatal("expired waiter remained queued after race")
	}
}

func TestMapCookieAPIStatusClassifiesBareStatuses(t *testing.T) {
	tests := []struct {
		status  int
		wantErr error
	}{
		{status: http.StatusOK, wantErr: nil},
		{status: http.StatusTooManyRequests, wantErr: ErrProviderRateLimited},
		{status: http.StatusForbidden, wantErr: ErrProviderUnavailable},
		{status: http.StatusUnauthorized, wantErr: ErrProviderUnavailable},
		{status: http.StatusServiceUnavailable, wantErr: ErrProviderUnavailable},
	}
	for _, test := range tests {
		err := mapCookieAPIStatus(test.status)
		if test.wantErr == nil {
			if err != nil {
				t.Fatalf("status %d error = %v, want nil", test.status, err)
			}
			continue
		}
		if !errors.Is(err, test.wantErr) {
			t.Fatalf("status %d error = %v, want %v", test.status, err, test.wantErr)
		}
		if errors.Is(err, ErrProviderRiskControl) {
			t.Fatalf("status %d must not map to risk control", test.status)
		}
	}
}

func TestCookieHTTPAdapterGetJSONMapsRateLimitAndBareForbidden(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr error
	}{
		{name: "too many requests", status: http.StatusTooManyRequests, wantErr: ErrProviderRateLimited},
		{name: "forbidden", status: http.StatusForbidden, wantErr: ErrProviderUnavailable},
		{name: "unavailable", status: http.StatusServiceUnavailable, wantErr: ErrProviderUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
			}))
			defer server.Close()
			adapter := newTestCookieHTTPAdapter(t, server)
			_, err := adapter.SearchBySHA1(context.Background(), fixtureCredential(), FileQuery{SHA1: fixtureSHA1, Size: 1024})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("error = %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestInitRapidUploadTakesOneTokenPerHTTPRequest(t *testing.T) {
	server := newRapidUploadServer(t, `{"status":2,"statuscode":0}`)
	defer server.Close()
	adapter := newTestRapidUploadAdapter(t, server)
	adapter.limiter = newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 2, MaxWait: time.Millisecond})
	if _, err := adapter.InitRapidUpload(context.Background(), fixtureCredential(), fixtureRapidUploadRequest()); err != nil {
		t.Fatalf("two HTTP calls exhausted three tokens: %v", err)
	}
	if _, err := adapter.SearchBySHA1(context.Background(), fixtureCredential(), FileQuery{SHA1: fixtureSHA1, Size: 1024}); !errors.Is(err, ErrDataPlaneQueueLimited) || errors.Is(err, ErrProviderRateLimited) {
		t.Fatalf("follow-up search error = %v, want local queue limit after two tokens", err)
	}
}

func TestCookieHTTPAdapterLocalQueueLimitDoesNotReach115(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"state":false}`))
	}))
	defer server.Close()
	adapter := newTestCookieHTTPAdapter(t, server)
	adapter.limiter = newAccountRateLimiter(DataPlaneLimitConfig{RPS: 2, Burst: 4, MaxWait: time.Millisecond})
	for i := 0; i < 4; i++ {
		if _, err := adapter.SearchBySHA1(context.Background(), fixtureCredential(), FileQuery{SHA1: fixtureSHA1, Size: 1024}); !errors.Is(err, ErrProviderRejected) {
			t.Fatalf("burst token %d error = %v", i, err)
		}
	}
	if _, err := adapter.SearchBySHA1(context.Background(), fixtureCredential(), FileQuery{SHA1: fixtureSHA1, Size: 1024}); !errors.Is(err, ErrDataPlaneQueueLimited) || errors.Is(err, ErrProviderRateLimited) {
		t.Fatalf("overflow error = %v, want local queue limit", err)
	}
	if calls.Load() != 4 {
		t.Fatalf("local queue reject reached 115: calls=%d", calls.Load())
	}
}

func TestCookieHTTPAdapterPacesDataPlaneCallsPerAccount(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"state":false}`))
	}))
	defer server.Close()
	adapter := newTestCookieHTTPAdapter(t, server)
	adapter.limiter = newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: time.Millisecond})
	if _, err := adapter.SearchBySHA1(context.Background(), fixtureCredential(), FileQuery{SHA1: fixtureSHA1, Size: 1024}); !errors.Is(err, ErrProviderRejected) {
		t.Fatalf("first search error = %v", err)
	}
	if _, err := adapter.SearchBySHA1(context.Background(), fixtureCredential(), FileQuery{SHA1: fixtureSHA1, Size: 1024}); !errors.Is(err, ErrDataPlaneQueueLimited) || errors.Is(err, ErrProviderRateLimited) {
		t.Fatalf("second search error = %v, want local queue limit", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("local queue reject reached 115: calls=%d", calls.Load())
	}
}

type trackedScheduler struct {
	mu          sync.Mutex
	timers      []*trackedTimer
	created     int
	active      int
	maxActive   int
	holdEnter   chan struct{}
	holdRelease chan struct{}
}

type trackedTimer struct {
	fn      func()
	stopped bool
	started bool
	done    chan struct{}
}

func newTrackedScheduler() *trackedScheduler {
	return &trackedScheduler{}
}

func (s *trackedScheduler) AfterFunc(_ time.Duration, fn func()) func() {
	s.mu.Lock()
	s.created++
	s.active++
	if s.active > s.maxActive {
		s.maxActive = s.active
	}
	timer := &trackedTimer{fn: fn, done: make(chan struct{})}
	s.timers = append(s.timers, timer)
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if !timer.stopped {
			s.active--
			timer.stopped = true
		}
		s.mu.Unlock()
	}
}

func (s *trackedScheduler) holdNext(entered, release chan struct{}) {
	s.mu.Lock()
	s.holdEnter = entered
	s.holdRelease = release
	s.mu.Unlock()
}

func (s *trackedScheduler) fireAt(index int) {
	s.mu.Lock()
	if index < 0 || index >= len(s.timers) {
		s.mu.Unlock()
		return
	}
	timer := s.timers[index]
	if timer.stopped || timer.started {
		s.mu.Unlock()
		return
	}
	timer.started = true
	s.mu.Unlock()
	timer.fn()
	s.mu.Lock()
	if !timer.stopped {
		s.active--
		timer.stopped = true
	}
	close(timer.done)
	s.mu.Unlock()
}

func (s *trackedScheduler) fireNext() {
	s.mu.Lock()
	var timer *trackedTimer
	for _, candidate := range s.timers {
		if !candidate.stopped && !candidate.started {
			timer = candidate
			timer.started = true
			break
		}
	}
	entered := s.holdEnter
	release := s.holdRelease
	if entered != nil {
		s.holdEnter = nil
		s.holdRelease = nil
	}
	s.mu.Unlock()
	if timer == nil {
		return
	}
	if entered != nil {
		close(entered)
		<-release
	}
	timer.fn()
	s.mu.Lock()
	if !timer.stopped {
		s.active--
		timer.stopped = true
	}
	close(timer.done)
	s.mu.Unlock()
}

func (s *trackedScheduler) createdCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.created
}

func (s *trackedScheduler) activeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *trackedScheduler) maxActiveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxActive
}

func (s *trackedScheduler) waitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		busy := false
		for _, timer := range s.timers {
			if timer.started && !timer.stopped {
				busy = true
				break
			}
		}
		s.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timer callback did not finish")
}

type manualClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*manualTimer
}

type manualTimer struct {
	when    time.Time
	fn      func()
	stopped bool
}

func newManualClock(now time.Time) *manualClock {
	return &manualClock{now: now}
}

func (clock *manualClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *manualClock) AfterFunc(delay time.Duration, fn func()) func() {
	clock.mu.Lock()
	timer := &manualTimer{when: clock.now.Add(delay), fn: fn}
	clock.timers = append(clock.timers, timer)
	clock.mu.Unlock()
	return func() {
		clock.mu.Lock()
		timer.stopped = true
		clock.mu.Unlock()
	}
}

func (clock *manualClock) Advance(delay time.Duration) {
	target := clock.Now().Add(delay)
	for {
		timer := clock.nextDue(target)
		if timer == nil {
			clock.mu.Lock()
			clock.now = target
			clock.mu.Unlock()
			return
		}
		clock.mu.Lock()
		clock.now = timer.when
		clock.mu.Unlock()
		timer.fn()
	}
}

func (clock *manualClock) nextDue(target time.Time) *manualTimer {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	var chosen *manualTimer
	chosenIndex := -1
	for i, timer := range clock.timers {
		if timer.stopped || timer.when.After(target) {
			continue
		}
		if chosen == nil || timer.when.Before(chosen.when) {
			chosen = timer
			chosenIndex = i
		}
	}
	if chosenIndex >= 0 {
		clock.timers = append(clock.timers[:chosenIndex], clock.timers[chosenIndex+1:]...)
	}
	return chosen
}

func newManualLimiter(clock *manualClock, config DataPlaneLimitConfig) *accountRateLimiter {
	limiter := newAccountRateLimiter(config)
	limiter.now = clock.Now
	limiter.afterFunc = clock.AfterFunc
	return limiter
}

func waitUntilQueued(t *testing.T, limiter *accountRateLimiter, accountKey string, n int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if limiter.queuedWaiters(accountKey) >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("queued waiters = %d, want >= %d", limiter.queuedWaiters(accountKey), n)
}

func assertUniqueGrantSpacing(t *testing.T, grants []time.Time, minGap time.Duration) {
	t.Helper()
	if len(grants) < 2 {
		return
	}
	sorted := append([]time.Time(nil), grants...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Before(sorted[j]) })
	for i := 1; i < len(sorted); i++ {
		gap := sorted[i].Sub(sorted[i-1])
		if gap < minGap || gap == 0 {
			t.Fatalf("grant gap %s between %s and %s, want >= %s unique slots", gap, sorted[i-1], sorted[i], minGap)
		}
	}
}

// TestAccountRateLimiterIdleRequiresFullBucketWithoutWaiters 锁定只读预热的让路条件：
// 只有该 UID 令牌桶已补满且无人排队时才视为空闲，查询本身不消耗令牌。
func TestAccountRateLimiterIdleRequiresFullBucketWithoutWaiters(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 2, Burst: 4, MaxWait: time.Second})
	limiter.now = func() time.Time { return now }
	if !limiter.idle("uid-1") {
		t.Fatal("unused account must be idle")
	}
	if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
	if limiter.idle("uid-1") {
		t.Fatal("account with a consumed token must not be idle")
	}
	if !limiter.idle("uid-2") {
		t.Fatal("other account must stay idle")
	}
	now = now.Add(400 * time.Millisecond)
	if limiter.idle("uid-1") {
		t.Fatal("partially refilled bucket must not be idle")
	}
	now = now.Add(200 * time.Millisecond)
	if !limiter.idle("uid-1") {
		t.Fatal("refilled bucket must be idle")
	}
	for i := 0; i < 4; i++ {
		if err := limiter.Wait(context.Background(), "uid-1"); err != nil {
			t.Fatalf("idle() consumed a token: Wait(%d) error = %v", i, err)
		}
	}
}

// TestBackgroundDataPlaneYieldsWithoutQueueing 复现 RPS=1/Burst=1/MaxWait=2s 下两次预热请求后
// 正式请求被拒的场景：后台请求只取现成令牌，忙时立即返回 ErrDataPlaneBusy 而不排队。
func TestBackgroundDataPlaneYieldsWithoutQueueing(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 1, MaxWait: 2 * time.Second})
	limiter.now = func() time.Time { return now }
	limiter.afterFunc = func(time.Duration, func()) func() { return func() {} }
	adapter := &CookieHTTPAdapter{limiter: limiter}
	background := WithBackgroundDataPlane(context.Background())
	if !BackgroundDataPlane(background) || BackgroundDataPlane(context.Background()) {
		t.Fatal("background marker not observable")
	}
	uid, err := validateCookieHTTPCredential(fixtureCredential())
	if err != nil {
		t.Fatal(err)
	}

	if err := adapter.waitDataPlane(background, fixtureCredential()); err != nil {
		t.Fatalf("first background request error = %v", err)
	}
	err = adapter.waitDataPlane(background, fixtureCredential())
	if !errors.Is(err, ErrDataPlaneBusy) || !errors.Is(err, ErrDataPlaneQueueLimited) || errors.Is(err, ErrProviderRateLimited) {
		t.Fatalf("second background request error = %v, want local busy yield", err)
	}
	waiter, err := limiter.enqueue(uid)
	if err != nil || waiter == nil {
		t.Fatalf("regular request after background yield waiter=%v err=%v, want queued within MaxWait", waiter != nil, err)
	}
	defer limiter.leaveQueue(uid, waiter)
	if err := adapter.waitDataPlane(background, fixtureCredential()); !errors.Is(err, ErrDataPlaneBusy) {
		t.Fatalf("background request behind a regular waiter error = %v", err)
	}
	limiter.mu.Lock()
	waiters := limiter.buckets[uid].waiters.Len()
	limiter.mu.Unlock()
	if waiters != 1 {
		t.Fatalf("queue length = %d, want only the regular waiter", waiters)
	}
}

// TestBackgroundDataPlaneYieldsAfterRegularArrives 锁定预热开始后正式请求到达时，
// 预热后续请求让出剩余令牌，不排在正式请求之前。
func TestBackgroundDataPlaneYieldsAfterRegularArrives(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 2, Burst: 2, MaxWait: 2 * time.Second})
	limiter.now = func() time.Time { return now }
	limiter.afterFunc = func(time.Duration, func()) func() { return func() {} }
	adapter := &CookieHTTPAdapter{limiter: limiter}
	background := WithBackgroundDataPlane(context.Background())
	uid, _ := validateCookieHTTPCredential(fixtureCredential())

	if err := adapter.waitDataPlane(background, fixtureCredential()); err != nil {
		t.Fatalf("warm first request error = %v", err)
	}
	if err := adapter.waitDataPlane(context.Background(), fixtureCredential()); err != nil {
		t.Fatalf("regular request error = %v", err)
	}
	if err := adapter.waitDataPlane(background, fixtureCredential()); !errors.Is(err, ErrDataPlaneBusy) {
		t.Fatalf("warm follow-up error = %v, want yield", err)
	}
	waiter, err := limiter.enqueue(uid)
	if err != nil || waiter == nil {
		t.Fatalf("regular follow-up waiter=%v err=%v", waiter != nil, err)
	}
	limiter.leaveQueue(uid, waiter)
}
