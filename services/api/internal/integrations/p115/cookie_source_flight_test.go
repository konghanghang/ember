package p115

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/logging"
)

// TestSourceDirectoryConcurrentFilesShareSnapshot protects directory-level
// sharing without changing per-file uniqueness or retaining completed results.
func TestSourceDirectoryConcurrentFilesShareSnapshot(t *testing.T) {
	var paths, lists atomic.Int32
	started, release := make(chan struct{}, 8), make(chan struct{})
	adapter := newDeleteTestAdapter(t, httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/files/get_path_id" {
			paths.Add(1)
			started <- struct{}{}
			select {
			case <-release:
			case <-request.Context().Done():
				return nil, request.Context().Err()
			}
			return sourceFlightResponse(`{"state":true,"id":300}`), nil
		}
		lists.Add(1)
		return sourceFlightResponse(fmt.Sprintf(`{"state":true,"cid":300,"count":2,"offset":0,"data":[
			{"fid":789,"cid":300,"n":"01.mkv","pc":"%s","sha":"%s","s":1024},
			{"fid":790,"cid":300,"n":"02.mkv","pc":"%s","sha":"%s","s":2048}]}`,
			fixtureDownloadPickCode, fixtureSHA1, fixtureDownloadPickCode, fixtureSHA1)), nil
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	results := make(chan error, 2)
	resolve := func(name string) {
		file, err := adapter.ResolveFileByPath(ctx, fixtureCredential(), FilePathQuery{RootID: "100", RelativePath: "Season/" + name})
		if err == nil && (file == nil || file.Name != name) {
			err = fmt.Errorf("wrong file: %+v", file)
		}
		results <- err
	}
	go resolve("01.mkv")
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first request did not start")
	}
	go resolve("02.mkv")
	waitSourceFlightWaiters(t, &adapter.sourceFlights, 2)
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if paths.Load() != 1 || lists.Load() != 1 {
		t.Fatalf("concurrent snapshot: path calls=%d list calls=%d, want 1 each", paths.Load(), lists.Load())
	}
	resolve("01.mkv")
	if err := <-results; err != nil {
		t.Fatal(err)
	}
	if paths.Load() != 2 || lists.Load() != 2 {
		t.Fatal("completed snapshot was cached")
	}
}

// TestSourceDirectorySharedPaginationKeepsFileUniqueness ensures sharing a
// root snapshot preserves independent success, missing and ambiguous results.
func TestSourceDirectorySharedPaginationKeepsFileUniqueness(t *testing.T) {
	var calls atomic.Int32
	var observedTiming atomic.Pointer[sourceReadTiming]
	release := make(chan struct{})
	adapter := newDeleteTestAdapter(t, httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		timing, _ := request.Context().Value(sourceReadTimingKey{}).(*sourceReadTiming)
		observedTiming.Store(timing)
		if request.URL.Path != "/files" || request.URL.Query().Get("cid") != "100" {
			return nil, fmt.Errorf("unexpected root request")
		}
		select {
		case <-release:
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
		offset := request.URL.Query().Get("offset")
		name, id := "duplicate.mkv", "789"
		switch offset {
		case "0":
			name = "unique.mkv"
		case "1":
			id = "790"
		case "2":
			id = "791"
		default:
			return nil, fmt.Errorf("unexpected page")
		}
		return sourceFlightResponse(fmt.Sprintf(`{"state":true,"cid":100,"count":3,"offset":%s,"data":[
			{"fid":%s,"cid":100,"n":%q,"pc":"%s","sha":"%s","s":1024}]}`,
			offset, id, name, fixtureDownloadPickCode, fixtureSHA1)), nil
	}))
	adapter.sourceResolvePageSize = 1
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	results := make(chan error, 3)
	for name, wantErr := range map[string]error{"unique.mkv": nil, "duplicate.mkv": ErrSourceFileAmbiguous, "missing.mkv": ErrSourceFileNotFound} {
		go func() {
			file, err := adapter.ResolveFileByPath(ctx, fixtureCredential(), FilePathQuery{RootID: "100", RelativePath: name})
			if !errors.Is(err, wantErr) || (err == nil && (file == nil || file.Name != name)) {
				results <- fmt.Errorf("%s: file=%+v err=%v want=%v", name, file, err, wantErr)
				return
			}
			results <- nil
		}()
	}
	waitSourceFlightWaiters(t, &adapter.sourceFlights, 3)
	close(release)
	for range 3 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("shared root pagination calls=%d, want 3", calls.Load())
	}
	if timing := observedTiming.Load(); timing == nil || timing.pages != 3 || timing.parent != 0 || timing.listing <= 0 {
		t.Fatalf("root pagination timing=%+v", timing)
	}
}

