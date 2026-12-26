package policy

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/models"
)

func TestBuildManagedPolicyFieldsPreservesOnlyManagedBoundary(t *testing.T) {
	template := models.PlanGroupEmbyPolicyTemplate{
		SimultaneousStreamLimit:        5,
		EnableContentDownloading:       true,
		EnableLiveTvAccess:             false,
		EnableSyncTranscoding:          true,
		EnableAudioPlaybackTranscoding: false,
		EnableVideoPlaybackTranscoding: true,
		EnablePlaybackRemuxing:         true,
		EnableRemoteAccess:             false,
	}

	managed, fields := buildManagedPolicyFields(context.Background(), map[string]any{
		"SimultaneousStreamLimit": 3,
		"ExcludedSubFolders":      []string{"keep"},
	}, true, template, []string{"lib_a", "lib_b"})

	assertFieldPresent(t, fields, "SimultaneousStreamLimit")
	assertFieldAbsent(t, fields, "ExcludedSubFolders")

	if managed["IsDisabled"] != true {
		t.Fatalf("expected disabled policy")
	}
	if managed["IsHidden"] != true {
		t.Fatalf("expected IsHidden=true, got %+v", managed)
	}
	assertFieldPresent(t, fields, "IsHidden")
	assertFieldAbsent(t, fields, "IsHiddenRemotely")
	assertFieldAbsent(t, fields, "IsHiddenFromUnusedDevices")
	if managed["IsAdministrator"] != false || managed["EnableContentDeletion"] != false {
		t.Fatalf("expected forced safety fields, got %+v", managed)
	}
	if managed["EnableAllFolders"] != false {
		t.Fatalf("expected EnableAllFolders=false")
	}
	if got := managed["EnabledFolders"].([]string); len(got) != 2 || got[0] != "lib_a" || got[1] != "lib_b" {
		t.Fatalf("unexpected enabled folders: %+v", got)
	}
	if managed["SimultaneousStreamLimit"] != 5 {
		t.Fatalf("expected simultaneous stream limit from template, got %+v", managed["SimultaneousStreamLimit"])
	}
}

func TestBuildManagedPolicyFieldsUsesMaxActiveSessionsCompatibility(t *testing.T) {
	template := models.PlanGroupEmbyPolicyTemplate{SimultaneousStreamLimit: 2}

	managed, fields := buildManagedPolicyFields(context.Background(), map[string]any{
		"MaxActiveSessions":         1,
		"IsHiddenRemotely":          false,
		"IsHiddenFromUnusedDevices": false,
	}, false, template, nil)

	assertFieldPresent(t, fields, "MaxActiveSessions")
	assertFieldAbsent(t, fields, "SimultaneousStreamLimit")
	assertFieldPresent(t, fields, "IsHidden")
	assertFieldPresent(t, fields, "IsHiddenRemotely")
	assertFieldPresent(t, fields, "IsHiddenFromUnusedDevices")
	if managed["MaxActiveSessions"] != 2 {
		t.Fatalf("expected MaxActiveSessions from template, got %+v", managed["MaxActiveSessions"])
	}
	if managed["IsHidden"] != true || managed["IsHiddenRemotely"] != true || managed["IsHiddenFromUnusedDevices"] != true {
		t.Fatalf("expected all present hidden flags true, got %+v", managed)
	}
}

func TestShouldApplyEffectivePolicyToUserSkipsAdmins(t *testing.T) {
	if shouldApplyEffectivePolicyToUser(&models.User{ID: "admin_1", Role: "admin", EmbyID: "emby_admin"}) {
		t.Fatalf("expected admin user to skip managed policy sync")
	}
	if shouldApplyEffectivePolicyToUser(&models.User{ID: "user_1", Role: "user"}) {
		t.Fatalf("expected unbound user to skip managed policy sync")
	}
	if !shouldApplyEffectivePolicyToUser(&models.User{ID: "user_2", Role: "user", EmbyID: "emby_user"}) {
		t.Fatalf("expected ordinary bound user to receive managed policy sync")
	}
}

func TestIsEmbyAdministratorPolicy(t *testing.T) {
	if !isEmbyAdministratorPolicy(map[string]any{"IsAdministrator": true}) {
		t.Fatalf("expected Emby administrator policy to be detected")
	}
	if isEmbyAdministratorPolicy(map[string]any{"IsAdministrator": false}) {
		t.Fatalf("expected ordinary Emby policy to stay eligible")
	}
	if isEmbyAdministratorPolicy(map[string]any{}) {
		t.Fatalf("expected missing administrator flag to stay eligible")
	}
}

func assertFieldPresent(t *testing.T, fields []string, want string) {
	t.Helper()
	for _, field := range fields {
		if field == want {
			return
		}
	}
	t.Fatalf("expected field %s in %+v", want, fields)
}

func assertFieldAbsent(t *testing.T, fields []string, want string) {
	t.Helper()
	for _, field := range fields {
		if field == want {
			t.Fatalf("expected field %s to be absent from %+v", want, fields)
		}
	}
}

