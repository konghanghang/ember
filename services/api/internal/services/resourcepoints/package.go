package resourcepoints

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/konghang/ember/backend/internal/async"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/audit"
	"github.com/konghang/ember/backend/internal/services/policy"
	"github.com/oklog/ulid/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 原单库沿用原始 ID。只有尚未被编辑的旧配置允许省略版本，防止旧页面覆盖新包。
func matchesConfigVersion(c models.HiddenLibraryConfig, version int64) bool {
	return c.ConfigVersion == version || (version == 0 && c.ConfigVersion == 1 && c.LibraryType != "bundle")
}

func packageMembers(db *gorm.DB, id string) ([]models.HiddenLibraryMember, error) {
	var members []models.HiddenLibraryMember
	err := db.Where("package_id=?", id).Order("library_id").Find(&members).Error
	return members, err
}

// 配置锁与兑换的共享锁互斥。旧版 PUT 可按真实库 ID 首次建立单库配置。
func lockPackage(tx *gorm.DB, id string, version int64, legacy bool) (models.HiddenLibraryConfig, error) {
	if id == "" {
		return models.HiddenLibraryConfig{LibraryID: ulid.Make().String()}, nil
	}
	var cfg models.HiddenLibraryConfig
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("library_id=?", id).Take(&cfg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if legacy {
			return models.HiddenLibraryConfig{LibraryID: id}, nil
		}
		return cfg, ErrNotFound
	}
	if err != nil {
		return cfg, err
	}
	if !matchesConfigVersion(cfg, version) || (!legacy && version == 0) {
		return cfg, ErrOfferChanged
	}
	return cfg, nil
}

func (s *Service) SaveLibrary(ctx context.Context, id string, in LibraryInput) (Card, error) {
	in.Description = strings.TrimSpace(in.Description)
	in.LibraryName = strings.TrimSpace(in.LibraryName)
	legacy := id != "" && in.ConfigVersion == 0 && in.LibraryIDs == nil && in.LibraryName == ""
	if in.Enabled == nil || in.PointsPerMonth < 1 || in.PointsPerMonth > 1000000 || in.SortOrder < 0 || in.SortOrder > 1000000 ||
		utf8.RuneCountInString(in.Description) > 500 || !safeReviewText(in.Description) || in.ConfigVersion < 0 {
		return Card{}, ErrInvalid
	}
	if legacy {
		in.LibraryIDs = []string{id}
	} else if in.LibraryName == "" || utf8.RuneCountInString(in.LibraryName) > 200 || !safeReviewText(in.LibraryName) ||
		len(in.LibraryIDs) == 0 || (id == "" && in.ConfigVersion != 0) {
		return Card{}, ErrInvalid
	}
	slices.Sort(in.LibraryIDs)
	if in.LibraryIDs[0] == "" || len(slices.Compact(in.LibraryIDs)) != len(in.LibraryIDs) {
		return Card{}, ErrInvalid
	}
	current, err := s.inventory()
	if err != nil {
		return Card{}, err
	}
	var card Card
	var holders []models.User
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cfg, err := lockPackage(tx, id, in.ConfigVersion, legacy)
		if err != nil {
			return err
		}
		card.HiddenLibraryConfig = cfg
		changed, err := card.configurePackage(tx, in, current, legacy)
		if err != nil || !changed {
			return err
		}
		holders, err = updateHolders(ctx, tx, card.LibraryID, in, card.Members)
		return err
	})
	if err != nil {
		return Card{}, err
	}
	// 先提交再消费，关闭定时调度的实例也要及时同步，失败保留任务供重试。
	if len(holders) > 0 {
		async.SafeGoCtx(ctx, "hidden_library.package_update", func(ctx context.Context) {
			for _, u := range holders {
				if !u.IsAdmin() && u.EmbyID != "" {
					s.processSync(ctx, u.ID)
				}
			}
		})
	}
	audit.Target(ctx, "hidden-libraries", card.LibraryID, card.LibraryName)
	logging.InfoCtx(ctx, "[HiddenLibrary] 保存兑换包 packageId=%s version=%d members=%d", card.LibraryID, card.ConfigVersion, len(card.Members))
	return card, nil
}

