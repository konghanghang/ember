package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/policy"
	"gorm.io/gorm/clause"
)

const (
	policyBaseGUID  = "00000000000000000000000000000001"
	policyBonusGUID = "00000000000000000000000000000002"
)

type hiddenPolicyEmby map[string][]string

func (f hiddenPolicyEmby) GetUserPolicyRaw(id string) (map[string]any, error) {
	return map[string]any{"EnabledFolders": slices.Clone(f[id])}, nil
}
func (f hiddenPolicyEmby) PatchUserPolicyFields(id string, raw map[string]any, _ []string) error {
	f[id] = slices.Clone(raw["EnabledFolders"].([]string))
	return nil
}
func (hiddenPolicyEmby) GetLibraries() ([]embyint.EmbyLibrary, error) {
	return []embyint.EmbyLibrary{{ID: policyBaseGUID, Name: "基础", Type: "movies"}, {ID: policyBonusGUID, Name: "限时", Type: "movies"}}, nil
}

func TestIntegrationHiddenLibraryPolicy(t *testing.T) {
	h := newIntegrationHarness(t)
	ctx := t.Context()
	group := h.seedPlanGroup(t, models.PlanGroup{Key: "BONUS", Name: "积分"})
	h.seedPlanGroupTemplate(t, models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: group.Key, SimultaneousStreamLimit: 1})
	telegramID := int64(9991)
	member := h.seedUser(t, models.User{Username: "holder", Email: "holder@example.org", PlanGroup: &group.Key, EmbyID: "first", TelegramID: &telegramID})
	other := h.seedUser(t, models.User{Username: "second", Email: "second@example.org", PlanGroup: &group.Key, EmbyID: "second"})
	emby := hiddenPolicyEmby{}
	svc := policy.NewServiceWithDB(h.database, emby)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	// 停售后个人未到期授权继续有效，空模板也能显示和写入 Emby。
	addMember := func(packageID, libraryID, name string) {
		t.Helper()
		must(h.database.Create(&models.HiddenLibraryMember{PackageID: packageID, LibraryID: libraryID, LibraryName: name, LibraryType: "movies"}).Error)
	}
	// 个人来源按实际持有过的库记录，多个兑换包授予同一库只留一条。
	remember := func(libraryID string) {
		t.Helper()
		must(h.database.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.UserHiddenLibraryHistory{UserID: member.ID, LibraryID: libraryID}).Error)
	}
	grantPackage := func(id string) models.UserHiddenLibraryGrant {
		t.Helper()
		must(h.database.Create(&models.HiddenLibraryConfig{LibraryID: id, LibraryName: "兑换包", LibraryType: "package", PointsPerMonth: 10}).Error)
		addMember(id, policyBonusGUID, "限时")
		grant := models.UserHiddenLibraryGrant{UserID: member.ID, LibraryID: id, Version: 1, Status: "active", LastRedeemedAt: now, ExpiresAt: now.Add(time.Hour)}
		must(h.database.Create(&grant).Error)
		remember(policyBonusGUID)
		return grant
	}
	grant := grantPackage("movie-package")
	check := func(user models.User, want ...string) {
		t.Helper()
		settings, err := svc.GetUserMediaLibrarySettings(user.ID)
		must(err)
		var enabled []string
		for _, lib := range settings.Libraries {
			if lib.Enabled {
				enabled = append(enabled, lib.ID)
			}
		}
		if !slices.Equal(enabled, want) {
			t.Fatalf("settings got %v want %v", enabled, want)
		}
		must(svc.ApplyEffectiveUserPolicy(ctx, user.ID, "hidden_library"))
		if !slices.Equal(emby[user.EmbyID], want) {
			t.Fatalf("policy got %v want %v", emby[user.EmbyID], want)
		}
	}
	check(member, policyBonusGUID)
	check(other)
	h.seedPlanGroupLibraries(t, models.PlanGroupMediaLibrary{PlanGroupKey: group.Key, LibraryID: policyBaseGUID, LibraryName: "基础", LibraryType: "movies"})
	check(member, policyBaseGUID, policyBonusGUID)
	check(other, policyBaseGUID)

	// 旧窗口看不到刚兑换的库，不能把缺失的 ID 当成主动关闭。
	if _, err := svc.SaveUserMediaLibraryPreferences(ctx, member.ID, []string{}, []string{policyBaseGUID}); !errors.Is(err, policy.ErrLibraryScopeChanged) {
		t.Fatalf("stale save: %v", err)
	}
	stale := `{"availableLibraryIds":["removed"],"enabledLibraryIds":["removed"]}`
	res := h.performAuthenticatedRequest("PUT", "/api/v1/user/media-libraries", []byte(stale), integrationAdminToken(t, member))
	if res.Code != 409 || !strings.Contains(res.Body.String(), "library_scope_changed") {
		t.Fatalf("stale scope was not rejected: %d", res.Code)
	}
	check(member, policyBaseGUID, policyBonusGUID)

	// 个人关闭后，Telegram 切换普通库和从远端导入均应保留关闭偏好。
	_, err := svc.SaveUserMediaLibraryPreferences(ctx, member.ID, []string{policyBaseGUID}, []string{policyBonusGUID, policyBaseGUID})
	must(err)
	list := h.performAdminRequest("GET", "/api/v1/admin/users?search=holder", nil)
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"mediaLibraryEnabledCount":1`) {
		t.Fatal("admin list must count enabled template library after personal opt-out")
	}
	// 只关闭个人库不得固定当前套餐。扩容或换组后新模板项仍默认可见。
	const added = "00000000000000000000000000000003"
	h.seedPlanGroupLibraries(t, models.PlanGroupMediaLibrary{PlanGroupKey: group.Key, LibraryID: added, LibraryName: "新增", LibraryType: "movies", SortOrder: 2})
	check(member, policyBaseGUID, added)
	next := h.seedPlanGroup(t, models.PlanGroup{Key: "NEXT", Name: "新套餐"})
	h.seedPlanGroupTemplate(t, models.PlanGroupEmbyPolicyTemplate{PlanGroupKey: next.Key, SimultaneousStreamLimit: 1})
	h.seedPlanGroupLibraries(t, models.PlanGroupMediaLibrary{PlanGroupKey: next.Key, LibraryID: added, LibraryName: "新增", LibraryType: "movies"})
	must(h.database.Model(&models.User{}).Where("id=?", member.ID).Update("plan_group", next.Key).Error)
	check(member, added)
	must(h.database.Model(&models.User{}).Where("id=?", member.ID).Update("plan_group", group.Key).Error)
	must(h.database.Where("plan_group_key=? AND library_id=?", group.Key, added).Delete(&models.PlanGroupMediaLibrary{}).Error)
	_, err = svc.ToggleTelegramMediaLibrary(ctx, telegramID, policyBaseGUID)
	must(err)
	check(member)
	emby[member.EmbyID] = []string{policyBaseGUID, policyBonusGUID}
	_, err = svc.SyncUserMediaLibraryPreferencesFromEmby(ctx, member.ID)
	must(err)
	check(member, policyBaseGUID)
	_, err = svc.ResetUserMediaLibraryPreferences(ctx, member.ID)
	must(err)
	check(member, policyBaseGUID, policyBonusGUID)

	// 远端尚未移除的个人库不能进入整组候选，过期、撤销后仍需隔离。
	for _, state := range []string{"active", "expired", "revoked"} {
		must(h.database.Model(&grant).Update("status", state).Error)
		preview, err := svc.BuildPlanGroupMediaLibrarySyncPreview(group.Key)
		must(err)
		if !preview.Consistent || len(preview.Candidates) != 1 || preview.Candidates[0].UserCount != 2 || !slices.Equal(preview.Candidates[0].LibraryIDs, []string{policyBaseGUID}) || !slices.Equal(preview.ExcludedLibraryIDs, []string{policyBonusGUID}) {
			t.Fatalf("unsafe preview %s: %+v", state, preview)
		}
	}
	_, err = svc.ApplyPlanGroupMediaLibrarySync(ctx, group.Key, policy.MediaLibrarySyncApplyRequest{LibraryIDs: []string{policyBaseGUID, policyBonusGUID}}, nil)
	if !errors.Is(err, policy.ErrLibraryIDInvalid) {
		t.Fatalf("stale apply: %v", err)
	}
	check(member, policyBaseGUID)
	must(h.database.Model(&grant).Updates(map[string]any{"status": "active", "expires_at": now.Add(-time.Minute)}).Error)
	check(member, policyBaseGUID)
	must(h.database.Model(&grant).Update("expires_at", now.Add(time.Hour)).Error)
	must(h.database.Model(&models.HiddenLibraryConfig{}).Where("library_id = ?", grant.LibraryID).Update("unavailable", true).Error)
	check(member, policyBaseGUID)
	must(h.database.Model(&models.HiddenLibraryConfig{}).Where("library_id = ?", grant.LibraryID).Update("unavailable", false).Error)

	// 两个包与套餐重叠时逐库去重，撤销一个包不影响另一包的有效成员。
	overlap := grantPackage("all-package")
	addMember(overlap.LibraryID, policyBaseGUID, "基础")
	remember(policyBaseGUID)
	check(member, policyBaseGUID, policyBonusGUID)
	must(h.database.Model(&overlap).Update("status", "revoked").Error)
	check(member, policyBaseGUID, policyBonusGUID)
	check(other, policyBaseGUID)

	// 两个包均移除限时库后，只剩来源历史，远端残留仍不能反向导入。
	_, err = svc.SaveUserMediaLibraryPreferences(ctx, member.ID, []string{policyBaseGUID}, []string{policyBaseGUID, policyBonusGUID})
	must(err)
	emby[member.EmbyID] = []string{policyBaseGUID, policyBonusGUID}
	addMember(grant.LibraryID, policyBaseGUID, "基础")
	must(h.database.Where("library_id = ?", policyBonusGUID).Delete(&models.HiddenLibraryMember{}).Error)
	preview, err := svc.BuildPlanGroupMediaLibrarySyncPreview(group.Key)
	must(err)
	if !preview.Consistent || !slices.Equal(preview.ExcludedLibraryIDs, []string{policyBonusGUID}) || len(preview.Candidates) != 1 || !slices.Equal(preview.Candidates[0].LibraryIDs, []string{policyBaseGUID}) {
		t.Fatalf("removed package member leaked into template: %+v", preview)
	}
	_, err = svc.ApplyPlanGroupMediaLibrarySync(ctx, group.Key, policy.MediaLibrarySyncApplyRequest{LibraryIDs: []string{policyBaseGUID, policyBonusGUID}}, nil)
	if !errors.Is(err, policy.ErrLibraryIDInvalid) {
		t.Fatalf("removed member was accepted: %v", err)
	}
	check(member, policyBaseGUID)
	// 保存当前剩余库不应抹去个人关闭偏好，重新加入包后仍保持关闭。
	_, err = svc.SaveUserMediaLibraryPreferences(ctx, member.ID, []string{policyBaseGUID}, []string{policyBaseGUID})
	must(err)
	addMember(grant.LibraryID, policyBonusGUID, "限时")
	check(member, policyBaseGUID)
	_, err = svc.ResetUserMediaLibraryPreferences(ctx, member.ID)
	must(err)
	check(member, policyBaseGUID, policyBonusGUID)
	h.seedPlanGroupLibraries(t, models.PlanGroupMediaLibrary{PlanGroupKey: group.Key, LibraryID: policyBonusGUID, LibraryName: "限时", LibraryType: "movies", SortOrder: 1})
	check(member, policyBaseGUID, policyBonusGUID)
	must(h.database.Model(&grant).Update("status", "revoked").Error)
	check(member, policyBaseGUID, policyBonusGUID)
	check(other, policyBaseGUID, policyBonusGUID)
}
