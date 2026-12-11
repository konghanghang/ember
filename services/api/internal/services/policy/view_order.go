package policy

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/models"
)

var (
	ErrViewOrderMismatch    = errors.New("媒体库列表已变化，请刷新后重试")
	ErrViewOrderUnavailable = errors.New("媒体库顺序暂时不可用，请稍后重试")
)

type viewOrderEmbyClient interface {
	GetUserViews(userID string) ([]embyint.EmbyLibrary, error)
	GetUserConfigurationRaw(embyUserID string) (map[string]any, error)
	SetUserConfigurationRaw(embyUserID string, configuration map[string]any) error
}

// UserViewOrderItem 是用户首页可见的单个媒体库视图。
type UserViewOrderItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// UserViewOrder 按 Emby 当前返回顺序列出用户可见媒体库。
type UserViewOrder struct {
	Libraries []UserViewOrderItem `json:"libraries"`
}

// ViewOrderService 读写 Emby UserConfiguration.OrderedViews；顺序只保存在 Emby，Ember 不落库。
type ViewOrderService struct {
	emby          viewOrderEmbyClient
	resolveEmbyID func(userID string) (string, error)
}

// NewViewOrderService 使用数据库中的用户绑定关系创建媒体库顺序服务。
func NewViewOrderService(emby viewOrderEmbyClient) *ViewOrderService {
	return NewViewOrderServiceWithDeps(emby, lookupUserEmbyID)
}

// NewViewOrderServiceWithDeps 以可替换的 Emby 客户端与用户映射创建服务，供测试注入。
func NewViewOrderServiceWithDeps(emby viewOrderEmbyClient, resolve func(userID string) (string, error)) *ViewOrderService {
	return &ViewOrderService{emby: emby, resolveEmbyID: resolve}
}

// GetUserViewOrder 返回用户当前可见媒体库，顺序以 Emby Views 返回为准。
func (s *ViewOrderService) GetUserViewOrder(userID string) (*UserViewOrder, error) {
	embyID, err := s.embyIDFor(userID)
	if err != nil {
		return nil, err
	}
	views, err := s.emby.GetUserViews(embyID)
	if err != nil {
		return nil, unavailableViewOrder("read_views", userID, embyID, err)
	}
	return buildUserViewOrder(views), nil
}

// SaveUserViewOrder 校验提交集合与当前可见库一致后，只替换 OrderedViews 并整体写回 Emby。
// 原 OrderedViews 中未在本次提交里的 ID（如未展示的合集视图）按原相对顺序追加，避免丢失其位置。
func (s *ViewOrderService) SaveUserViewOrder(userID string, libraryIDs []string) (*UserViewOrder, error) {
	embyID, err := s.embyIDFor(userID)
	if err != nil {
		return nil, err
	}
	views, err := s.emby.GetUserViews(embyID)
	if err != nil {
		return nil, unavailableViewOrder("read_views", userID, embyID, err)
	}
	ordered, ok := normalizeSubmittedViewOrder(libraryIDs, views)
	if !ok {
		log.Printf("[ViewOrder] 提交顺序与当前可见库不一致: userId=%s embyId=%s submitted=%d visible=%d", userID, embyID, len(libraryIDs), len(views))
		return nil, ErrViewOrderMismatch
	}

	configuration, err := s.emby.GetUserConfigurationRaw(embyID)
	if err != nil {
		return nil, unavailableViewOrder("read_configuration", userID, embyID, err)
	}
	configuration["OrderedViews"] = mergeOrderedViews(ordered, configuration["OrderedViews"])
	if err := s.emby.SetUserConfigurationRaw(embyID, configuration); err != nil {
		return nil, unavailableViewOrder("write_configuration", userID, embyID, err)
	}
	log.Printf("[ViewOrder] 已保存用户媒体库顺序: userId=%s embyId=%s libraries=%d", userID, embyID, len(ordered))

	return s.GetUserViewOrder(userID)
}

func (s *ViewOrderService) embyIDFor(userID string) (string, error) {
	embyID, err := s.resolveEmbyID(userID)
	if err != nil {
		return "", err
	}
	embyID = strings.TrimSpace(embyID)
	if embyID == "" {
		return "", ErrUserEmbyNotBound
	}
	return embyID, nil
}

func buildUserViewOrder(views []embyint.EmbyLibrary) *UserViewOrder {
	items := make([]UserViewOrderItem, 0, len(views))
	for _, view := range views {
		items = append(items, UserViewOrderItem{ID: view.ID, Name: view.Name, Type: view.Type})
	}
	return &UserViewOrder{Libraries: items}
}

// normalizeSubmittedViewOrder 要求提交的 ID 与当前可见库一一对应，不允许缺失、多余、重复或空值。
func normalizeSubmittedViewOrder(libraryIDs []string, views []embyint.EmbyLibrary) ([]string, bool) {
	if len(libraryIDs) != len(views) {
		return nil, false
	}
	visible := make(map[string]struct{}, len(views))
	for _, view := range views {
		visible[view.ID] = struct{}{}
	}
	seen := make(map[string]struct{}, len(libraryIDs))
	ordered := make([]string, 0, len(libraryIDs))
	for _, raw := range libraryIDs {
		id := strings.TrimSpace(raw)
		if _, ok := visible[id]; !ok {
			return nil, false
		}
		if _, dup := seen[id]; dup {
			return nil, false
		}
		seen[id] = struct{}{}
		ordered = append(ordered, id)
	}
	return ordered, true
}

func mergeOrderedViews(ordered []string, previous any) []string {
	merged := append([]string{}, ordered...)
	seen := make(map[string]struct{}, len(ordered))
	for _, id := range ordered {
		seen[id] = struct{}{}
	}
	for _, id := range stringSlicePolicyValue(previous) {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		merged = append(merged, id)
	}
	return merged
}

func unavailableViewOrder(stage, userID, embyID string, err error) error {
	log.Printf("[ViewOrder] Emby 媒体库顺序操作失败: stage=%s userId=%s embyId=%s err=%v", stage, userID, embyID, err)
	return fmt.Errorf("%w: %v", ErrViewOrderUnavailable, err)
}

// lookupUserEmbyID 读取本地用户绑定的 emby_id；用户不存在时返回 gorm.ErrRecordNotFound。
func lookupUserEmbyID(userID string) (string, error) {
	var user models.User
	if err := db.DB.Select("id", "emby_id").Where("id = ?", userID).First(&user).Error; err != nil {
		return "", err
	}
	return user.EmbyID, nil
}
