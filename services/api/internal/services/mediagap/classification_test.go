package mediagap

import (
	"encoding/json"
	"testing"

	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
)

func TestClassifyGap(t *testing.T) {
	first := embyEpisodeItem{ID: "ep", Path: "fixture", ParentIndexNumber: 1, IndexNumber: 1, RunTimeTicks: 36000000000, MediaSources: []embyint.EmbyMediaSource{{}}}
	for _, tt := range []struct {
		name   string
		count  int
		change func(*embyEpisodeItem)
		want   string
	}{
		{"threshold", 20, nil, "COMPILATION"},
		{"short", 20, func(e *embyEpisodeItem) { e.RunTimeTicks-- }, "TAIL"},
		{"too few", 19, nil, "TAIL"},
		{"multiple versions", 30, func(e *embyEpisodeItem) { e.MediaSources = append(e.MediaSources, embyint.EmbyMediaSource{}) }, "TAIL"},
		{"unknown versions", 30, func(e *embyEpisodeItem) { e.MediaSources = nil }, "TAIL"},
		{"range", 30, func(e *embyEpisodeItem) { e.IndexNumberEnd = 2 }, "TAIL"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			item := first
			if tt.change != nil {
				tt.change(&item)
			}
			inv := newInventory()
			inv.add(item, "a")
			gap := models.MediaGap{Season: 1, Episode: 3, AiredCount: tt.count}
			inv.classify(&gap)
			if gap.Category != tt.want {
				t.Fatalf("%+v", gap)
			}
			gap.ReviewDecision = "RESTORE"
			inv.classify(&gap)
			if gap.Category != "TAIL" {
				t.Fatalf("restore lost: %+v", gap)
			}
		})
	}
}

func TestNumberingRequiresMatchingEpisodeIdentity(t *testing.T) {
	inv := newInventory()
	for _, s := range []int{1, 2} {
		inv.add(embyEpisodeItem{ParentIndexNumber: s, IndexNumber: 5, Path: "file", ProviderIDs: map[string]string{"Tmdb": "123"}}, "s")
	}
	g := models.MediaGap{Season: 1, Episode: 4}
	inv.classify(&g)
	if g.Category != "MIDDLE" || g.InventoryCount != 1 || g.MaxEpisode != 5 {
		t.Fatal(g)
	}
	g.EpisodeTmdbID = 123
	inv.classify(&g)
	if g.Category != "NUMBERING" || g.CategoryReason == "" {
		t.Fatal(g)
	}
}

func TestReviewTracksEvidence(t *testing.T) {
	inv := newInventory()
	inv.add(embyEpisodeItem{ParentIndexNumber: 1, IndexNumber: 1, Path: "file", ProviderIDs: map[string]string{"Tmdb": "42"}}, "s")
	gap := models.MediaGap{Season: 1, Episode: 2, EpisodeTmdbID: 42}
	inv.classify(&gap)
	gap.ReviewDecision = "RESTORE"
	inv.classify(&gap)
	if gap.Category != "TAIL" || gap.ReviewDecision != "RESTORE" {
		t.Fatal(gap)
	}
	inv.positions[42] = "S02E01"
	inv.classify(&gap)
	if gap.Category != "NUMBERING" || gap.ReviewDecision != "" {
		t.Fatal(gap)
	}
	gap.ReviewDecision = "CONFIRM"
	inv.classify(&gap)
	if gap.ReviewDecision != "CONFIRM" {
		t.Fatal(gap)
	}
	delete(inv.positions, 42)
	inv.classify(&gap)
	if gap.Category != "TAIL" || gap.ReviewDecision != "" {
		t.Fatal(gap)
	}
}

func TestNoStockSeasonClearsStaleInventory(t *testing.T) {
	g := models.MediaGap{Season: 2, Episode: 3, Category: "REVIEW", CategoryReason: "Emby 中未找到该剧", MaxEpisode: 5, InventoryCount: 1}
	newInventory().classify(&g)
	if g.Category != "" || g.MaxEpisode != 0 || g.InventoryCount != 0 || g.CategoryReason != "" {
		t.Fatal(g)
	}
}

func TestCollectAiredUsesDistinctEpisodesBeforeToday(t *testing.T) {
	inv := newInventory()
	inv.add(embyEpisodeItem{ParentIndexNumber: 1, IndexNumber: 1, Path: "file"}, "a")
	var detail tmdbSeasonResponse
	err := json.Unmarshal([]byte(`{"episodes":[{"episode_number":1,"air_date":"2026-12-20"},{"episode_number":20,"id":22,"air_date":"2026-12-21"},{"episode_number":20,"id":22,"air_date":"2026-12-21"},{"episode_number":21,"air_date":"2026-12-22"}]}`), &detail)
	if err != nil {
		t.Fatal(err)
	}
	today, _ := parseTMDBAirDate("2026-12-22")
	missing := map[string]scanCandidate{}
	examined := inv.collectAired(missing, &detail, 1, "demo", today)
	if examined != 2 || len(missing) != 1 || missing[buildEpisodeKey(1, 20)].EpisodeTmdbID != 22 || inv.seasons[1].airedThrough != 20 || inv.seasons[1].airedCount != 2 {
		t.Fatalf("examined=%d missing=%v", examined, missing)
	}
}
