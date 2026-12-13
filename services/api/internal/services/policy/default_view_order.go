package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/konghang/ember/backend/internal/async"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DefaultViewOrderSettingKey 是全局默认媒体库顺序在 settings 表中的键，值为媒体库 Guid 的 JSON 数组。
const DefaultViewOrderSettingKey = "emby_default_view_order"

const (
	DefaultViewOrderStatusIdle      = "idle"
	DefaultViewOrderStatusRunning   = "running"
	DefaultViewOrderStatusCompleted = "completed"

	defaultViewOrderErrorSummaryLimit = 200
)

var (
	ErrDefaultViewOrderNotConfigured = errors.New("尚未配置默认媒体库顺序")
	ErrDefaultViewOrderBatchRunning  = errors.New("默认媒体库顺序正在批量应用，请稍后再试")
	ErrDefaultViewOrderNoFailures    = errors.New("最近一次批量应用没有失败用户")
	ErrDefaultViewOrderStoreMissing  = errors.New("默认媒体库顺序存储不可用")
)

// DefaultViewOrder 是管理端默认顺序视图：全部当前 Emby 媒体库，已保存顺序在前。
type DefaultViewOrder struct {
	Configured bool                 `json:"configured"`
	Libraries  []MediaLibraryOption `json:"libraries"`
}

// DefaultViewOrderApplyPreview 是批量应用前的影响人数预览。
type DefaultViewOrderApplyPreview struct {
	AffectedUserCount int `json:"affectedUserCount"`
}

// DefaultViewOrderApplyFailure 记录批量中单个用户的失败摘要。
type DefaultViewOrderApplyFailure struct {
	UserID   string `json:"userId"`
	Username string `json:"username"`
	Error    string `json:"error"`
}

// DefaultViewOrderApplyStatus 是最近一次批量应用的进程内状态；completed 为已处理（含失败）的用户数。
type DefaultViewOrderApplyStatus struct {
	Status     string                         `json:"status"`
	Total      int                            `json:"total"`
	Completed  int                            `json:"completed"`
	Failed     int                            `json:"failed"`
	StartedAt  *time.Time                     `json:"startedAt,omitempty"`
	FinishedAt *time.Time                     `json:"finishedAt,omitempty"`
	Failures   []DefaultViewOrderApplyFailure `json:"failures"`
}

// ViewOrderTargetUser 是写入默认顺序所需的用户快照。
type ViewOrderTargetUser struct {
	ID        string
	Username  string
	EmbyID    string
	PlanGroup *string
}

type defaultViewOrderStore interface {
	LoadDefaultViewOrder() ([]string, error)
	SaveDefaultViewOrder(libraryIDs []string, updatedByUserID string) error
}

type viewOrderConfigurationClient interface {
	GetUserConfigurationRaw(embyUserID string) (map[string]any, error)
	SetUserConfigurationRaw(embyUserID string, configuration map[string]any) error
}

// DefaultViewOrderDeps 汇总默认顺序服务的外部依赖，便于测试替换。
type DefaultViewOrderDeps struct {
	Store            defaultViewOrderStore
	ListLibraries    func() ([]MediaLibraryOption, error)
	NewClient        func() viewOrderConfigurationClient
	ResolveEnabled   func(ctx context.Context, userID string, planGroup *string) ([]string, error)
	ListTargetUsers  func() ([]ViewOrderTargetUser, error)
	CountTargetUsers func() (int, error)
	Run              func(ctx context.Context, name string, fn func(context.Context))
	Now              func() time.Time
}

// DefaultViewOrderService 维护全局默认媒体库顺序，并负责新用户写入与进程内批量应用。
// 批量状态只保存在内存，必须以进程内单例使用。
type DefaultViewOrderService struct {
	deps DefaultViewOrderDeps

	mu    sync.Mutex
	batch defaultViewOrderBatch
}

type defaultViewOrderBatch struct {
	status        DefaultViewOrderApplyStatus
	failedTargets []ViewOrderTargetUser
}

var (
	sharedDefaultViewOrderOnce    sync.Once
	sharedDefaultViewOrderService *DefaultViewOrderService
)

// GetSharedDefaultViewOrderService 返回进程内唯一的默认顺序服务，保证批量互斥与状态在请求间共享。
func GetSharedDefaultViewOrderService() *DefaultViewOrderService {
	sharedDefaultViewOrderOnce.Do(func() {
		sharedDefaultViewOrderService = NewDefaultViewOrderService(DefaultViewOrderDeps{})
	})
	return sharedDefaultViewOrderService
}