// sourceFlightResponse creates a local protocol fixture without a listener or network.
func sourceFlightResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

// waitSourceFlightWaiters observes registration under the same mutex as the
// resolver, avoiding timing assumptions about when goroutines reach the group.
func waitSourceFlightWaiters(t *testing.T, group *sourceDirectoryFlights, want int) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		group.mu.Lock()
		got := 0
		for _, call := range group.calls {
			got += call.waiters
		}
		group.mu.Unlock()
		if got == want {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("flight waiters=%d, want %d", got, want)
		case <-ticker.C:
		}
	}
}

// TestSourceDirectoryWaitersCancelIndependently covers both the initiating
// request and followers, including upstream cancellation when nobody remains.
func TestSourceDirectoryWaitersCancelIndependently(t *testing.T) {
	for _, cancelLeader := range []bool{true, false} {
		t.Run(fmt.Sprintf("leader=%t", cancelLeader), func(t *testing.T) {
			var group sourceDirectoryFlights
			key := sourceDirectoryKey(fixtureCredential(), "100", "Season")
			started, release, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
			resolver := func(ctx context.Context) ([]sourceListEntry, error) {
				close(started)
				defer close(stopped)
				select {
				case <-release:
					if got := logging.TraceID(ctx); got != "first" {
						return nil, fmt.Errorf("shared traceId=%q, want first", got)
					}
					return []sourceListEntry{{File: File{ID: "789"}}}, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			leader, cancelFirst := context.WithCancel(logging.WithTraceID(context.Background(), "first"))
			follower, cancelSecond := context.WithCancel(logging.WithTraceID(context.Background(), "second"))
			defer cancelFirst()
			defer cancelSecond()
			first, second := make(chan error, 1), make(chan error, 1)
			go func() { _, err := group.do(leader, key, resolver); first <- err }()
			waitTestSignal(t, started, "resolver did not start")
			go func() { _, err := group.do(follower, key, resolver); second <- err }()
			waitSourceFlightWaiters(t, &group, 2)
			canceled, remaining := first, second
			if cancelLeader {
				cancelFirst()
			} else {
				cancelSecond()
				canceled, remaining = second, first
			}
			if err := <-canceled; !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled waiter: %v", err)
			}
			select {
			case <-stopped:
				t.Fatal("one cancellation stopped shared read")
			default:
			}
			close(release)
			if err := <-remaining; err != nil {
				t.Fatal(err)
			}
			waitSourceFlightWaiters(t, &group, 0)
		})
	}
}

// TestSourceDirectoryAllCanceledAllowsFreshFlight protects removal before a
// canceled transport finishes, and prevents that old transport deleting a retry.
func TestSourceDirectoryAllCanceledAllowsFreshFlight(t *testing.T) {
	var group sourceDirectoryFlights
	key := sourceDirectoryKey(fixtureCredential(), "100", "Season")
	oldStopped, finishOld := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	oldResult := make(chan error, 1)
	go func() {
		_, err := group.do(ctx, key, func(ctx context.Context) ([]sourceListEntry, error) {
			<-ctx.Done()
			close(oldStopped)
			<-finishOld
			return nil, ctx.Err()
		})
		oldResult <- err
	}()
	waitSourceFlightWaiters(t, &group, 1)
	group.mu.Lock()
	old := group.calls[key]
	group.mu.Unlock()
	cancel()
	if err := <-oldResult; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	waitTestSignal(t, oldStopped, "last waiter did not cancel transport")
	freshRelease, freshResult := make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := group.do(context.Background(), key, func(ctx context.Context) ([]sourceListEntry, error) {
			select {
			case <-freshRelease:
				return []sourceListEntry{{File: File{ID: "790"}}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		freshResult <- err
	}()
	waitSourceFlightWaiters(t, &group, 1)
	close(finishOld)
	waitTestSignal(t, old.done, "old flight did not finish")
	group.mu.Lock()
	fresh := group.calls[key]
	group.mu.Unlock()
	if fresh == nil || fresh == old {
		t.Fatal("old completion removed replacement flight")
	}
	close(freshRelease)
	if err := <-freshResult; err != nil {
		t.Fatal(err)
	}
}

// TestSourceDirectoryFailureAndDeadlineAreNotCached checks error fan-out,
// discarded partial results, pre-cancellation and the independent total budget.
func TestSourceDirectoryFailureAndDeadlineAreNotCached(t *testing.T) {
	group := sourceDirectoryFlights{timeout: time.Second}
	key := sourceDirectoryKey(fixtureCredential(), "100", "Season")
	release := make(chan struct{})
	var calls atomic.Int32
	results := make(chan error, 2)
	resolve := func(context.Context) ([]sourceListEntry, error) {
		calls.Add(1)
		<-release
		return []sourceListEntry{{File: File{ID: "partial"}}}, ErrProviderProtocol
	}
	for range 2 {
		go func() {
			files, err := group.do(context.Background(), key, resolve)
			if files != nil {
				err = fmt.Errorf("partial snapshot leaked")
			}
			results <- err
		}()
	}
	waitSourceFlightWaiters(t, &group, 2)
	close(release)
	for range 2 {
		if err := <-results; !errors.Is(err, ErrProviderProtocol) {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("failure was not shared")
	}
	_, _ = group.do(context.Background(), key, resolve)
	if calls.Load() != 2 {
		t.Fatal("failure was cached")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := group.do(ctx, key, resolve); !errors.Is(err, context.Canceled) || calls.Load() != 2 {
		t.Fatalf("pre-canceled request invoked resolver: %v", err)
	}
	group.timeout = 10 * time.Millisecond
	_, err := group.do(context.Background(), key, func(ctx context.Context) ([]sourceListEntry, error) {
		<-ctx.Done()
		return nil, ErrProviderUnavailable
	})
	if !errors.Is(err, ErrSourceDirectoryTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("shared budget was confused with a provider outage: %v", err)
	}
	waitSourceFlightWaiters(t, &group, 0)
}

// TestSourceDirectoryKeyIsolation ensures credential rotation, accounts and
// directory mappings never join the same in-flight operation accidentally.
func TestSourceDirectoryKeyIsolation(t *testing.T) {
	base := fixtureCredential()
	key := sourceDirectoryKey(base, "100", "Season")
	for _, field := range []string{"account", "cookie", "app", "ua", "root", "path"} {
		credential, root, path := base, "100", "Season"
		switch field {
		case "account":
			credential.AccountID += "-other"
		case "cookie":
			credential.Cookie += "; SEID=rotated-fixture"
		case "app":
			credential.AppType += "-other"
		case "ua":
			credential.UserAgent += "-other"
		case "root":
			root = "101"
		case "path":
			path = "OtherSeason"
		}
		if sourceDirectoryKey(credential, root, path) == key {
			t.Fatalf("%s did not isolate flight", field)
		}
	}
	if sourceDirectoryKey(base, "1", "23") == sourceDirectoryKey(base, "12", "3") {
		t.Fatal("key fields are not length-delimited")
	}
}

// TestSourceDirectoryFlightUpgradesBackgroundForRegularJoiner 锁定预热发起的共享目录读取在正式请求加入后
// 降为普通优先级，后续翻页与列表请求不再按后台让路。
func TestSourceDirectoryFlightUpgradesBackgroundForRegularJoiner(t *testing.T) {
	for _, joinRegular := range []bool{false, true} {
		t.Run(fmt.Sprintf("regular=%t", joinRegular), func(t *testing.T) {
			started, release := make(chan struct{}, 1), make(chan struct{})
			var listBackground atomic.Bool
			adapter := newDeleteTestAdapter(t, httpDoerFunc(func(request *http.Request) (*http.Response, error) {
				if request.URL.Path == "/files/get_path_id" {
					started <- struct{}{}
					<-release
					return sourceFlightResponse(`{"state":true,"id":300}`), nil
				}
				listBackground.Store(BackgroundDataPlane(request.Context()))
				return sourceFlightResponse(fmt.Sprintf(`{"state":true,"cid":300,"count":1,"offset":0,"data":[
					{"fid":789,"cid":300,"n":"01.mkv","pc":"%s","sha":"%s","s":1024}]}`, fixtureDownloadPickCode, fixtureSHA1)), nil
			}))
			query := FilePathQuery{RootID: "100", RelativePath: "Season/01.mkv"}
			results := make(chan error, 2)
			go func() {
				_, err := adapter.ResolveFileByPath(WithBackgroundDataPlane(context.Background()), fixtureCredential(), query)
				results <- err
			}()
			<-started
			if joinRegular {
				go func() {
					_, err := adapter.ResolveFileByPath(context.Background(), fixtureCredential(), query)
					results <- err
				}()
				waitSourceFlightWaiters(t, &adapter.sourceFlights, 2)
			}
			close(release)
			for range map[bool]int{false: 1, true: 2}[joinRegular] {
				if err := <-results; err != nil {
					t.Fatal(err)
				}
			}
			if listBackground.Load() == joinRegular {
				t.Fatalf("list request background=%t with regular joiner=%t", listBackground.Load(), joinRegular)
			}
		})
	}
}

// TestSourceDirectoryFlightRegularJoinerRetriesBackgroundYield 锁定正式请求加入时预热已因限流让路失败，
// 正式请求以自身优先级重读一次，而不是把后台让路错误当作起播失败。
func TestSourceDirectoryFlightRegularJoinerRetriesBackgroundYield(t *testing.T) {
	var group sourceDirectoryFlights
	key := sourceDirectoryKey(fixtureCredential(), "100", "Season")
	entered, release := make(chan struct{}), make(chan struct{})
	var resolves atomic.Int32
	background := make(chan error, 1)
	go func() {
		_, err := group.do(WithBackgroundDataPlane(context.Background()), key, func(context.Context) ([]sourceListEntry, error) {
			resolves.Add(1)
			close(entered)
			<-release
			return nil, ErrDataPlaneBusy
		})
		background <- err
	}()
	<-entered
	regular := make(chan error, 1)
	go func() {
		entries, err := group.do(context.Background(), key, func(ctx context.Context) ([]sourceListEntry, error) {
			resolves.Add(1)
			if BackgroundDataPlane(ctx) {
				return nil, errors.New("retry kept background priority")
			}
			return []sourceListEntry{{File: File{Name: "01.mkv"}}}, nil
		})
		if err == nil && len(entries) != 1 {
			err = errors.New("missing retried entries")
		}
		regular <- err
	}()
	waitSourceFlightWaiters(t, &group, 2)
	close(release)
	if err := <-regular; err != nil {
		t.Fatalf("regular joiner error = %v", err)
	}
	if err := <-background; !errors.Is(err, ErrDataPlaneBusy) {
		t.Fatalf("background error = %v", err)
	}
	if resolves.Load() != 2 {
		t.Fatalf("resolve calls = %d, want original plus one regular retry", resolves.Load())
	}
}

// TestSourceDirectoryFlightYieldsWhenLastRegularLeavesBeforeQueueing 锁定正式请求在下一次目录请求入队前取消时，
// 共享读取被放弃，剩余预热以 ErrDataPlaneBusy 让路结束，后续正式请求新建读取且不受影响。
func TestSourceDirectoryFlightYieldsWhenLastRegularLeavesBeforeQueueing(t *testing.T) {
	started, release := make(chan struct{}, 2), make(chan struct{})
	var lists atomic.Int32
	adapter := newDeleteTestAdapter(t, httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/files/get_path_id" {
			started <- struct{}{}
			select {
			case <-release:
			case <-request.Context().Done():
				return nil, request.Context().Err()
			}
			return sourceFlightResponse(`{"state":true,"id":300}`), nil
		}
		if err := request.Context().Err(); err != nil {
			return nil, err
		}
		lists.Add(1)
		return sourceFlightResponse(fmt.Sprintf(`{"state":true,"cid":300,"count":1,"offset":0,"data":[
			{"fid":789,"cid":300,"n":"01.mkv","pc":"%s","sha":"%s","s":1024}]}`, fixtureDownloadPickCode, fixtureSHA1)), nil
	}))
	query := FilePathQuery{RootID: "100", RelativePath: "Season/01.mkv"}
	warm := make(chan error, 1)
	go func() {
		_, err := adapter.ResolveFileByPath(WithBackgroundDataPlane(context.Background()), fixtureCredential(), query)
		warm <- err
	}()
	<-started
	regularCtx, cancelRegular := context.WithCancel(context.Background())
	regular := make(chan error, 1)
	go func() {
		_, err := adapter.ResolveFileByPath(regularCtx, fixtureCredential(), query)
		regular <- err
	}()
	waitSourceFlightWaiters(t, &adapter.sourceFlights, 2)
	cancelRegular()
	if err := <-regular; !errors.Is(err, context.Canceled) {
		t.Fatalf("regular error = %v, want canceled", err)
	}
	if err := <-warm; !errors.Is(err, ErrDataPlaneBusy) {
		t.Fatalf("warm error = %v, want background yield", err)
	}
	close(release)
	if _, err := adapter.ResolveFileByPath(context.Background(), fixtureCredential(), query); err != nil {
		t.Fatalf("later regular request error = %v", err)
	}
	if lists.Load() != 1 {
		t.Fatalf("list calls = %d, want only the later regular flight", lists.Load())
	}
}

// TestSourceDirectoryFlightReleasesQueuedRequestWhenLastRegularLeaves 锁定正式请求取消时共享读取的下一次
// 目录请求已进入普通 FIFO 的时序：放弃共享读取使该等待者出队，令牌不被预热占用。
func TestSourceDirectoryFlightReleasesQueuedRequestWhenLastRegularLeaves(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	limiter := newAccountRateLimiter(DataPlaneLimitConfig{RPS: 1, Burst: 2, MaxWait: 2 * time.Second})
	limiter.now = func() time.Time { return now }
	limiter.afterFunc = func(time.Duration, func()) func() { return func() {} }
	started, release := make(chan struct{}, 1), make(chan struct{})
	var lists atomic.Int32
	adapter := newDeleteTestAdapter(t, httpDoerFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/files/get_path_id" {
			started <- struct{}{}
			<-release
			return sourceFlightResponse(`{"state":true,"id":300}`), nil
		}
		lists.Add(1)
		return sourceFlightResponse(`{"state":true,"cid":300,"count":0,"offset":0,"data":[]}`), nil
	}))
	adapter.limiter = limiter
	uid, _ := validateCookieHTTPCredential(fixtureCredential())
	query := FilePathQuery{RootID: "100", RelativePath: "Season/01.mkv"}
	warm := make(chan error, 1)
	go func() {
		_, err := adapter.ResolveFileByPath(WithBackgroundDataPlane(context.Background()), fixtureCredential(), query)
		warm <- err
	}()
	<-started
	regularCtx, cancelRegular := context.WithCancel(context.Background())
	regular := make(chan error, 1)
	go func() {
		_, err := adapter.ResolveFileByPath(regularCtx, fixtureCredential(), query)
		regular <- err
	}()
	waitSourceFlightWaiters(t, &adapter.sourceFlights, 2)
	// 取走剩余令牌，使共享读取的下一次目录请求以普通优先级进入 FIFO。
	if err := limiter.Wait(context.Background(), uid); err != nil {
		t.Fatalf("drain token error = %v", err)
	}
	close(release)
	waitLimiterWaiters(t, limiter, uid, 1)

	cancelRegular()
	if err := <-regular; !errors.Is(err, context.Canceled) {
		t.Fatalf("regular error = %v, want canceled", err)
	}
	if err := <-warm; !errors.Is(err, ErrDataPlaneBusy) {
		t.Fatalf("warm error = %v, want background yield", err)
	}
	waitLimiterWaiters(t, limiter, uid, 0)
	now = now.Add(time.Second)
	if !limiter.tryTake(uid) {
		t.Fatal("refilled token was not returned to the bucket after the shared read was abandoned")
	}
	if lists.Load() != 0 {
		t.Fatalf("abandoned shared read still issued %d list requests", lists.Load())
	}
}

// waitLimiterWaiters 等待指定 UID 的 FIFO 等待者数量达到预期。
func waitLimiterWaiters(t *testing.T, limiter *accountRateLimiter, uid string, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		limiter.mu.Lock()
		got := 0
		if bucket := limiter.buckets[uid]; bucket != nil {
			got = bucket.waiters.Len()
		}
		limiter.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("limiter waiters = %d, want %d", got, want)
		}
		time.Sleep(time.Millisecond)
	}
}