func (card *Card) configurePackage(tx *gorm.DB, in LibraryInput, current map[string]policy.MediaLibraryOption, legacy bool) (bool, error) {
	id := card.LibraryID
	create := card.ConfigVersion == 0
	var old []models.HiddenLibraryMember
	var err error
	if !create {
		old, err = packageMembers(tx, id)
		if err != nil {
			return false, err
		}
	}
	previous := make(map[string]models.HiddenLibraryMember, len(old))
	oldIDs := make([]string, 0, len(old))
	for _, m := range old {
		previous[m.LibraryID] = m
		oldIDs = append(oldIDs, m.LibraryID)
	}
	changed := !create && !sameSelection(oldIDs, in.LibraryIDs)
	if changed && in.ConfirmedActiveCount == nil {
		return false, ErrOfferChanged
	}
	for _, libID := range in.LibraryIDs {
		lib, found := current[libID]
		if !found {
			// 允许原样停售缺失库，不因清单缺项自动收回同包其他已购权益。
			if create || changed || *in.Enabled {
				return false, ErrLibraryMissing
			}
			card.Members = append(card.Members, previous[libID])
			continue
		}
		card.Members = append(card.Members, models.HiddenLibraryMember{PackageID: id, LibraryID: libID, LibraryName: lib.Name, LibraryType: lib.Type})
	}
	card.LibraryName, card.LibraryType = in.LibraryName, "bundle"
	if legacy {
		card.LibraryName, card.LibraryType = card.Members[0].LibraryName, card.Members[0].LibraryType
	}
	card.Description, card.SortOrder = in.Description, in.SortOrder
	card.PointsPerMonth, card.Enabled = in.PointsPerMonth, *in.Enabled
	wasUnavailable := card.Unavailable
	card.Unavailable = len(card.Members) == 1 && !membersAvailable(card.Members, current)
	card.ConfigVersion++
	if create {
		err = tx.Create(&card.HiddenLibraryConfig).Error
	} else {
		err = tx.Select("library_name", "library_type", "config_version", "points_per_month", "description", "sort_order", "enabled", "unavailable", "updated_at").Updates(&card.HiddenLibraryConfig).Error
	}
	if err != nil {
		return false, err
	}
	if slices.Equal(old, card.Members) {
		return wasUnavailable != card.Unavailable, nil
	}
	if !create {
		if err = tx.Where("package_id=?", id).Delete(&models.HiddenLibraryMember{}).Error; err != nil {
			return false, err
		}
	}
	if err = tx.Create(&card.Members).Error; err != nil {
		return false, err
	}
	return changed || wasUnavailable != card.Unavailable, nil
}

// 只保存用户实际持有期间获得的成员，不为已撤销或过期的包追记后续新增库。
func rememberMembers(tx *gorm.DB, userID string, members []models.HiddenLibraryMember) error {
	rows := make([]models.UserHiddenLibraryHistory, 0, len(members))
	for _, m := range members {
		rows = append(rows, models.UserHiddenLibraryHistory{UserID: userID, LibraryID: m.LibraryID})
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

// 配置行排他锁阻止新兑换插入。与撤销、到期共用用户锁，按固定顺序重算有效持有人。
func updateHolders(ctx context.Context, tx *gorm.DB, id string, in LibraryInput, members []models.HiddenLibraryMember) ([]models.User, error) {
	var users []models.User
	err := tx.Model(&models.User{}).Select("users.id,users.role,users.emby_id,users.plan_group").
		Joins("JOIN user_hidden_library_grants g ON g.user_id=users.id").
		Where("g.library_id=? AND g.status='active' AND g.expires_at>?", id, time.Now()).
		Order("users.id").Clauses(clause.Locking{Strength: "UPDATE"}).Find(&users).Error
	if err != nil {
		return nil, err
	}
	if in.ConfirmedActiveCount != nil && *in.ConfirmedActiveCount != int64(len(users)) {
		return nil, ErrOfferChanged
	}
	for i := range users {
		if err = rememberMembers(tx, users[i].ID, members); err != nil {
			return nil, err
		}
		if err = policy.EnqueueUserPolicySyncTx(ctx, tx, &users[i], "hidden_library_package_updated"); err != nil {
			return nil, err
		}
	}
	audit.Reason(ctx, fmt.Sprintf("调整兑换包权益，涉及 %d 名有效用户", len(users)))
	return users, nil
}