// NewDefaultViewOrderService 创建默认顺序服务；未注入的依赖使用数据库与共享 Emby 客户端。
func NewDefaultViewOrderService(deps DefaultViewOrderDeps) *DefaultViewOrderService {
	if deps.Store == nil {
		deps.Store = gormDefaultViewOrderStore{}
	}
	if deps.ListLibraries == nil {
		deps.ListLibraries = func() ([]MediaLibraryOption, error) {
			return NewService(embyint.GetSharedService()).GetAdminMediaLibraries()
		}
	}
	if deps.NewClient == nil {
		deps.NewClient = func() viewOrderConfigurationClient { return embyint.GetSharedService() }
	}
	if deps.ResolveEnabled == nil {
		deps.ResolveEnabled = func(ctx context.Context, userID string, planGroup *string) ([]string, error) {
			return NewService(embyint.GetSharedService()).resolveUserEnabledLibraryIDs(ctx, userID, planGroup)
		}
	}
	if deps.ListTargetUsers == nil {
		deps.ListTargetUsers = listDefaultViewOrderTargetUsers
	}
	if deps.CountTargetUsers == nil {
		deps.CountTargetUsers = countDefaultViewOrderTargetUsers
	}
	if deps.Run == nil {
		deps.Run = async.SafeGoCtx
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	service := &DefaultViewOrderService{deps: deps}
	service.batch.status = DefaultViewOrderApplyStatus{Status: DefaultViewOrderStatusIdle, Failures: []DefaultViewOrderApplyFailure{}}
	return service
}

// GetDefaultViewOrder 返回全部当前媒体库：已保存顺序在前，未列入的库按 Emby 列表顺序追加，已删除的库静默忽略。
func (s *DefaultViewOrderService) GetDefaultViewOrder() (*DefaultViewOrder, error) {
	saved, err := s.deps.Store.LoadDefaultViewOrder()
	if err != nil {
		return nil, err
	}
	libraries, err := s.deps.ListLibraries()
	if err != nil {
		return nil, err
	}
	return &DefaultViewOrder{
		Configured: len(saved) > 0,
		Libraries:  arrangeLibrariesByDefaultOrder(libraries, saved),
	}, nil
}

// SaveDefaultViewOrder 要求提交 ID 恰为当前全部媒体库的一个排列，保存后只影响之后的新用户。
func (s *DefaultViewOrderService) SaveDefaultViewOrder(ctx context.Context, libraryIDs []string, updatedByUserID string) (*DefaultViewOrder, error) {
	libraries, err := s.deps.ListLibraries()
	if err != nil {
		return nil, err
	}
	ordered, ok := normalizeDefaultViewOrderSubmission(libraryIDs, libraries)
	if !ok {
		logging.InfoCtx(ctx, "[DefaultViewOrder] 提交顺序与当前媒体库不一致: submitted=%d libraries=%d", len(libraryIDs), len(libraries))
		return nil, ErrViewOrderMismatch
	}
	if err := s.deps.Store.SaveDefaultViewOrder(ordered, updatedByUserID); err != nil {
		return nil, err
	}
	logging.InfoCtx(ctx, "[DefaultViewOrder] 已保存默认媒体库顺序: libraries=%d updatedBy=%s", len(ordered), updatedByUserID)
	return &DefaultViewOrder{
		Configured: len(ordered) > 0,
		Libraries:  arrangeLibrariesByDefaultOrder(libraries, ordered),
	}, nil
}

// PreviewApply 返回批量应用将覆盖的用户数（普通用户且已绑定 Emby，含禁用与过期）。
func (s *DefaultViewOrderService) PreviewApply() (*DefaultViewOrderApplyPreview, error) {
	count, err := s.deps.CountTargetUsers()
	if err != nil {
		return nil, err
	}
	return &DefaultViewOrderApplyPreview{AffectedUserCount: count}, nil
}

// StartApply 快照当前默认顺序与目标用户后在后台串行写入；同一时间只允许一个批量。
func (s *DefaultViewOrderService) StartApply(ctx context.Context) (*DefaultViewOrderApplyStatus, error) {
	return s.startBatch(ctx, "apply", func() ([]ViewOrderTargetUser, error) {
		return s.deps.ListTargetUsers()
	})
}

// RetryFailed 以当前默认顺序重新处理最近一次批量中失败的用户。
func (s *DefaultViewOrderService) RetryFailed(ctx context.Context) (*DefaultViewOrderApplyStatus, error) {
	return s.startBatch(ctx, "retry_failed", func() ([]ViewOrderTargetUser, error) {
		if len(s.batch.failedTargets) == 0 {
			return nil, ErrDefaultViewOrderNoFailures
		}
		return append([]ViewOrderTargetUser(nil), s.batch.failedTargets...), nil
	})
}

// ApplyStatus 返回最近一次批量的状态副本；进程启动后未执行过批量时为 idle。
func (s *DefaultViewOrderService) ApplyStatus() *DefaultViewOrderApplyStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusSnapshotLocked()
}

