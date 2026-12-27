package mediagap

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/konghang/ember/backend/internal/common/tmdbcache"
	"github.com/konghang/ember/backend/internal/models"
)

type inventoryClient func(map[string]string) string

func (c inventoryClient) GetWithAPIKey(_ string, q map[string]string) ([]byte, error) {
	return []byte(c(q)), nil
}

func TestWebhookRangeRequiresMatchingPhysicalItem(t *testing.T) {
	const page = `{"TotalRecordCount":1,"Items":[{"Id":"episode","SeriesId":"series","ParentIndexNumber":8,"IndexNumber":11,"IndexNumberEnd":12,"Path":"/show/S08E11-E12.strm"}]}`
	p := WebhookIngestPayload{SeriesID: "series", Season: 8, Episode: 11, EmbyItemID: "episode", ItemPath: "/show/S08E11-E12.strm"}
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"verified", page, 12},
		{"incomplete", `{"Items":[]}`, 11},
		{"other series", strings.Replace(page, "series", "other", 1), 11},
		{"moved", strings.Replace(page, "/show", "/other", 1), 11},
		{"virtual", strings.Replace(page, `"Id":`, `"LocationType":"Virtual","Id":`, 1), 11},
		{"no end", strings.Replace(page, `"IndexNumberEnd":12,`, "", 1), 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := Service{embyService: inventoryClient(func(q map[string]string) string {
				if q["Ids"] != "episode" || q["IncludeItemTypes"] != "Episode" || !strings.Contains(q["Fields"], "IndexNumberEnd") {
					t.Fatalf("query=%v", q)
				}
				return tc.body
			})}
			if got := svc.webhookEpisodeEnd(context.Background(), p); got != tc.want {
				t.Fatalf("got %d want %d", got, tc.want)
			}
		})
	}
	// 单集及已明确给出末集的事件均无需外部查询。
	for end, want := range map[int]int{10: 11, 11: 11, 12: 12} {
		p.EpisodeEnd = end
		if got := (&Service{}).webhookEpisodeEnd(context.Background(), p); got != want {
			t.Fatalf("end=%d got %d", end, got)
		}
	}
	p.EpisodeEnd = 0
	p.ItemPath = "/show/S08E11.strm"
	if got := (&Service{}).webhookEpisodeEnd(context.Background(), p); got != 11 {
		t.Fatalf("got %d", got)
	}
	p.SeriesID = ""
	p.EpisodeEnd = 12
	if got := (&Service{}).webhookEpisodeEnd(context.Background(), p); got != 11 {
		t.Fatalf("unconfirmed series expanded to %d", got)
	}
}

