package directplay

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
)

func TestServiceResolveSkipsSecondTargetSearchWhenLockUncontended(t *testing.T) {
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{}}
	store := &fakeTaskStore{}
	locker := &fakeTaskLocker{}
	service := newServiceWithDependencies(fakeAccountLoader{}, provider, store, locker)

	result, err := service.Resolve(context.Background(), fixtureResolveRequest())
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if result.Preexisting || store.beginCount != 1 {
		t.Fatalf("Resolve() preexisting=%t beginCount=%d", result.Preexisting, store.beginCount)
	}
	fields := strings.Join(result.Timing.LogFields(), " ")
	if !strings.Contains(fields, "targetSearchCalls=1") {
		t.Fatalf("uncontended cold transfer timing=%s, want targetSearchCalls=1", fields)
	}
}

func TestServiceResolveRechecksTargetSearchWhenLockWaited(t *testing.T) {
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{}, {provider.targetFile}}
	store := &fakeTaskStore{}
	locker := &fakeTaskLocker{waited: true}
	service := newServiceWithDependencies(fakeAccountLoader{}, provider, store, locker)

	result, err := service.Resolve(context.Background(), fixtureResolveRequest())
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if !result.Preexisting || store.beginCount != 0 || len(provider.uploadRequests) != 0 {
		t.Fatalf("contended reuse preexisting=%t begin=%d uploads=%d", result.Preexisting, store.beginCount, len(provider.uploadRequests))
	}
	fields := strings.Join(result.Timing.LogFields(), " ")
	if !strings.Contains(fields, "targetSearchCalls=2") {
		t.Fatalf("contended lock timing=%s, want targetSearchCalls=2", fields)
	}
}

type generationAdvancingLocker struct {
	fakeTaskLocker
	beforeAcquire func()
}

func (locker *generationAdvancingLocker) Acquire(ctx context.Context, accountID, sha1 string, size int64) (taskLock, error) {
	if locker.beforeAcquire != nil {
		locker.beforeAcquire()
	}
	return locker.fakeTaskLocker.Acquire(ctx, accountID, sha1, size)
}

func TestServiceResolveRechecksTargetSearchWhenGenerationAdvanced(t *testing.T) {
	provider := newFakeProvider()
	provider.searchResults = [][]p115integration.File{{}, {provider.targetFile}}
	store := &fakeTaskStore{}
	locker := &generationAdvancingLocker{}
	service := newServiceWithDependencies(fakeAccountLoader{}, provider, store, locker)
	locker.beforeAcquire = func() {
		service.targetGenerations.bump(targetGenerationKey{
			playbackAccountID: "playback_account",
			sha1:              directPlaySourceSHA1,
			size:              provider.sourceFile.Size,
			targetParentID:    "200000002",
		})
	}

	result, err := service.Resolve(context.Background(), fixtureResolveRequest())
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if !result.Preexisting || store.beginCount != 0 || len(provider.uploadRequests) != 0 {
		t.Fatalf("generation-advanced reuse preexisting=%t begin=%d uploads=%d", result.Preexisting, store.beginCount, len(provider.uploadRequests))
	}
	fields := strings.Join(result.Timing.LogFields(), " ")
	if !strings.Contains(fields, "targetSearchCalls=2") {
		t.Fatalf("generation-advanced timing=%s, want targetSearchCalls=2", fields)
	}
}

func TestPostgresTaskLockerReportsWaitedAccurately(t *testing.T) {
	state := &auditLockDB{waiting: make(chan struct{}, 2)}
	database := sql.OpenDB(auditConnector{state})
	defer database.Close()
	database.SetMaxOpenConns(4)

	locker := &postgresTaskLocker{database: database, pollInterval: 5 * time.Millisecond}
	first, err := locker.Acquire(context.Background(), "account", directPlaySourceSHA1, 1024)
	if err != nil {
		t.Fatalf("first Acquire() error = %v", err)
	}
	if taskLockWaited(first) {
		_ = first.Release(t.Context())
		t.Fatal("uncontended Acquire() reported waited=true")
	}

	var wg sync.WaitGroup
	wg.Add(1)
	var second taskLock
	var secondErr error
	go func() {
		defer wg.Done()
		second, secondErr = locker.Acquire(context.Background(), "account", directPlaySourceSHA1, 1024)
	}()

	time.Sleep(15 * time.Millisecond)
	if err := first.Release(t.Context()); err != nil {
		t.Fatalf("first Release() error = %v", err)
	}
	wg.Wait()
	if secondErr != nil {
		t.Fatalf("second Acquire() error = %v", secondErr)
	}
	defer func() { _ = second.Release(t.Context()) }()
	if !taskLockWaited(second) {
		t.Fatal("contended Acquire() reported waited=false")
	}
}
