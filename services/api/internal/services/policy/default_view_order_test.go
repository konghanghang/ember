package policy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/logging"
)

type fakeDefaultViewOrderStore struct {
	order     []string
	loadErr   error
	saved     []string
	savedBy   string
	saveCalls int
}

func (f *fakeDefaultViewOrderStore) LoadDefaultViewOrder() ([]string, error) {
	return f.order, f.loadErr
}

func (f *fakeDefaultViewOrderStore) SaveDefaultViewOrder(ids []string, updatedBy string) error {
	f.saveCalls++
	f.saved = append([]string(nil), ids...)
	f.savedBy = updatedBy
	f.order = f.saved
	return nil
}

type fakeConfigurationClient struct {
	mu        sync.Mutex
	configs   map[string]map[string]any
	readErrs  map[string]error
	writeErrs map[string]error
	written   map[string]map[string]any
}

func newFakeConfigurationClient() *fakeConfigurationClient {
	return &fakeConfigurationClient{
		configs:   map[string]map[string]any{},
		readErrs:  map[string]error{},
		writeErrs: map[string]error{},
		written:   map[string]map[string]any{},
	}
}

func (f *fakeConfigurationClient) GetUserConfigurationRaw(embyID string) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.readErrs[embyID]; err != nil {
		return nil, err
	}
	cfg, ok := f.configs[embyID]
	if !ok {
		return nil, embyint.ErrEmbyUserConfigurationMissing
	}
	return cfg, nil
}

func (f *fakeConfigurationClient) SetUserConfigurationRaw(embyID string, cfg map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.writeErrs[embyID]; err != nil {
		return err
	}
	f.written[embyID] = cfg
	return nil
}

type defaultViewOrderHarness struct {
	store   *fakeDefaultViewOrderStore
	client  *fakeConfigurationClient
	targets []ViewOrderTargetUser
	enabled map[string][]string
	pending []func()
	service *DefaultViewOrderService
}

// newDefaultViewOrderHarness 构造使用 fake 依赖的服务；后台任务先挂起，由测试显式执行。
func newDefaultViewOrderHarness() *defaultViewOrderHarness {
	h := &defaultViewOrderHarness{
		store:   &fakeDefaultViewOrderStore{},
		client:  newFakeConfigurationClient(),
		enabled: map[string][]string{},
	}
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	h.service = NewDefaultViewOrderService(DefaultViewOrderDeps{
		Store: h.store,
		ListLibraries: func() ([]MediaLibraryOption, error) {
			return []MediaLibraryOption{
				{ID: "lib_a", Name: "A", Type: "movies", ItemCount: 3},
				{ID: "lib_b", Name: "B", Type: "tvshows"},
				{ID: "lib_c", Name: "C", Type: "tvshows"},
			}, nil
		},
		NewClient: func() viewOrderConfigurationClient { return h.client },
		ResolveEnabled: func(_ context.Context, userID string, _ *string) ([]string, error) {
			return h.enabled[userID], nil
		},
		ListTargetUsers:  func() ([]ViewOrderTargetUser, error) { return h.targets, nil },
		CountTargetUsers: func() (int, error) { return len(h.targets), nil },
		Run: func(ctx context.Context, _ string, fn func(context.Context)) {
			h.pending = append(h.pending, func() { fn(context.WithoutCancel(ctx)) })
		},
		Now: func() time.Time { return now },
	})
	return h
}

func (h *defaultViewOrderHarness) runPending() {
	pending := h.pending
	h.pending = nil
	for _, fn := range pending {
		fn()
	}
}