func TestReconcileEndedWhenContinuingEmpty(t *testing.T) {
	mock := newGapSQLMock(t)
	mock.ExpectQuery(`SELECT .*FROM "media_gaps"`).WillReturnRows(sqlmock.NewRows([]string{"tmdb_id"}).AddRow("9"))
	mock.ExpectQuery(`SELECT .*FROM "media_gaps"`).WillReturnRows(sqlmock.NewRows([]string{"id", "tmdb_id", "season", "episode", "status", "emby_series_id"}).AddRow("gap", "9", 1, 3, "MISSING", "old"))
	mock.ExpectExec(`UPDATE "media_gaps" SET .*"ingested_at"=COALESCE.* WHERE id = .* AND status`).WillReturnResult(sqlmock.NewResult(0, 1))
	svc := &Service{embyService: inventoryClient(func(q map[string]string) string {
		if q["AnyProviderIdEquals"] == "Tmdb.9" {
			return `{"Items":[{"Id":"new","ProviderIds":{"Tmdb":"9"},"Status":"Ended"}],"TotalRecordCount":1}`
		}
		if q["ParentId"] == "new" {
			return `{"Items":[{"Id":"e","Path":"movie","ParentIndexNumber":1,"IndexNumber":2,"IndexNumberEnd":3}],"TotalRecordCount":1}`
		}
		return `{"Items":[],"TotalRecordCount":0}`
	})}
	result, err := svc.scanLibrary(context.Background(), ScanRequest{}, time.Now(), time.Now())
	if err != nil || result.SeriesNotFound || result.Ingested != 1 || result.Created != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestIncompleteEmbyPagesCannotProveAbsence(t *testing.T) {
	for _, page := range []string{`{}`, `{"Items":[],"TotalRecordCount":1}`, `{"Items":null,"TotalRecordCount":0}`, `{"Items":[{"Id":"e"}],"TotalRecordCount":2}`} {
		client := inventoryClient(func(q map[string]string) string { return page })
		if _, err := readItems[embyEpisodeItem](context.Background(), client, map[string]string{}); err == nil {
			t.Fatalf("accepted %s", page)
		}
	}
}

func TestTargetedMissingOnlyMarksMatchingOpenGaps(t *testing.T) {
	mock := newGapSQLMock(t)
	mock.ExpectExec(`UPDATE "media_gaps" SET .*"category"=.* WHERE tmdb_id = .* AND status IN`).WillReturnResult(sqlmock.NewResult(0, 2))
	svc := &Service{embyService: inventoryClient(func(q map[string]string) string {
		if q["AnyProviderIdEquals"] != "Tmdb.12" {
			t.Fatalf("unexpected query %v", q)
		}
		return `{"Items":[],"TotalRecordCount":0}`
	})}
	result, err := svc.scanLibrary(context.Background(), ScanRequest{TMDBID: "12"}, time.Now(), time.Now())
	if err != nil || !result.SeriesNotFound || result.Updated != 2 || result.Created != 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestSeriesNotFoundRequiresCompleteTargetedLookup(t *testing.T) {
	mock := newGapSQLMock(t)
	page := `{"Items":[],"TotalRecordCount":1}`
	svc := Service{embyService: inventoryClient(func(map[string]string) string { return page })}
	at := time.Now()
	request := ScanRequest{TMDBID: "12", Force: true}
	if result, err := svc.scanLibrary(t.Context(), request, at, at); err == nil || result != nil {
		t.Fatalf("incomplete lookup result=%+v err=%v", result, err)
	}
	page = `{"Items":[],"TotalRecordCount":0}`
	mock.ExpectExec(`UPDATE "media_gaps" SET .* WHERE tmdb_id = .* AND status IN`).WillReturnResult(sqlmock.NewResult(0, 0))
	if result, err := svc.scanLibrary(t.Context(), request, at, at); err != nil || !result.SeriesNotFound || result.SkippedSeries != 0 || result.Updated != 0 {
		t.Fatalf("no existing gaps result=%+v err=%v", result, err)
	}
	mock.ExpectQuery(`SELECT DISTINCT .*FROM "media_gaps"`).WillReturnRows(sqlmock.NewRows([]string{"tmdb_id"}))
	if result, err := svc.scanLibrary(t.Context(), ScanRequest{}, at, at); err != nil || result.SeriesNotFound {
		t.Fatalf("empty library result=%+v err=%v", result, err)
	}
}

// 已完结剧定向发现仍只扫描激活季。已入库的人工忽略集不核销，其他已播缺集正常建单。
func TestTargetedScanRefreshesEndedSeries(t *testing.T) {
	mock := newGapSQLMock(t)
	mock.ExpectExec(`INSERT INTO "tmdb_cache"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT .* FROM "media_gaps"`).WillReturnRows(sqlmock.NewRows([]string{"id", "tmdb_id", "season", "episode", "status"}).AddRow("g", "7", 1, 1, "IGNORED"))
	mock.ExpectExec(`INSERT INTO "tmdb_cache"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO "media_gaps"`).WillReturnResult(sqlmock.NewResult(0, 1))
	svc := Service{tmdbCache: tmdbcache.NewStore(), embyService: inventoryClient(func(q map[string]string) string {
		if q["AnyProviderIdEquals"] == "Tmdb.7" {
			return `{"Items":[{"Id":"a","Status":"Ended","ProviderIds":{"Tmdb":"7"}}],"TotalRecordCount":1}`
		}
		if q["ParentId"] != "a" {
			t.Fatalf("unexpected scope: %v", q)
		}
		return `{"Items":[{"Id":"ep1","ParentIndexNumber":1,"IndexNumber":1,"Path":"fixture"}],"TotalRecordCount":1}`
	})}
	svc.httpClient = &http.Client{Transport: gapRoundTripper(func(r *http.Request) (*http.Response, error) {
		body := `{"seasons":[{"season_number":1},{"season_number":2}]}`
		switch {
		case strings.HasSuffix(r.URL.Path, "/tv/7/season/1"):
			body = `{"episodes":[{"episode_number":1,"air_date":"2010-01-01"},{"episode_number":2,"air_date":"2010-02-01"}]}`
		case !strings.HasSuffix(r.URL.Path, "/tv/7"):
			t.Fatalf("unexpected TMDB path: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	at := time.Now()
	result, err := svc.scanLibrary(t.Context(), ScanRequest{TMDBID: "7", Force: true}, at, at)
	if err != nil || result.SeriesNotFound || result.ScannedSeries != 1 || result.ExaminedEpisodes != 2 || result.Created != 1 || result.Ingested != 0 {
		t.Fatalf("targeted scan result=%+v err=%v", result, err)
	}
}

func TestInventoryCombinesSeriesAndContinuesShortPages(t *testing.T) {
	svc := Service{embyService: inventoryClient(func(q map[string]string) string {
		if q["ParentId"] == "b" {
			return `{"Items":[{"Id":"3","Path":"third","ParentIndexNumber":1,"IndexNumber":3}],"TotalRecordCount":1}`
		}
		if q["StartIndex"] == "0" {
			return `{"Items":[{"Id":"1","Path":"first","ParentIndexNumber":1,"IndexNumber":1}],"TotalRecordCount":2}`
		}
		return `{"Items":[{"Id":"2","Path":"virtual","LocationType":"Virtual","ParentIndexNumber":1,"IndexNumber":2}],"TotalRecordCount":2}`
	})}
	inv, err := svc.fetchEpisodeInventory(context.Background(), []embySeriesItem{{ID: "a"}, {ID: "b"}})
	if err != nil || !inv.has(1, 1) || inv.has(1, 2) || inv.owners[buildEpisodeKey(1, 3)] != "b" {
		t.Fatalf("inventory=%v err=%v", inv, err)
	}
}

func TestMergedInventoryUsesEpisodeOwnerAndCountsOnce(t *testing.T) {
	const shared = `{"Id":"e","SeriesId":"b","Path":"video","ParentIndexNumber":1,"IndexNumber":1,"RunTimeTicks":36000000000,"MediaSources":[{}]}`
	svc := Service{embyService: inventoryClient(func(q map[string]string) string {
		if q["ParentId"] == "a" {
			return `{"Items":[` + shared + `,{"Id":"other","SeriesId":"a","Path":"other","ParentIndexNumber":2,"IndexNumber":1}],"TotalRecordCount":2}`
		}
		return `{"Items":[` + shared + `,{"Id":"version","SeriesId":"b","Path":"version","ParentIndexNumber":2,"IndexNumber":1}],"TotalRecordCount":2}`
	})}
	inv, err := svc.fetchEpisodeInventory(t.Context(), []embySeriesItem{{ID: "a"}, {ID: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	gap := models.MediaGap{Season: 1, Episode: 2, AiredCount: 20}
	inv.classify(&gap)
	if gap.Category != models.GapCompilation || inv.owners[buildEpisodeKey(1, 1)] != "b" || inv.seasons[1].owner != "b" || inv.seasons[2].videos != 2 {
		t.Fatalf("category=%s owners=%v seasons=%v", gap.Category, inv.owners, inv.seasons)
	}
}

func TestMergedInventoryPrefersExplicitOwner(t *testing.T) {
	svc := Service{embyService: inventoryClient(func(q map[string]string) string {
		if q["ParentId"] == "a" {
			return `{"Items":[{"Id":"e","Path":"video","ParentIndexNumber":1,"IndexNumber":1}],"TotalRecordCount":1}`
		}
		return `{"Items":[{"Id":"e","SeriesId":"b","Path":"video","ParentIndexNumber":1,"IndexNumber":1}],"TotalRecordCount":1}`
	})}
	inv, err := svc.fetchEpisodeInventory(t.Context(), []embySeriesItem{{ID: "a"}, {ID: "b"}})
	if err != nil || inv.owners[buildEpisodeKey(1, 1)] != "b" || inv.seasons[1].videos != 1 {
		t.Fatalf("inventory=%v err=%v", inv, err)
	}
}

func TestMergedInventoryRejectsConflictingEvidence(t *testing.T) {
	const first = `{"Items":[{"Id":"e","SeriesId":"a","ParentIndexNumber":1,"IndexNumber":1,"Path":"video"}],"TotalRecordCount":1}`
	for name, second := range map[string]string{
		"outside group":          `{"Items":[{"Id":"e","SeriesId":"z","ParentIndexNumber":1,"IndexNumber":1,"Path":"video"}],"TotalRecordCount":1}`,
		"owner":                  `{"Items":[{"Id":"e","SeriesId":"b","ParentIndexNumber":1,"IndexNumber":1,"Path":"video"}],"TotalRecordCount":1}`,
		"range":                  `{"Items":[{"Id":"e","SeriesId":"a","ParentIndexNumber":1,"IndexNumber":1,"IndexNumberEnd":2,"Path":"video"}],"TotalRecordCount":1}`,
		"virtual":                `{"Items":[{"Id":"e","SeriesId":"a","ParentIndexNumber":1,"IndexNumber":1,"Path":"video","LocationType":"Virtual"}],"TotalRecordCount":1}`,
		"provider":               `{"Items":[{"Id":"e","SeriesId":"a","ParentIndexNumber":1,"IndexNumber":1,"Path":"video","ProviderIds":{"Tmdb":"42"}}],"TotalRecordCount":1}`,
		"incomplete":             `{"Items":[],"TotalRecordCount":1}`,
		"duplicate in one query": `{"Items":[{"Id":"e"},{"Id":"e"}],"TotalRecordCount":2}`,
	} {
		t.Run(name, func(t *testing.T) {
			svc := Service{embyService: inventoryClient(func(q map[string]string) string {
				if q["ParentId"] == "a" {
					return first
				}
				return second
			})}
			if inv, err := svc.fetchEpisodeInventory(t.Context(), []embySeriesItem{{ID: "a"}, {ID: "b"}}); err == nil || inv != nil {
				t.Fatalf("unexpected inventory=%v err=%v", inv, err)
			}
		})
	}
}

func TestMixedSeriesInventoryIncludesEndedCopy(t *testing.T) {
	svc := Service{embyService: inventoryClient(func(q map[string]string) string {
		if q["SeriesStatus"] != "" {
			t.Fatal("filter excludes other copies")
		}
		return `{"Items":[{"Id":"a","Status":"Continuing","ProviderIds":{"Tmdb":"1"}},{"Id":"b","Status":"Ended","ProviderIds":{"Tmdb":"1"}},{"Id":"c","Status":"Ended","ProviderIds":{"Tmdb":"2"}}],"TotalRecordCount":3}`
	})}
	items, err := svc.loadSeriesForScan(context.Background(), "")
	if err != nil || len(items) != 3 {
		t.Fatalf("items=%v err=%v", items, err)
	}
}

// 存量失败重试仅刷新开放工单，已被 webhook 核销的行不能重复计数。
func TestStockRetryNeverDiscoversEpisodes(t *testing.T) {
	mock := newGapSQLMock(t)
	ctx := context.Background()
	at := time.Now()
	fail := true
	svc := Service{embyService: inventoryClient(func(q map[string]string) string {
		if q["IncludeItemTypes"] == "Series" {
			return `{"Items":[{"Id":"a","Status":"Ended","ProviderIds":{"Tmdb":"7"}}],"TotalRecordCount":1}`
		}
		if fail {
			return `{"Items":[],"TotalRecordCount":1}`
		}
		return `{"Items":[{"Id":"e","Path":"movie","ParentIndexNumber":1,"IndexNumber":3}],"TotalRecordCount":1}`
	})}
	mock.ExpectQuery(`SELECT DISTINCT .*FROM "media_gaps"`).WillReturnRows(sqlmock.NewRows([]string{"tmdb_id"}).AddRow("7"))
	r, err := svc.scanLibrary(ctx, ScanRequest{}, at, at)
	if err != nil || len(r.Failures) != 1 || !r.Failures[0].StockOnly {
		t.Fatalf("missing retry scope %+v %v", r, err)
	}
	fail = false
	mock.ExpectQuery(`SELECT .* FROM "media_gaps" WHERE tmdb_id = .* AND status IN`).WillReturnRows(sqlmock.NewRows([]string{"id", "tmdb_id", "season", "episode", "status"}).AddRow("g", "7", 1, 3, "REQUESTED"))
	mock.ExpectExec(`UPDATE "media_gaps" SET .* WHERE id = .* AND status IN`).WillReturnResult(sqlmock.NewResult(0, 0))
	r, err = svc.scanLibrary(ctx, ScanRequest{TMDBID: "7", StockOnly: true, Force: true}, at, at)
	if err != nil || r.SeriesNotFound || r.ScannedSeries != 1 || r.Created != 0 || r.Ingested != 0 {
		t.Fatalf("stock retry %+v %v", r, err)
	}
}

func TestMixedInventoryDoesNotCreateDuplicateGaps(t *testing.T) {
	mock := newGapSQLMock(t)
	ctx := context.Background()
	at := time.Now()
	svc := Service{tmdbCache: tmdbcache.NewStore(), embyService: inventoryClient(func(q map[string]string) string {
		switch q["ParentId"] {
		case "a":
			return `{"Items":[{"Id":"first","Path":"file1","ParentIndexNumber":1,"IndexNumber":1}],"TotalRecordCount":1}`
		case "b":
			return `{"Items":[{"Id":"second","Path":"file2","ParentIndexNumber":1,"IndexNumber":2}],"TotalRecordCount":1}`
		default:
			return `{"Items":[{"Id":"a","Status":"Continuing","ProviderIds":{"Tmdb":"7"}},{"Id":"b","Status":"Ended","ProviderIds":{"Tmdb":"7"}}],"TotalRecordCount":2}`
		}
	})}
	mock.ExpectQuery(`SELECT DISTINCT .*FROM "media_gaps"`).WillReturnRows(sqlmock.NewRows([]string{"tmdb_id"}).AddRow("7"))
	mock.ExpectQuery(`SELECT .* FROM "tmdb_cache"`).WillReturnRows(sqlmock.NewRows([]string{"cache_value"}).AddRow(`{"seasons":[{"season_number":1}]}`))
	mock.ExpectQuery(`SELECT .* FROM "media_gaps"`).WillReturnRows(sqlmock.NewRows([]string{"id", "tmdb_id", "season", "episode", "status"}).AddRow("g", "7", 1, 2, "INGESTED"))
	mock.ExpectQuery(`SELECT .* FROM "tmdb_cache"`).WillReturnRows(sqlmock.NewRows([]string{"cache_value"}).AddRow(`{"episodes":[{"episode_number":1,"air_date":"2010-01-01"},{"episode_number":2,"air_date":"2010-02-01"},{"episode_number":3,"air_date":"2010-03-01"}]}`))
	mock.ExpectExec(`INSERT INTO "media_gaps"`).WillReturnResult(sqlmock.NewResult(0, 1))
	r, err := svc.scanLibrary(ctx, ScanRequest{}, at, at)
	if err != nil || r.ScannedSeries != 1 || r.Created != 1 || r.Ingested != 0 || r.ExaminedEpisodes != 3 {
		t.Fatalf("mixed series %+v %v", r, err)
	}
}
