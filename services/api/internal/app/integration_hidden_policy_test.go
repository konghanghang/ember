package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/policy"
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
	must(h.database.Create(&models.HiddenLibraryConfig{LibraryID: policyBonusGUID, LibraryName: "限时", LibraryType: "movies", PointsPerMonth: 10}).Error)
	grant := models.UserHiddenLibraryGrant{UserID: member.ID, LibraryID: policyBonusGUID, Version: 1, Status: "active", LastRedeemedAt: now, ExpiresAt: now.Add(time.Hour)}
	must(h.database.Create(&grant).Error)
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

	// 个人关闭后，Telegram 切换普通库和从远端导入均应保留关闭偏好。
	_, err := svc.SaveUserMediaLibraryPreferences(ctx, member.ID, []string{policyBaseGUID})
	must(err)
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
	must(h.database.Model(&models.HiddenLibraryConfig{}).Where("library_id = ?", policyBonusGUID).Update("unavailable", true).Error)
	check(member, policyBaseGUID)
	must(h.database.Model(&models.HiddenLibraryConfig{}).Where("library_id = ?", policyBonusGUID).Update("unavailable", false).Error)
	h.seedPlanGroupLibraries(t, models.PlanGroupMediaLibrary{PlanGroupKey: group.Key, LibraryID: policyBonusGUID, LibraryName: "限时", LibraryType: "movies", SortOrder: 1})
	check(member, policyBaseGUID, policyBonusGUID)
	must(h.database.Model(&grant).Update("status", "revoked").Error)
	check(member, policyBaseGUID, policyBonusGUID)
	check(other, policyBaseGUID, policyBonusGUID)
}
