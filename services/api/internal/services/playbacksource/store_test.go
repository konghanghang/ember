package playbacksource

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	redis "github.com/redis/go-redis/v9"
)

func TestRedisStorePreservesFirstTransferAcrossSubsequentReuseAndDeletesOnStop(t *testing.T) {
	server, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run() error = %v", err)
	}
	defer server.Close()

	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()

	store := NewRedisStore(client)
	ctx := context.Background()
	key := Key{EmbyUserID: "emby-u1", DeviceID: "dev-1", ItemID: "item-1"}

	if err := store.Record(ctx, key, Record{
		Source:       SourceP115Transfer,
		AccountOwner: "personal",
		AccountRef:   "fixture-ref",
		CacheHit:     false,
	}); err != nil {
		t.Fatalf("Record(transfer) error = %v", err)
	}

	// 同会话后续 Range 命中直链缓存复用，应保留 p115_transfer 主标签并更新 CacheHit。
	if err := store.Record(ctx, key, Record{
		Source:       SourceP115Reuse,
		AccountOwner: "personal",
		AccountRef:   "fixture-ref",
		CacheHit:     true,
	}); err != nil {
		t.Fatalf("Record(reuse) error = %v", err)
	}

	got, err := store.BatchGet(ctx, []Key{key, {EmbyUserID: "emby-u1", DeviceID: "dev-1", ItemID: "missing"}})
	if err != nil {
		t.Fatalf("BatchGet() error = %v", err)
	}
	record, ok := got[key]
	if !ok {
		t.Fatalf("expected key %+v to exist, got %+v", key, got)
	}
	if record.Source != SourceP115Transfer || record.AccountOwner != "personal" || !record.CacheHit {
		t.Fatalf("unexpected record: %+v", record)
	}

	// Stopped 清理后，下次重新起播命中已有文件应记录为 p115_reuse。
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := store.Record(ctx, key, Record{
		Source:       SourceP115Reuse,
		AccountOwner: "personal",
		AccountRef:   "fixture-ref",
		CacheHit:     false,
	}); err != nil {
		t.Fatalf("Record(reuse after delete) error = %v", err)
	}

	gotAfter, err := store.BatchGet(ctx, []Key{key})
	if err != nil {
		t.Fatalf("BatchGet(after) error = %v", err)
	}
	if gotAfter[key].Source != SourceP115Reuse || gotAfter[key].CacheHit {
		t.Fatalf("expected p115_reuse with CacheHit=false, got %+v", gotAfter[key])
	}
}

func TestNewRedisStoreFromURLReturnsNoopWhenEmptyOrInvalid(t *testing.T) {
	store, closer := NewRedisStoreFromURL("")
	if closer != nil {
		t.Fatalf("expected nil closer for empty url")
	}
	if _, ok := store.(NoopStore); !ok {
		t.Fatalf("expected NoopStore, got %T", store)
	}

	invalidStore, invalidCloser := NewRedisStoreFromURL("://bad-url")
	if invalidCloser != nil {
		t.Fatalf("expected nil closer for invalid url")
	}
	if _, ok := invalidStore.(NoopStore); !ok {
		t.Fatalf("expected NoopStore for invalid url, got %T", invalidStore)
	}
}

func TestSeatSourceDoesNotInheritOtherAccountTransfer(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	store := NewRedisStore(client)
	ctx := t.Context()
	key := Key{EmbyUserID: "emby-u1", DeviceID: "dev-1", ItemID: "item-1"}
	for _, tc := range []struct{ before, after, ref, want string }{
		{"current_user", "seat_host", "host-a", SourceP115Reuse},
		{"seat_host", "shared", "host-a", SourceP115Reuse},
		{"shared", "current_user", "host-a", SourceP115Reuse},
		{"seat_host", "seat_host", "host-b", SourceP115Reuse},
		{"seat_host", "seat_host", "", SourceP115Reuse},
		{"seat_host", "seat_host", "host-a", SourceP115Transfer},
	} {
		if err := store.Record(ctx, key, Record{Source: SourceP115Transfer, AccountOwner: tc.before, AccountRef: "host-a"}); err != nil {
			t.Fatal(err)
		}
		if err := store.Record(ctx, key, Record{Source: SourceP115Reuse, AccountOwner: tc.after, AccountRef: tc.ref}); err != nil {
			t.Fatal(err)
		}
		records, err := store.BatchGet(ctx, []Key{key})
		if err != nil || records[key].AccountOwner != tc.after || records[key].Source != tc.want || records[key].AccountRef != "" {
			t.Fatalf("%+v: got %+v err=%v", tc, records[key], err)
		}
	}
}