func TestBuildUserDefaultViewOrderFiltersAndAppendsUnlisted(t *testing.T) {
	got := buildUserDefaultViewOrder(
		[]string{"lib_c", "lib_x", "lib_a"},
		[]string{"lib_a", "lib_d", "lib_c", "lib_b", "lib_d"},
	)
	want := []string{"lib_c", "lib_a", "lib_d", "lib_b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
	if got := buildUserDefaultViewOrder([]string{"lib_a"}, nil); len(got) != 0 {
		t.Fatalf("no enabled libraries must produce empty order, got %v", got)
	}
}

func TestGetDefaultViewOrderPutsSavedFirstDropsStaleAppendsNew(t *testing.T) {
	h := newDefaultViewOrderHarness()

	got, err := h.service.GetDefaultViewOrder()
	if err != nil {
		t.Fatalf("GetDefaultViewOrder error: %v", err)
	}
	if got.Configured || !reflect.DeepEqual(optionIDs(got.Libraries), []string{"lib_a", "lib_b", "lib_c"}) {
		t.Fatalf("unconfigured must list libraries in Emby order: %+v", got)
	}

	h.store.order = []string{"lib_c", "lib_deleted", "lib_a"}
	got, err = h.service.GetDefaultViewOrder()
	if err != nil {
		t.Fatalf("GetDefaultViewOrder error: %v", err)
	}
	if !got.Configured {
		t.Fatalf("expected configured")
	}
	if ids := optionIDs(got.Libraries); !reflect.DeepEqual(ids, []string{"lib_c", "lib_a", "lib_b"}) {
		t.Fatalf("unexpected order: %v", ids)
	}
	if got.Libraries[1].ItemCount != 3 || got.Libraries[1].Name != "A" {
		t.Fatalf("library fields must be preserved: %+v", got.Libraries[1])
	}
}

func TestSaveDefaultViewOrderRequiresExactPermutation(t *testing.T) {
	cases := map[string][]string{
		"missing":   {"lib_a", "lib_b"},
		"extra":     {"lib_a", "lib_b", "lib_c", "lib_d"},
		"unknown":   {"lib_a", "lib_b", "lib_x"},
		"duplicate": {"lib_a", "lib_a", "lib_b"},
		"blank":     {"lib_a", "lib_b", " "},
	}
	for name, ids := range cases {
		t.Run(name, func(t *testing.T) {
			h := newDefaultViewOrderHarness()
			if _, err := h.service.SaveDefaultViewOrder(context.Background(), ids, "admin_1"); !errors.Is(err, ErrViewOrderMismatch) {
				t.Fatalf("expected ErrViewOrderMismatch, got %v", err)
			}
			if h.store.saveCalls != 0 {
				t.Fatalf("invalid submission must not be saved")
			}
		})
	}

	h := newDefaultViewOrderHarness()
	got, err := h.service.SaveDefaultViewOrder(context.Background(), []string{" lib_b ", "lib_c", "lib_a"}, "admin_1")
	if err != nil {
		t.Fatalf("SaveDefaultViewOrder error: %v", err)
	}
	if !reflect.DeepEqual(h.store.saved, []string{"lib_b", "lib_c", "lib_a"}) || h.store.savedBy != "admin_1" {
		t.Fatalf("unexpected saved order: %v by %s", h.store.saved, h.store.savedBy)
	}
	if !got.Configured || !reflect.DeepEqual(optionIDs(got.Libraries), []string{"lib_b", "lib_c", "lib_a"}) {
		t.Fatalf("unexpected response: %+v", got)
	}
}

func TestPreviewApplyCountsTargetUsers(t *testing.T) {
	h := newDefaultViewOrderHarness()
	h.targets = []ViewOrderTargetUser{{ID: "u1", EmbyID: "e1"}, {ID: "u2", EmbyID: "e2"}}
	got, err := h.service.PreviewApply()
	if err != nil || got.AffectedUserCount != 2 {
		t.Fatalf("unexpected preview: %+v err=%v", got, err)
	}
}

func TestStartApplyRejectsWhenNotConfigured(t *testing.T) {
	h := newDefaultViewOrderHarness()
	if _, err := h.service.StartApply(context.Background()); !errors.Is(err, ErrDefaultViewOrderNotConfigured) {
		t.Fatalf("expected ErrDefaultViewOrderNotConfigured, got %v", err)
	}
	if status := h.service.ApplyStatus(); status.Status != DefaultViewOrderStatusIdle || len(h.pending) != 0 {
		t.Fatalf("status must stay idle without starting: %+v", status)
	}
}

func TestStartApplyRejectsWhileRunning(t *testing.T) {
	h := newDefaultViewOrderHarness()
	h.store.order = []string{"lib_a"}
	h.targets = []ViewOrderTargetUser{{ID: "u1", EmbyID: "e1"}}

	status, err := h.service.StartApply(context.Background())
	if err != nil {
		t.Fatalf("StartApply error: %v", err)
	}
	if status.Status != DefaultViewOrderStatusRunning || status.Total != 1 || status.StartedAt == nil {
		t.Fatalf("unexpected start status: %+v", status)
	}
	if _, err := h.service.StartApply(context.Background()); !errors.Is(err, ErrDefaultViewOrderBatchRunning) {
		t.Fatalf("expected ErrDefaultViewOrderBatchRunning, got %v", err)
	}
	if _, err := h.service.RetryFailed(context.Background()); !errors.Is(err, ErrDefaultViewOrderBatchRunning) {
		t.Fatalf("expected retry to be rejected while running, got %v", err)
	}
	if len(h.pending) != 1 {
		t.Fatalf("only one batch must be scheduled, got %d", len(h.pending))
	}
}

func TestDefaultOrderBatchKeepsTraceAfterRequestCancellation(t *testing.T) {
	h := newDefaultViewOrderHarness()
	h.store.order = []string{"lib_a"}
	h.targets = []ViewOrderTargetUser{{ID: "u1", EmbyID: "e1"}}
	var observed context.Context
	h.service.deps.ResolveEnabled = func(ctx context.Context, _ string, _ *string) ([]string, error) {
		observed = ctx
		return nil, nil
	}
	request, cancel := context.WithCancel(logging.WithTraceID(context.Background(), "trace-apply"))
	_, err := h.service.StartApply(request)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	h.runPending()
	if logging.TraceID(observed) != "trace-apply" || observed.Err() != nil {
		t.Fatal("expected batch to retain trace without request cancellation")
	}
}

func TestApplyBatchCountsSuccessAndFailures(t *testing.T) {
	h := newDefaultViewOrderHarness()
	h.store.order = []string{"lib_c", "lib_a"}
	h.targets = []ViewOrderTargetUser{
		{ID: "u_ok", Username: "ok", EmbyID: "e_ok"},
		{ID: "u_missing", Username: "missing", EmbyID: "e_missing"},
		{ID: "u_write", Username: "write", EmbyID: "e_write"},
	}
	h.enabled = map[string][]string{
		"u_ok":      {"lib_a", "lib_b", "lib_c"},
		"u_missing": {"lib_a"},
		"u_write":   {"lib_a"},
	}
	h.client.configs["e_ok"] = map[string]any{"OrderedViews": []any{"boxset_x", "lib_a"}, "SubtitleMode": "Smart"}
	h.client.configs["e_write"] = map[string]any{}
	h.client.writeErrs["e_write"] = errors.New("emby 500: " + strings.Repeat("x", 1000))

	if _, err := h.service.StartApply(context.Background()); err != nil {
		t.Fatalf("StartApply error: %v", err)
	}
	h.runPending()

	status := h.service.ApplyStatus()
	if status.Status != DefaultViewOrderStatusCompleted || status.Total != 3 || status.Completed != 3 || status.Failed != 2 || status.FinishedAt == nil {
		t.Fatalf("unexpected status: %+v", status)
	}
	if got := h.client.written["e_ok"]; !reflect.DeepEqual(got["OrderedViews"], []string{"lib_c", "lib_a", "lib_b", "boxset_x"}) || got["SubtitleMode"] != "Smart" {
		t.Fatalf("unexpected written configuration: %+v", got)
	}
	if _, wrote := h.client.written["e_missing"]; wrote {
		t.Fatalf("missing configuration must not be written")
	}
	failed := map[string]DefaultViewOrderApplyFailure{}
	for _, failure := range status.Failures {
		failed[failure.UserID] = failure
	}
	if failed["u_missing"].Username != "missing" || failed["u_write"].Username != "write" {
		t.Fatalf("unexpected failures: %+v", status.Failures)
	}
	if len([]rune(failed["u_write"].Error)) > defaultViewOrderErrorSummaryLimit+3 {
		t.Fatalf("error summary must be truncated: %d", len(failed["u_write"].Error))
	}
}

func TestRetryFailedOnlyReprocessesFailedUsersWithCurrentOrder(t *testing.T) {
	h := newDefaultViewOrderHarness()
	h.store.order = []string{"lib_a", "lib_b"}
	h.targets = []ViewOrderTargetUser{
		{ID: "u_ok", EmbyID: "e_ok"},
		{ID: "u_fail", Username: "fail", EmbyID: "e_fail"},
	}
	h.enabled = map[string][]string{"u_ok": {"lib_a", "lib_b"}, "u_fail": {"lib_a", "lib_b"}}
	h.client.configs["e_ok"] = map[string]any{}
	h.client.configs["e_fail"] = map[string]any{}
	h.client.readErrs["e_fail"] = errors.New("connection refused")

	if _, err := h.service.RetryFailed(context.Background()); !errors.Is(err, ErrDefaultViewOrderNoFailures) {
		t.Fatalf("expected ErrDefaultViewOrderNoFailures before any batch, got %v", err)
	}
	if _, err := h.service.StartApply(context.Background()); err != nil {
		t.Fatalf("StartApply error: %v", err)
	}
	h.runPending()

	delete(h.client.readErrs, "e_fail")
	delete(h.client.written, "e_ok")
	h.store.order = []string{"lib_b", "lib_a"}
	status, err := h.service.RetryFailed(context.Background())
	if err != nil {
		t.Fatalf("RetryFailed error: %v", err)
	}
	if status.Total != 1 || status.Status != DefaultViewOrderStatusRunning {
		t.Fatalf("unexpected retry status: %+v", status)
	}
	h.runPending()

	if _, wrote := h.client.written["e_ok"]; wrote {
		t.Fatalf("retry must not touch previously successful users")
	}
	if got := h.client.written["e_fail"]["OrderedViews"]; !reflect.DeepEqual(got, []string{"lib_b", "lib_a"}) {
		t.Fatalf("retry must use current default order, got %v", got)
	}
	final := h.service.ApplyStatus()
	if final.Failed != 0 || final.Completed != 1 || len(final.Failures) != 0 {
		t.Fatalf("unexpected final status: %+v", final)
	}
	if _, err := h.service.RetryFailed(context.Background()); !errors.Is(err, ErrDefaultViewOrderNoFailures) {
		t.Fatalf("expected no failures after successful retry, got %v", err)
	}
}

func TestApplyToNewUserWritesDefaultOrderAndSkipsWhenUnconfigured(t *testing.T) {
	h := newDefaultViewOrderHarness()
	h.enabled["u_new"] = []string{"lib_a", "lib_b"}
	h.client.configs["e_new"] = map[string]any{"OrderedViews": []any{}}
	user := ViewOrderTargetUser{ID: "u_new", EmbyID: "e_new"}

	h.service.ApplyToNewUser(context.Background(), user)
	if len(h.client.written) != 0 {
		t.Fatalf("unconfigured default order must not write")
	}

	h.store.order = []string{"lib_c", "lib_b"}
	h.service.ApplyToNewUser(context.Background(), user)
	if got := h.client.written["e_new"]["OrderedViews"]; !reflect.DeepEqual(got, []string{"lib_b", "lib_a"}) {
		t.Fatalf("unexpected new user order: %v", got)
	}
}

func TestApplyToNewUserFailureOnlyLogs(t *testing.T) {
	h := newDefaultViewOrderHarness()
	h.store.order = []string{"lib_a"}
	h.enabled["u_new"] = []string{"lib_a"}

	h.service.ApplyToNewUser(context.Background(), ViewOrderTargetUser{ID: "u_new", EmbyID: "e_missing"})
	if len(h.client.written) != 0 {
		t.Fatalf("missing configuration must not be written")
	}
	h.store.loadErr = errors.New("db down")
	h.service.ApplyToNewUser(context.Background(), ViewOrderTargetUser{ID: "u_new", EmbyID: "e_missing"})
}

func TestDecodeDefaultViewOrder(t *testing.T) {
	got, err := decodeDefaultViewOrder(`[" lib_a ","","lib_b","lib_a"]`)
	if err != nil || !reflect.DeepEqual(got, []string{"lib_a", "lib_b"}) {
		t.Fatalf("unexpected decode: %v err=%v", got, err)
	}
	if got, err := decodeDefaultViewOrder(""); err != nil || len(got) != 0 {
		t.Fatalf("empty value must be unconfigured: %v err=%v", got, err)
	}
	if _, err := decodeDefaultViewOrder("{"); err == nil {
		t.Fatalf("invalid JSON must fail")
	}
}

func TestTelegramViewOrderResolvesBoundUser(t *testing.T) {
	client := &fakeViewOrderClient{views: threeViews(), config: map[string]any{}}
	svc := NewViewOrderServiceWithDeps(client, func(userID string) (string, error) {
		if userID != "u_tg" {
			t.Fatalf("unexpected user id %s", userID)
		}
		return "emby_1", nil
	})
	svc.resolveTelegramUserID = func(telegramID int64) (string, error) {
		if telegramID == 42 {
			return "u_tg", nil
		}
		return "", ErrTelegramNotBound
	}

	if _, err := svc.GetTelegramUserViewOrder(context.Background(), 7); !errors.Is(err, ErrTelegramNotBound) {
		t.Fatalf("expected ErrTelegramNotBound, got %v", err)
	}
	got, err := svc.GetTelegramUserViewOrder(context.Background(), 42)
	if err != nil || !reflect.DeepEqual(viewOrderIDs(got), []string{"lib_a", "lib_b", "lib_c"}) {
		t.Fatalf("unexpected telegram order: %+v err=%v", got, err)
	}
	if _, err := svc.SaveTelegramUserViewOrder(context.Background(), 42, []string{"lib_a"}); !errors.Is(err, ErrViewOrderMismatch) {
		t.Fatalf("expected mismatch, got %v", err)
	}
	if _, err := svc.SaveTelegramUserViewOrder(context.Background(), 42, []string{"lib_c", "lib_b", "lib_a"}); err != nil {
		t.Fatalf("SaveTelegramUserViewOrder error: %v", err)
	}
	if got := client.written["OrderedViews"]; !reflect.DeepEqual(got, []string{"lib_c", "lib_b", "lib_a"}) {
		t.Fatalf("unexpected written order: %v", got)
	}
}

func optionIDs(options []MediaLibraryOption) []string {
	ids := make([]string, 0, len(options))
	for _, option := range options {
		ids = append(ids, option.ID)
	}
	return ids
}

func TestApplyBatchPanicStillFinishesBatch(t *testing.T) {
	h := newDefaultViewOrderHarness()
	h.store.order = []string{"lib_a"}
	h.targets = []ViewOrderTargetUser{{ID: "u1", EmbyID: "e1"}}
	h.service.deps.ResolveEnabled = func(context.Context, string, *string) ([]string, error) { panic("boom") }

	if _, err := h.service.StartApply(context.Background()); err != nil {
		t.Fatalf("StartApply error: %v", err)
	}
	func() {
		defer func() { _ = recover() }()
		h.runPending()
	}()
	if status := h.service.ApplyStatus(); status.Status != DefaultViewOrderStatusCompleted {
		t.Fatalf("panicking batch must not stay running: %+v", status)
	}
	if _, err := h.service.StartApply(context.Background()); err != nil {
		t.Fatalf("new batch must be allowed after panic, got %v", err)
	}
}
