package policy

import (
	"time"

	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
)

// 模板排在前面，个人兑换只追加不重叠的有效库。保留模板边界供展示与反向导入使用。
type libraryAccess struct {
	libraries     []models.PlanGroupMediaLibrary
	templateCount int
	enabled       map[string]struct{}
	customized    bool
}

type personalLibrary struct {
	LibraryID   string
	LibraryName string
	LibraryType string
	Active      bool
}

func loadLibraryAccess(db *gorm.DB, userID, group string) (*libraryAccess, error) {
	var libraries []models.PlanGroupMediaLibrary
	if err := db.Where("plan_group_key = ?", group).
		Where("LOWER(COALESCE(library_type, '')) <> ?", systemCollectionLibraryType).
		Order("sort_order ASC, library_name ASC, library_id ASC").Find(&libraries).Error; err != nil {
		return nil, normalizePolicyError("读取分组媒体库模板失败", err)
	}

	// 停售只阻止新兑换。保留失效记录的归属，避免将遗留个人偏好当成分组偏好。
	var grants []personalLibrary
	if err := db.Table("user_hidden_library_grants AS g").
		Select(`g.library_id, c.library_name, c.library_type,
 (g.status = 'active' AND g.expires_at > ? AND NOT c.unavailable) AS active`, time.Now()).
		Joins("JOIN hidden_library_configs AS c ON c.library_id = g.library_id").
		Where("g.user_id = ?", userID).Order("g.library_id").Find(&grants).Error; err != nil {
		return nil, normalizePolicyError("读取个人媒体库授权失败", err)
	}
	var prefs []models.UserMediaLibraryPreference
	if err := db.Where("user_id = ?", userID).Find(&prefs).Error; err != nil {
		return nil, normalizePolicyError("读取用户媒体库偏好失败", err)
	}
	return mergeLibraryAccess(libraries, grants, prefs), nil
}

func mergeLibraryAccess(libraries []models.PlanGroupMediaLibrary, grants []personalLibrary, prefs []models.UserMediaLibraryPreference) *libraryAccess {
	access := &libraryAccess{libraries: libraries, templateCount: len(libraries), customized: len(prefs) > 0}
	if len(grants) == 0 {
		access.enabled = enabledSetFromPreferences(libraries, prefs)
		return access
	}
	template := idSet(planGroupLibraryIDs(libraries))
	personal := make(map[string]struct{}, len(grants))
	for _, grant := range grants {
		active := grant.Active && !isSystemCollectionLibraryType(grant.LibraryType)
		personal[grant.LibraryID] = struct{}{}
		if _, inGroup := template[grant.LibraryID]; inGroup || !active {
			continue
		}
		access.libraries = append(access.libraries, models.PlanGroupMediaLibrary{LibraryID: grant.LibraryID, LibraryName: grant.LibraryName, LibraryType: grant.LibraryType})
	}

	// 仅个人库有偏好时分组仍按默认开启，用户明确关闭的库不会因来源重叠被重新打开。
	explicit := make(map[string]bool, len(prefs))
	hasTemplatePrefs := false
	for _, pref := range prefs {
		explicit[pref.LibraryID] = pref.Enabled
		_, inGroup := template[pref.LibraryID]
		_, fromGrant := personal[pref.LibraryID]
		if inGroup || !fromGrant {
			hasTemplatePrefs = true
		}
	}
	access.enabled = make(map[string]struct{})
	for _, lib := range access.libraries {
		enabled, set := explicit[lib.LibraryID]
		// 套餐后来覆盖的个人库在授权到期后仍可用，显式关闭优先。
		_, hasGrantHistory := personal[lib.LibraryID]
		if enabled || (!set && (!hasTemplatePrefs || hasGrantHistory)) {
			access.enabled[lib.LibraryID] = struct{}{}
		}
	}
	return access
}

// 不以当前授权状态过滤，防止已过期或撤销的远端残留被导入整组。
func excludedPersonalLibraries(db *gorm.DB, group string) ([]string, error) {
	users := managedPolicyUsersInPlanGroupQuery(db.Model(&models.User{}), group).Select("id")
	template := db.Model(&models.PlanGroupMediaLibrary{}).Where("plan_group_key = ?", group).Select("library_id")
	var ids []string
	err := db.Table("user_hidden_library_grants").Distinct("library_id").
		Where("user_id IN (?) AND library_id NOT IN (?)", users, template).
		Order("library_id").Pluck("library_id", &ids).Error
	return ids, err
}
