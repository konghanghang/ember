package resourcepoints

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/policy"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type LibraryPolicy interface {
	GetAdminMediaLibraries() ([]policy.MediaLibraryOption, error)
	ProcessPendingUserPolicySync(context.Context, string) error
}

func (s *Service) WithLibraries(p LibraryPolicy) *Service {
	s.libraries = p
	return s
}

var (
	ErrLibraryMissing = errors.New("媒体库已不可用")
	ErrOfferChanged   = errors.New("兑换条件已变化，请刷新后重新确认")
	ErrMemberRequired = errors.New("请确认会员有效并已绑定可用的 Emby 账号")
)

type LibraryInput struct {
	Enabled        *bool  `json:"enabled"`
	PointsPerMonth int64  `json:"pointsPerMonth"`
	Description    string `json:"description"`
	SortOrder      int    `json:"sortOrder"`
}

type Card struct {
	models.HiddenLibraryConfig
	ActiveCount *int64     `json:"activeCount,omitempty"`
	Included    bool       `json:"included"`
	Status      string     `json:"status"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	Version     int64      `json:"version"`
}

type Catalog struct {
	Data             []Card `json:"data"`
	Balance          int64  `json:"balance"`
	Enabled          bool   `json:"enabled"`
	Eligible         bool   `json:"eligible"`
	DurationDays     int    `json:"durationDays"`
	BusinessTimezone string `json:"businessTimezone"`
	SyncStatus       string `json:"syncStatus"`
}

func (s *Service) inventory() (map[string]policy.MediaLibraryOption, error) {
	libs, err := s.libraries.GetAdminMediaLibraries()
	if err != nil {
		return nil, ErrUnavailable
	}
	byID := make(map[string]policy.MediaLibraryOption, len(libs))
	for _, lib := range libs {
		if lib.ID != "" && !strings.EqualFold(lib.Type, "boxsets") {
			byID[lib.ID] = lib
		}
	}
	return byID, nil
}

// SaveLibrary 仅使用 Emby 真实库名和类型，停售不修改存量授权。
func (s *Service) SaveLibrary(ctx context.Context, id string, in LibraryInput) (Card, error) {
	in.Description = strings.TrimSpace(in.Description)
	if in.Enabled == nil || in.PointsPerMonth < 1 || in.PointsPerMonth > 1000000 || in.SortOrder < 0 || in.SortOrder > 1000000 || utf8.RuneCountInString(in.Description) > 500 || !safeReviewText(in.Description) {
		return Card{}, ErrInvalid
	}
	current, err := s.inventory()
	if err != nil {
		return Card{}, err
	}
	db := s.db.WithContext(ctx)
	lib, found := current[id]
	if !found {
		if *in.Enabled {
			return Card{}, ErrLibraryMissing
		}
		var old models.HiddenLibraryConfig
		if err := db.Where("library_id=?", id).Take(&old).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return Card{}, ErrNotFound
			}
			return Card{}, err
		}
		lib.Name, lib.Type = old.LibraryName, old.LibraryType
	}
	row := models.HiddenLibraryConfig{LibraryID: id, LibraryName: lib.Name, LibraryType: lib.Type, Enabled: *in.Enabled, Unavailable: !found, Description: in.Description, PointsPerMonth: in.PointsPerMonth, SortOrder: in.SortOrder}
	err = db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "library_id"}}, DoUpdates: clause.AssignmentColumns([]string{"library_name", "library_type", "enabled", "unavailable", "points_per_month", "description", "sort_order", "updated_at"})}).Create(&row).Error
	return Card{HiddenLibraryConfig: row}, err
}

func eligible(user *models.User) bool {
	return user.Role == "user" && user.IsActive && user.ResourceAccessGranted && !user.EmbyAccessDisabled && strings.TrimSpace(user.EmbyID) != ""
}

func templateSet(db *gorm.DB, user *models.User) (map[string]bool, error) {
	group, err := policy.ResolveEffectivePlanGroupKey(db, user.PlanGroup)
	if err != nil {
		return nil, err
	}
	var ids []string
	if err = db.Model(&models.PlanGroupMediaLibrary{}).Where("plan_group_key=?", group).Pluck("library_id", &ids).Error; err != nil {
		return nil, err
	}
	result := make(map[string]bool, len(ids))
	for _, id := range ids {
		result[id] = true
	}
	return result, nil
}

func hiddenCatalog(ctx context.Context) (Catalog, error) {
	cfg, err := config.NewConfigService().HiddenLibrary(ctx)
	if err != nil {
		return Catalog{}, ErrUnavailable
	}
	return Catalog{Data: []Card{}, Enabled: cfg.Enabled, DurationDays: cfg.DurationDays}, nil
}

func (s *Service) AdminLibraries(ctx context.Context) (Catalog, error) {
	result, err := hiddenCatalog(ctx)
	if err != nil {
		return result, err
	}
	err = s.db.WithContext(ctx).Table("hidden_library_configs c").Select(`c.*, (SELECT count(*) FROM user_hidden_library_grants g WHERE g.library_id=c.library_id AND g.status='active' AND g.expires_at>?) AS active_count`, time.Now()).Order("c.sort_order,c.library_name,c.library_id").Scan(&result.Data).Error
	if err != nil || len(result.Data) == 0 {
		return result, err
	}
	libs, err := s.inventory()
	if err != nil {
		return result, err
	}
	for i := range result.Data {
		if _, ok := libs[result.Data[i].LibraryID]; !ok {
			result.Data[i].Unavailable = true
		}
	}
	return result, nil
}

// MyLibraries 仅展示可兑换的库和本人已有的授权。停售而未到期的库仍然可见。
func (s *Service) MyLibraries(ctx context.Context, id string) (Catalog, error) {
	result, err := hiddenCatalog(ctx)
	if err != nil {
		return result, err
	}
	db := s.db.WithContext(ctx)
	var user models.User
	if err = db.Where("id=?", id).Take(&user).Error; err != nil {
		return result, err
	}
	result.Eligible = eligible(&user)
	result.BusinessTimezone = s.loc.String()
	result.SyncStatus = syncState(db, id)
	allowed, err := templateSet(db, &user)
	if err != nil {
		return result, err
	}
	if err = db.Model(&models.UserPointBalance{}).Where("user_id=?", id).Select("balance").Scan(&result.Balance).Error; err != nil {
		return result, err
	}
	now := time.Now()
	err = db.Table("hidden_library_configs c").Joins("LEFT JOIN user_hidden_library_grants g ON c.library_id=g.library_id AND g.user_id=?", id).
		Select(`c.*,g.expires_at,COALESCE(g.version,0) AS version,COALESCE(g.status,'none') AS status`).
		Where("c.enabled OR g.status='active'").Order("c.sort_order,c.library_name,c.library_id").Scan(&result.Data).Error
	// 停售库到期后隐藏卡片，但回收入队前不能继续显示上次发放时的同步状态。
	visible := result.Data[:0]
	for _, card := range result.Data {
		card.Included = allowed[card.LibraryID]
		if card.Status == "active" && card.ExpiresAt != nil && !card.ExpiresAt.After(now) {
			card.Status = "expired"
			result.SyncStatus = "awaiting_expiry"
			if !card.Enabled {
				continue
			}
		}
		visible = append(visible, card)
	}
	result.Data = visible
	return result, err
}
