package resourcepoints

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/policy"
	"gorm.io/gorm"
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
	LibraryName          string   `json:"libraryName"`
	LibraryIDs           []string `json:"libraryIds"`
	ConfigVersion        int64    `json:"configVersion"`
	ConfirmedActiveCount *int64   `json:"confirmedActiveCount"`
	Enabled              *bool    `json:"enabled"`
	PointsPerMonth       int64    `json:"pointsPerMonth"`
	Description          string   `json:"description"`
	SortOrder            int      `json:"sortOrder"`
}

type Card struct {
	models.HiddenLibraryConfig
	Members            []models.HiddenLibraryMember `json:"members" gorm:"column:members;serializer:json"`
	OwnedLibraryIDs    []string                     `json:"ownedLibraryIds" gorm:"-"`
	ProjectedExpiresAt *time.Time                   `json:"projectedExpiresAt,omitempty" gorm:"-"`
	ActiveCount        *int64                       `json:"activeCount,omitempty"`
	Included           bool                         `json:"included"`
	Status             string                       `json:"status"`
	ExpiresAt          *time.Time                   `json:"expiresAt,omitempty"`
	Version            int64                        `json:"version"`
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

// 配置版本和成员必须来自同一条查询，避免页面显示的组成与实际报价不一致。
const packageColumns = `c.*, COALESCE((SELECT jsonb_agg(jsonb_build_object(
	'libraryId',m.library_id,'libraryName',m.library_name,'libraryType',m.library_type)
	ORDER BY m.library_id) FROM hidden_library_members m WHERE m.package_id=c.library_id),'[]'::jsonb) AS members`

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
	err = s.db.WithContext(ctx).Table("hidden_library_configs c").Select(packageColumns+`, (SELECT count(*) FROM user_hidden_library_grants g WHERE g.library_id=c.library_id AND g.status='active' AND g.expires_at>?) AS active_count`, time.Now()).Order("c.sort_order,c.library_name,c.library_id").Scan(&result.Data).Error
	if err != nil || len(result.Data) == 0 {
		return result, err
	}
	libs, err := s.inventory()
	if err != nil {
		return result, err
	}
	for i := range result.Data {
		if !membersAvailable(result.Data[i].Members, libs) {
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
		Select(packageColumns + `,g.expires_at,COALESCE(g.version,0) AS version,COALESCE(g.status,'none') AS status`).
		Where("c.enabled OR g.status='active'").Order("c.sort_order,c.library_name,c.library_id").Scan(&result.Data).Error
	if err == nil {
		result.applyCoverage(allowed, now, s.loc)
	}
	return result, err
}

// 基础套餐全覆盖才禁止兑换，其他有效包只用于提示已拥有的库。
func (p *Catalog) applyCoverage(base map[string]bool, now time.Time, loc *time.Location) {
	owned := make(map[string]bool)
	for _, card := range p.Data {
		if card.Status == "active" && card.ExpiresAt != nil && card.ExpiresAt.After(now) && !card.Unavailable {
			for _, m := range card.Members {
				owned[m.LibraryID] = true
			}
		}
	}
	visible := p.Data[:0]
	for _, card := range p.Data {
		g := models.UserHiddenLibraryGrant{Status: card.Status}
		if card.ExpiresAt != nil {
			g.ExpiresAt = *card.ExpiresAt
		}
		if g.Status == "active" && !g.ExpiresAt.After(now) {
			card.Status = "expired"
			p.SyncStatus = "awaiting_expiry"
			if !card.Enabled {
				continue
			}
		}
		projected := grantExpiry(g, now, p.DurationDays, loc)
		card.ProjectedExpiresAt = &projected
		card.Included = fullyIncluded(card.Members, base)
		card.Unavailable = card.Unavailable || len(card.Members) == 0
		card.OwnedLibraryIDs = []string{}
		for _, m := range card.Members {
			if base[m.LibraryID] || owned[m.LibraryID] {
				card.OwnedLibraryIDs = append(card.OwnedLibraryIDs, m.LibraryID)
			}
		}
		visible = append(visible, card)
	}
	p.Data = visible
}

func fullyIncluded(members []models.HiddenLibraryMember, base map[string]bool) bool {
	for _, m := range members {
		if !base[m.LibraryID] {
			return false
		}
	}
	return len(members) > 0
}

func membersAvailable(members []models.HiddenLibraryMember, libs map[string]policy.MediaLibraryOption) bool {
	for _, m := range members {
		if _, ok := libs[m.LibraryID]; !ok {
			return false
		}
	}
	return len(members) > 0
}