func TestApplyEffectiveUserPolicyNotifiesOnlyOnAutoDisableTransition(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	fixedNow := time.Date(2026, 12, 2, 2, 0, 0, 0, loc)

	cases := []struct {
		name          string
		reason        string
		prevDisabled  bool
		wantNotify    bool
		withRetention bool
	}{
		{name: "watch_retention_transition", reason: "watch_retention", prevDisabled: false, wantNotify: true, withRetention: true},
		{name: "expired_user_check_transition", reason: "expired_user_check", prevDisabled: false, wantNotify: true},
		{name: "admin_manual_disable_skips", reason: "admin_emby_access_update", prevDisabled: false, wantNotify: false},
		{name: "already_disabled_skips", reason: "watch_retention", prevDisabled: true, wantNotify: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			database, mock, closeDB := newPolicySQLMockDB(t, 2)
			defer closeDB()

			locker := newOrderedPolicyLocker()
			client := &recordingPolicyClient{raw: map[string]any{"SimultaneousStreamLimit": 1, "IsAdministrator": false}}
			service := newTestSerializedPolicyService(database, client, locker)
			service.loadTZ = func() *time.Location { return loc }
			service.now = func() time.Time { return fixedNow }

			var got []notifierint.UserDisabledNotification
			service.notifyUserDisabled = func(_ context.Context, data notifierint.UserDisabledNotification) {
				got = append(got, data)
			}

			mock.ExpectQuery(`SELECT \* FROM "users" WHERE id = \$1 ORDER BY "users"\."id" LIMIT \$2`).
				WithArgs("user_1", 1).
				WillReturnRows(sqlmock.NewRows([]string{
					"id", "username", "role", "emby_id", "plan_group", "resource_access_granted", "emby_access_disabled", "emby_disabled",
				}).AddRow("user_1", "Alice", "user", "emby_alice", "DISK_FREE", false, false, tc.prevDisabled))
			mock.ExpectQuery(`SELECT \* FROM "plan_groups" WHERE key = \$1 ORDER BY "plan_groups"\."key" LIMIT \$2`).
				WithArgs("DISK_FREE", 1).
				WillReturnRows(sqlmock.NewRows([]string{"key", "name", "media_library_template_version"}).AddRow("DISK_FREE", "硬盘追新-公益", int64(7)))
			mock.ExpectQuery(`SELECT \* FROM "plan_groups" WHERE key = \$1 ORDER BY "plan_groups"\."key" LIMIT \$2`).
				WithArgs("DISK_FREE", 1).
				WillReturnRows(sqlmock.NewRows([]string{"key", "name", "media_library_template_version"}).AddRow("DISK_FREE", "硬盘追新-公益", int64(7)))
			mock.ExpectQuery(`SELECT \* FROM "plan_group_emby_policy_templates" WHERE plan_group_key = \$1 ORDER BY "plan_group_emby_policy_templates"\."plan_group_key" LIMIT \$2`).
				WithArgs("DISK_FREE", 1).
				WillReturnRows(policyTemplateRows("DISK_FREE"))
			mock.ExpectQuery(`SELECT \* FROM "plan_group_media_libraries" WHERE plan_group_key = \$1 AND LOWER\(COALESCE\(library_type, ''\)\) <> \$2 ORDER BY sort_order ASC, library_name ASC, library_id ASC`).
				WithArgs("DISK_FREE", systemCollectionLibraryType).
				WillReturnRows(mediaLibraryRows())
			mock.ExpectQuery("SELECT .*user_hidden_library_grants").WillReturnRows(sqlmock.NewRows([]string{"library_id", "active"}))
			mock.ExpectQuery(`SELECT \* FROM "user_media_library_preferences" WHERE user_id = \$1`).
				WithArgs("user_1").
				WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "library_id", "enabled"}))
			mock.ExpectBegin()
			mock.ExpectExec(`UPDATE "users" SET "applied_media_library_template_version"=\$1,"emby_disabled"=\$2,"updated_at"=\$3 WHERE id = \$4`).
				WithArgs(int64(7), true, anyTime{}, "user_1").
				WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			mock.ExpectBegin()
			mock.ExpectExec(`UPDATE "emby_policy_sync_tasks" SET "last_error"=\$1,"status"=\$2,"updated_at"=\$3 WHERE user_id = \$4 AND batch_id IS NULL AND status = \$5`).
				WithArgs(nil, SyncStatusSynced, anyTime{}, "user_1", SyncStatusFailed).
				WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectCommit()
			if tc.withRetention {
				mock.ExpectQuery(`SELECT \* FROM "watch_retention_checks" WHERE user_id = \$1 AND plan_group = \$2 AND invalidated = \$3 ORDER BY checked_at DESC,"watch_retention_checks"\."user_id" LIMIT \$4`).
					WithArgs("user_1", "DISK_FREE", true, 1).
					WillReturnRows(sqlmock.NewRows([]string{"user_id", "plan_group", "period_days", "min_minutes", "watched_seconds", "invalidated"}).
						AddRow("user_1", "DISK_FREE", 30, 5, int64(205), true))
			}

			done := make(chan error, 1)
			go func() { done <- service.ApplyEffectiveUserPolicy(context.Background(), "user_1", tc.reason) }()
			locker.releaseNext()
			if err := <-done; err != nil {
				t.Fatalf("ApplyEffectiveUserPolicy() error = %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("sql expectations: %v", err)
			}
			if tc.wantNotify {
				if len(got) != 1 {
					t.Fatalf("expected 1 notification, got %d", len(got))
				}
				if got[0].UserName != "Alice" || got[0].Reason != tc.reason || got[0].PlanGroupName != "硬盘追新-公益" || got[0].DisabledAt != "2026-12-02T02:00:00+08:00" {
					t.Fatalf("unexpected notification payload: %+v", got[0])
				}
				if tc.withRetention {
					if got[0].PeriodDays != 30 || got[0].MinMinutes != 5 || got[0].WatchedSeconds == nil || *got[0].WatchedSeconds != 205 {
						t.Fatalf("expected retention stats in payload, got %+v", got[0])
					}
				}
			} else if len(got) != 0 {
				t.Fatalf("expected no notification, got %+v", got)
			}
		})
	}
}
