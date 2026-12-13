package policy

import (
	"context"
	"errors"
	"reflect"
	"testing"

	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
)

type fakeViewOrderClient struct {
	views      []embyint.EmbyLibrary
	viewsErr   error
	config     map[string]any
	configErr  error
	written    map[string]any
	writeErr   error
	writeCalls int
}

func (f *fakeViewOrderClient) GetUserViews(string) ([]embyint.EmbyLibrary, error) {
	return f.views, f.viewsErr
}

func (f *fakeViewOrderClient) GetUserConfigurationRaw(string) (map[string]any, error) {
	return f.config, f.configErr
}

func (f *fakeViewOrderClient) SetUserConfigurationRaw(_ string, cfg map[string]any) error {
	f.writeCalls++
	f.written = cfg
	return f.writeErr
}

func newViewOrderTestService(client *fakeViewOrderClient, embyID string) *ViewOrderService {
	return NewViewOrderServiceWithDeps(client, func(string) (string, error) { return embyID, nil })
}

func threeViews() []embyint.EmbyLibrary {
	return []embyint.EmbyLibrary{
		{ID: "101", Guid: "lib_a", Name: "电影", Type: "movies"},
		{ID: "102", Guid: "lib_b", Name: "剧集", Type: "tvshows"},
		{ID: "103", Guid: "lib_c", Name: "动漫", Type: "tvshows"},
	}
}

func TestGetUserViewOrderReturnsEmbyViewOrder(t *testing.T) {
	svc := newViewOrderTestService(&fakeViewOrderClient{views: threeViews()}, "emby_1")

	got, err := svc.GetUserViewOrder(context.Background(), "u_1")
	if err != nil {
		t.Fatalf("GetUserViewOrder error: %v", err)
	}
	ids := viewOrderIDs(got)
	if !reflect.DeepEqual(ids, []string{"lib_a", "lib_b", "lib_c"}) {
		t.Fatalf("unexpected order: %v", ids)
	}
	if got.Libraries[1].Name != "剧集" || got.Libraries[1].Type != "tvshows" {
		t.Fatalf("expected name/type mapped, got %+v", got.Libraries[1])
	}
}

func TestSaveUserViewOrderReplacesOnlyOrderedViewsAndKeepsHiddenEntries(t *testing.T) {
	client := &fakeViewOrderClient{
		views: threeViews(),
		config: map[string]any{
			"OrderedViews":               []any{"lib_a", "boxset_x", "lib_b"},
			"SubtitleLanguagePreference": "chi",
		},
	}
	svc := newViewOrderTestService(client, "emby_1")

	if _, err := svc.SaveUserViewOrder(context.Background(), "u_1", []string{" lib_c ", "lib_a", "lib_b"}); err != nil {
		t.Fatalf("SaveUserViewOrder error: %v", err)
	}
	if client.writeCalls != 1 {
		t.Fatalf("expected one write, got %d", client.writeCalls)
	}
	if client.written["SubtitleLanguagePreference"] != "chi" {
		t.Fatalf("unrelated configuration must be preserved: %+v", client.written)
	}
	want := []string{"lib_c", "lib_a", "lib_b", "boxset_x"}
	if got := client.written["OrderedViews"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("want OrderedViews %v, got %v", want, got)
	}
}

func TestSaveUserViewOrderDropsLegacyItemIDEntriesOfSubmittedLibraries(t *testing.T) {
	client := &fakeViewOrderClient{
		views: threeViews(),
		config: map[string]any{
			"OrderedViews": []any{"101", "boxset_x", "lib_b", "103"},
		},
	}
	svc := newViewOrderTestService(client, "emby_1")

	if _, err := svc.SaveUserViewOrder(context.Background(), "u_1", []string{"lib_c", "lib_a", "lib_b"}); err != nil {
		t.Fatalf("SaveUserViewOrder error: %v", err)
	}
	want := []string{"lib_c", "lib_a", "lib_b", "boxset_x"}
	if got := client.written["OrderedViews"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("want OrderedViews %v, got %v", want, got)
	}
}

