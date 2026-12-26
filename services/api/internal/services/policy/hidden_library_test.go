package policy

import (
	"errors"
	"slices"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
)

func TestPolicyIncludesOnlyEffectiveHiddenLibraries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		template bool
		prefs    []models.UserMediaLibraryPreference
		want     []string
	}{
		{"empty template", false, nil, []string{"bonus"}},
		{"new after preference", true, []models.UserMediaLibraryPreference{{LibraryID: "lib_a", Enabled: false}}, []string{"bonus"}},
		{"explicit opt out", true, []models.UserMediaLibraryPreference{{LibraryID: "bonus", Enabled: false}}, []string{"lib_a"}},
		{"overlap", true, nil, []string{"lib_a", "bonus"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, closeDB := newPolicySQLMockDB(t, 1)
			defer closeDB()
			group := sqlmock.NewRows([]string{"library_id"})
			if tc.template {
				group.AddRow("lib_a")
			}
			mock.ExpectQuery("SELECT .*plan_group_media_libraries").WillReturnRows(group)
			grants := sqlmock.NewRows([]string{"library_id", "library_name", "active"}).AddRow("bonus", "bonus", true).AddRow("expired", "old", false)
			if tc.template {
				grants.AddRow("lib_a", "overlap", true)
			}
			mock.ExpectQuery("SELECT .*user_hidden_library_grants").WillReturnRows(grants)
			prefs := sqlmock.NewRows([]string{"library_id", "enabled"})
			for _, p := range tc.prefs {
				prefs.AddRow(p.LibraryID, p.Enabled)
			}
			mock.ExpectQuery("SELECT .*user_media_library_preferences").WillReturnRows(prefs)
			got, err := NewServiceWithDB(database, nil).resolveEnabledLibraryIDs(t.Context(), "user", "VIP_A")
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("ids=%v, want %v, err=%v", got, tc.want, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type personalHistoryClient struct{ stubPolicyClient }

func (*personalHistoryClient) GetLibraries() ([]embyint.EmbyLibrary, error) {
	return []embyint.EmbyLibrary{{ID: "base", Name: "base"}, {ID: "bonus", Name: "bonus"}}, nil
}

func (*personalHistoryClient) GetUserPolicyRaw(embyID string) (map[string]any, error) {
	ids := []string{"base"}
	if embyID == "one" {
		ids = append(ids, "bonus")
	}
	return map[string]any{"EnabledFolders": ids}, nil
}

func TestHistoricalImportExcludesIndividualPurchases(t *testing.T) {
	db, mock, closeDB := newPolicySQLMockDB(t, 1)
	defer closeDB()
	svc := NewServiceWithDB(db, &personalHistoryClient{})
	mock.ExpectQuery("SELECT .*plan_groups").WillReturnRows(planGroupRows("VIP_A", 1))
	mock.ExpectQuery("SELECT .*users").WillReturnRows(sqlmock.NewRows([]string{"id", "emby_id"}).AddRow("first", "one").AddRow("second", "two"))
	mock.ExpectQuery("SELECT DISTINCT .*user_hidden_library_grants.*plan_group_media_libraries").WillReturnRows(sqlmock.NewRows([]string{"library_id"}).AddRow("bonus"))
	preview, err := svc.BuildPlanGroupMediaLibrarySyncPreview("VIP_A")
	if err != nil {
		t.Fatal(err)
	}
	if !preview.Consistent || len(preview.Candidates) != 1 || preview.Candidates[0].UserCount != 2 || !slices.Equal(preview.Candidates[0].LibraryIDs, []string{"base"}) || !slices.Equal(preview.ExcludedLibraryIDs, []string{"bonus"}) {
		t.Fatalf("invalid candidates: %+v", preview)
	}

	mock.ExpectQuery("SELECT .*plan_groups").WillReturnRows(planGroupRows("VIP_A", 1))
	mock.ExpectQuery("SELECT .*emby_policy_sync_tasks").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery("SELECT count.*emby_policy_sync_tasks").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT .*plan_group_media_libraries").WillReturnRows(sqlmock.NewRows([]string{"library_id"}).AddRow("base"))
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT DISTINCT .*user_hidden_library_grants.*plan_group_media_libraries").WillReturnRows(sqlmock.NewRows([]string{"library_id"}).AddRow("bonus"))
	mock.ExpectRollback()
	_, err = svc.ApplyPlanGroupMediaLibrarySync(t.Context(), "VIP_A", MediaLibrarySyncApplyRequest{LibraryIDs: []string{"base", "bonus"}}, nil)
	if !errors.Is(err, ErrLibraryIDInvalid) {
		t.Fatalf("stale preview accepted: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPersonalLibrarySettingsKeepGrantProvenance(t *testing.T) {
	db, mock, closeDB := newPolicySQLMockDB(t, 1)
	defer closeDB()
	access := mergeLibraryAccess([]models.PlanGroupMediaLibrary{{LibraryID: "base"}}, []personalLibrary{
		{LibraryID: "bonus", Active: true}, {LibraryID: "base", Active: true}, {LibraryID: "misc", LibraryType: "boxsets", Active: true}, {LibraryID: "expired"},
	}, []models.UserMediaLibraryPreference{{LibraryID: "bonus", Enabled: false}, {LibraryID: "expired", Enabled: true}})
	mock.ExpectQuery("SELECT .*emby_policy_sync_tasks").WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow("task", SyncStatusPending))
	view, err := NewServiceWithDB(db, nil).buildUserMediaLibrarySettings(&models.User{ID: "x"}, &models.PlanGroup{Key: "VIP_A"}, access)
	if err != nil {
		t.Fatal(err)
	}
	if view.TemplateCount != 1 || len(view.Libraries) != 2 || !view.Libraries[0].InGroupTemplate || !view.Libraries[0].Enabled || view.Libraries[1].InGroupTemplate || view.Libraries[1].Enabled || view.EnabledCount != 1 {
		t.Fatalf("unexpected settings %+v", view)
	}
	if _, err := normalizeEnabledSet([]string{"expired"}, access.libraries); !errors.Is(err, ErrLibraryOutsideTemplate) {
		t.Fatal("expired item is editable")
	}
	if _, err := normalizeEnabledSet([]string{"bonus"}, access.libraries); err != nil {
		t.Fatal(err)
	}
}

func TestPersonalGrantExpiryKeepsNewTemplateLibrary(t *testing.T) {
	template := []models.PlanGroupMediaLibrary{{LibraryID: "a"}, {LibraryID: "b"}, {LibraryID: "c"}}
	prefs := []models.UserMediaLibraryPreference{{LibraryID: "a", Enabled: true}, {LibraryID: "b", Enabled: false}}
	for _, active := range []bool{true, false} {
		grants := []personalLibrary{{LibraryID: "c", Active: active}}
		got := mergeLibraryAccess(template, grants, prefs)
		if _, ok := got.enabled["c"]; !ok {
			t.Errorf("lost template access when grant active=%t", active)
		}
		hidden := append(prefs, models.UserMediaLibraryPreference{LibraryID: "c", Enabled: false})
		if _, ok := mergeLibraryAccess(template, grants, hidden).enabled["c"]; ok {
			t.Fatal("explicit opt-out ignored")
		}
	}
}

func TestTemplateIncludesDisabledPersonalLibrary(t *testing.T) {
	template := []models.PlanGroupMediaLibrary{{LibraryID: "base"}, {LibraryID: "bonus"}}
	prefs := []models.UserMediaLibraryPreference{{LibraryID: "bonus", Enabled: false}}
	for _, active := range []bool{true, false} {
		access := mergeLibraryAccess(template, []personalLibrary{{LibraryID: "bonus", Active: active}}, prefs)
		if _, ok := access.enabled["base"]; !ok || len(access.enabled) != 1 {
			t.Fatalf("personal opt-out changed template access: %v", access.enabled)
		}
	}
}