// ApplyToNewUser 在新用户创建成功后写入默认顺序；未配置时跳过，任何失败只记日志，不影响创建结果。
func (s *DefaultViewOrderService) ApplyToNewUser(ctx context.Context, user ViewOrderTargetUser) {
	order, err := s.deps.Store.LoadDefaultViewOrder()
	if err != nil {
		logging.InfoCtx(ctx, "[DefaultViewOrder] 新用户写入默认顺序失败: userId=%s embyId=%s stage=load_default err=%v", user.ID, user.EmbyID, err)
		return
	}
	if len(order) == 0 {
		return
	}
	enabledCount, err := s.applyToUser(ctx, s.deps.NewClient(), order, user)
	if err != nil {
		logging.InfoCtx(ctx, "[DefaultViewOrder] 新用户写入默认顺序失败: userId=%s embyId=%s enabled=%d err=%s", user.ID, user.EmbyID, enabledCount, summarizeViewOrderError(err))
		return
	}
	logging.InfoCtx(ctx, "[DefaultViewOrder] 新用户已写入默认顺序: userId=%s embyId=%s enabled=%d", user.ID, user.EmbyID, enabledCount)
}

func (s *DefaultViewOrderService) loadConfiguredOrder() ([]string, error) {
	order, err := s.deps.Store.LoadDefaultViewOrder()
	if err != nil {
		return nil, err
	}
	if len(order) == 0 {
		return nil, ErrDefaultViewOrderNotConfigured
	}
	return order, nil
}

// startBatch 在互斥锁内校验无运行中批量、快照默认顺序与目标用户并置为 running，释放锁后再启动后台执行。
// loadTargets 在持锁状态下调用。
func (s *DefaultViewOrderService) startBatch(ctx context.Context, kind string, loadTargets func() ([]ViewOrderTargetUser, error)) (*DefaultViewOrderApplyStatus, error) {
	s.mu.Lock()
	if s.batch.status.Status == DefaultViewOrderStatusRunning {
		s.mu.Unlock()
		return nil, ErrDefaultViewOrderBatchRunning
	}
	order, err := s.loadConfiguredOrder()
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	targets, err := loadTargets()
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	startedAt := s.deps.Now()
	s.batch = defaultViewOrderBatch{status: DefaultViewOrderApplyStatus{
		Status:    DefaultViewOrderStatusRunning,
		Total:     len(targets),
		StartedAt: &startedAt,
		Failures:  []DefaultViewOrderApplyFailure{},
	}}
	snapshot := s.statusSnapshotLocked()
	s.mu.Unlock()

	logging.InfoCtx(ctx, "[DefaultViewOrder] 批量应用开始: kind=%s users=%d libraries=%d", kind, len(targets), len(order))
	s.deps.Run(ctx, "policy.applyDefaultViewOrder", func(ctx context.Context) {
		s.runBatch(ctx, kind, order, targets, startedAt)
	})
	return snapshot, nil
}

// runBatch 逐个用户串行写入，不并发访问 Emby；单个用户失败只记入失败列表。
// 收尾放在 defer 中，执行体 panic 时批量也会结束，避免状态永久停留在 running。
func (s *DefaultViewOrderService) runBatch(ctx context.Context, kind string, order []string, targets []ViewOrderTargetUser, startedAt time.Time) {
	defer s.finishBatch(ctx, kind, len(targets), startedAt)
	client := s.deps.NewClient()
	for _, target := range targets {
		_, err := s.applyToUser(ctx, client, order, target)
		s.recordBatchResult(ctx, target, err)
	}
}

func (s *DefaultViewOrderService) finishBatch(ctx context.Context, kind string, total int, startedAt time.Time) {
	s.mu.Lock()
	finishedAt := s.deps.Now()
	s.batch.status.Status = DefaultViewOrderStatusCompleted
	s.batch.status.FinishedAt = &finishedAt
	completed := s.batch.status.Completed
	failed := s.batch.status.Failed
	s.mu.Unlock()
	logging.InfoCtx(ctx, "[DefaultViewOrder] 批量应用结束: kind=%s users=%d processed=%d succeeded=%d failed=%d duration=%s",
		kind, total, completed, completed-failed, failed, finishedAt.Sub(startedAt))
}