func TestViewOrderRejectsViewsWithoutGuid(t *testing.T) {
	views := threeViews()
	views[1].Guid = ""
	client := &fakeViewOrderClient{views: views, config: map[string]any{}}
	svc := newViewOrderTestService(client, "emby_1")

	if _, err := svc.GetUserViewOrder(context.Background(), "u_1"); !errors.Is(err, ErrViewOrderUnavailable) {
		t.Fatalf("expected ErrViewOrderUnavailable on read, got %v", err)
	}
	if _, err := svc.SaveUserViewOrder(context.Background(), "u_1", []string{"lib_a", "lib_b", "lib_c"}); !errors.Is(err, ErrViewOrderUnavailable) {
		t.Fatalf("expected ErrViewOrderUnavailable on save, got %v", err)
	}
	if client.writeCalls != 0 {
		t.Fatalf("views without Guid must not be written")
	}
}

func TestSaveUserViewOrderRejectsMismatchedLibrarySet(t *testing.T) {
	cases := map[string][]string{
		"missing":   {"lib_a", "lib_b"},
		"extra":     {"lib_a", "lib_b", "lib_c", "lib_x"},
		"itemId":    {"101", "lib_b", "lib_c"},
		"duplicate": {"lib_a", "lib_a", "lib_b"},
		"blank":     {"lib_a", "", "lib_b"},
	}
	for name, ids := range cases {
		t.Run(name, func(t *testing.T) {
			client := &fakeViewOrderClient{views: threeViews(), config: map[string]any{}}
			svc := newViewOrderTestService(client, "emby_1")
			if _, err := svc.SaveUserViewOrder(context.Background(), "u_1", ids); !errors.Is(err, ErrViewOrderMismatch) {
				t.Fatalf("expected ErrViewOrderMismatch, got %v", err)
			}
			if client.writeCalls != 0 {
				t.Fatalf("mismatched order must not be written")
			}
		})
	}
}

func TestViewOrderRequiresBoundEmbyAccount(t *testing.T) {
	client := &fakeViewOrderClient{views: threeViews(), config: map[string]any{}}
	svc := newViewOrderTestService(client, "")

	if _, err := svc.GetUserViewOrder(context.Background(), "u_1"); !errors.Is(err, ErrUserEmbyNotBound) {
		t.Fatalf("expected ErrUserEmbyNotBound on read, got %v", err)
	}
	if _, err := svc.SaveUserViewOrder(context.Background(), "u_1", []string{"lib_a", "lib_b", "lib_c"}); !errors.Is(err, ErrUserEmbyNotBound) {
		t.Fatalf("expected ErrUserEmbyNotBound on save, got %v", err)
	}
}

func TestViewOrderMapsEmbyFailuresToUnavailable(t *testing.T) {
	upstream := errors.New("connection refused")
	cases := map[string]*fakeViewOrderClient{
		"views":         {viewsErr: upstream},
		"configuration": {views: threeViews(), configErr: embyint.ErrEmbyUserConfigurationMissing},
		"write":         {views: threeViews(), config: map[string]any{}, writeErr: upstream},
	}
	for name, client := range cases {
		t.Run(name, func(t *testing.T) {
			svc := newViewOrderTestService(client, "emby_1")
			_, err := svc.SaveUserViewOrder(context.Background(), "u_1", []string{"lib_a", "lib_b", "lib_c"})
			if !errors.Is(err, ErrViewOrderUnavailable) {
				t.Fatalf("expected ErrViewOrderUnavailable, got %v", err)
			}
		})
	}
}

func viewOrderIDs(order *UserViewOrder) []string {
	ids := make([]string, 0, len(order.Libraries))
	for _, library := range order.Libraries {
		ids = append(ids, library.ID)
	}
	return ids
}