func (s *DefaultViewOrderService) recordBatchResult(ctx context.Context, target ViewOrderTargetUser, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batch.status.Completed++
	if err == nil {
		return
	}
	summary := summarizeViewOrderError(err)
	logging.InfoCtx(ctx, "[DefaultViewOrder] 批量应用单用户失败: userId=%s embyId=%s err=%s", target.ID, target.EmbyID, summary)
	s.batch.status.Failed++
	s.batch.status.Failures = append(s.batch.status.Failures, DefaultViewOrderApplyFailure{
		UserID:   target.ID,
		Username: target.Username,
		Error:    summary,
	})
	s.batch.failedTargets = append(s.batch.failedTargets, target)
}

func (s *DefaultViewOrderService) statusSnapshotLocked() *DefaultViewOrderApplyStatus {
	snapshot := s.batch.status
	snapshot.Failures = append([]DefaultViewOrderApplyFailure{}, s.batch.status.Failures...)
	return &snapshot
}

// applyToUser 计算用户可见库的默认顺序，只替换 OrderedViews 后整体写回；配置缺失时不写入。
// 返回可见库数量供日志使用。
func (s *DefaultViewOrderService) applyToUser(ctx context.Context, client viewOrderConfigurationClient, order []string, user ViewOrderTargetUser) (int, error) {
	embyID := strings.TrimSpace(user.EmbyID)
	if embyID == "" {
		return 0, ErrUserEmbyNotBound
	}
	enabled, err := s.deps.ResolveEnabled(ctx, user.ID, user.PlanGroup)
	if err != nil {
		return 0, err
	}
	ordered := buildUserDefaultViewOrder(order, enabled)
	if len(ordered) == 0 {
		return 0, nil
	}
	if client == nil {
		return len(enabled), errors.New("Emby 客户端不可用")
	}
	configuration, err := client.GetUserConfigurationRaw(embyID)
	if err != nil {
		return len(enabled), fmt.Errorf("读取 Emby 用户配置失败: %w", err)
	}
	if configuration == nil {
		return len(enabled), embyint.ErrEmbyUserConfigurationMissing
	}
	configuration["OrderedViews"] = mergeOrderedViews(ordered, nil, configuration["OrderedViews"])
	if err := client.SetUserConfigurationRaw(embyID, configuration); err != nil {
		return len(enabled), fmt.Errorf("写入 Emby 用户配置失败: %w", err)
	}
	return len(enabled), nil
}

// buildUserDefaultViewOrder 先按默认顺序排列用户可见库，再追加不在默认顺序中的可见库（保持其原相对顺序）。
func buildUserDefaultViewOrder(defaultOrder, enabled []string) []string {
	enabledSet := make(map[string]struct{}, len(enabled))
	for _, id := range enabled {
		if id = strings.TrimSpace(id); id != "" {
			enabledSet[id] = struct{}{}
		}
	}
	ordered := make([]string, 0, len(enabledSet))
	seen := make(map[string]struct{}, len(enabledSet))
	appendID := func(id string) {
		id = strings.TrimSpace(id)
		if _, ok := enabledSet[id]; !ok {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		ordered = append(ordered, id)
	}
	for _, id := range defaultOrder {
		appendID(id)
	}
	for _, id := range enabled {
		appendID(id)
	}
	return ordered
}

// arrangeLibrariesByDefaultOrder 按已保存顺序排列当前媒体库，未列入的库保持原列表顺序排在末尾。
func arrangeLibrariesByDefaultOrder(libraries []MediaLibraryOption, saved []string) []MediaLibraryOption {
	byID := mediaLibraryOptionMap(libraries)
	arranged := make([]MediaLibraryOption, 0, len(libraries))
	placed := make(map[string]struct{}, len(libraries))
	for _, id := range saved {
		option, ok := byID[id]
		if !ok {
			continue
		}
		if _, dup := placed[id]; dup {
			continue
		}
		placed[id] = struct{}{}
		arranged = append(arranged, option)
	}
	for _, option := range libraries {
		if _, ok := placed[option.ID]; ok {
			continue
		}
		placed[option.ID] = struct{}{}
		arranged = append(arranged, option)
	}
	return arranged
}

// normalizeDefaultViewOrderSubmission 要求提交 ID 与当前媒体库一一对应，不允许缺失、多余、重复或空值。
func normalizeDefaultViewOrderSubmission(libraryIDs []string, libraries []MediaLibraryOption) ([]string, bool) {
	if len(libraryIDs) != len(libraries) {
		return nil, false
	}
	known := make(map[string]struct{}, len(libraries))
	for _, library := range libraries {
		known[library.ID] = struct{}{}
	}
	seen := make(map[string]struct{}, len(libraryIDs))
	ordered := make([]string, 0, len(libraryIDs))
	for _, raw := range libraryIDs {
		id := strings.TrimSpace(raw)
		if _, ok := known[id]; !ok || id == "" {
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

// summarizeViewOrderError 截断错误文本，避免把外部响应体完整写入状态或日志。
func summarizeViewOrderError(err error) string {
	if err == nil {
		return ""
	}
	runes := []rune(err.Error())
	if len(runes) > defaultViewOrderErrorSummaryLimit {
		return string(runes[:defaultViewOrderErrorSummaryLimit]) + "..."
	}
	return string(runes)
}

// resolveUserEnabledLibraryIDs 解析用户有效分组后返回其实际启用的媒体库 ID。
func (s *Service) resolveUserEnabledLibraryIDs(ctx context.Context, userID string, planGroup *string) ([]string, error) {
	planGroupKey, err := resolveEffectivePlanGroupKey(s.db, planGroup)
	if err != nil {
		return nil, normalizePolicyError("解析用户有效分组失败", err)
	}
	return s.resolveEnabledLibraryIDs(ctx, userID, planGroupKey)
}

func defaultViewOrderTargetQuery() *gorm.DB {
	return db.DB.Model(&models.User{}).
		Where("role = ?", "user").
		Where("COALESCE(emby_id, '') <> ''")
}

func listDefaultViewOrderTargetUsers() ([]ViewOrderTargetUser, error) {
	if db.DB == nil {
		return nil, ErrDefaultViewOrderStoreMissing
	}
	var users []models.User
	if err := defaultViewOrderTargetQuery().
		Select("id", "username", "emby_id", "plan_group").
		Order("created_at ASC, id ASC").
		Find(&users).Error; err != nil {
		return nil, err
	}
	targets := make([]ViewOrderTargetUser, 0, len(users))
	for _, user := range users {
		targets = append(targets, ViewOrderTargetUser{ID: user.ID, Username: user.Username, EmbyID: user.EmbyID, PlanGroup: user.PlanGroup})
	}
	return targets, nil
}

func countDefaultViewOrderTargetUsers() (int, error) {
	if db.DB == nil {
		return 0, ErrDefaultViewOrderStoreMissing
	}
	var count int64
	if err := defaultViewOrderTargetQuery().Count(&count).Error; err != nil {
		return 0, err
	}
	return int(count), nil
}

type gormDefaultViewOrderStore struct{}

// LoadDefaultViewOrder 读取默认顺序；记录不存在或为空时返回空切片表示未配置。
func (gormDefaultViewOrderStore) LoadDefaultViewOrder() ([]string, error) {
	if db.DB == nil {
		return nil, ErrDefaultViewOrderStoreMissing
	}
	var setting models.Setting
	err := db.DB.Select("key", "value").Where("key = ?", DefaultViewOrderSettingKey).First(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeDefaultViewOrder(setting.Value)
}

// SaveDefaultViewOrder 以 JSON 数组覆盖写入默认顺序。
func (gormDefaultViewOrderStore) SaveDefaultViewOrder(libraryIDs []string, updatedByUserID string) error {
	if db.DB == nil {
		return ErrDefaultViewOrderStoreMissing
	}
	value, err := json.Marshal(libraryIDs)
	if err != nil {
		return err
	}
	setting := models.Setting{Key: DefaultViewOrderSettingKey, Value: string(value)}
	if updatedBy := strings.TrimSpace(updatedByUserID); updatedBy != "" {
		setting.UpdatedByUserID = &updatedBy
	}
	return db.DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "key"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"value":              setting.Value,
			"is_encrypted":       false,
			"updated_by_user_id": setting.UpdatedByUserID,
			"updated_at":         gorm.Expr("CURRENT_TIMESTAMP"),
		}),
	}).Create(&setting).Error
}

// decodeDefaultViewOrder 解析 JSON 数组并去除空值与重复项；空字符串视为未配置。
func decodeDefaultViewOrder(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, fmt.Errorf("解析默认媒体库顺序失败: %w", err)
	}
	seen := make(map[string]struct{}, len(ids))
	cleaned := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		cleaned = append(cleaned, id)
	}
	return cleaned, nil
}
