// Package p115ops 提供 115 直连播放的管理员运维能力：转存任务查询与 playback 容量清理。
package p115ops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"gorm.io/gorm"
)

const (
	defaultTransferTaskPageSize = 20
	maxTransferTaskPageSize     = 100
	transferTaskDateLayout      = "2006-01-02"
)

var (
	// ErrTransferTaskQueryInvalid 表示状态、日期或日期范围参数非法。
	ErrTransferTaskQueryInvalid = errors.New("转存任务查询参数无效")
	// ErrTransferTaskStoreUnavailable 表示数据库查询失败，不透出底层错误文本。
	ErrTransferTaskStoreUnavailable = errors.New("转存任务暂时无法查询")
)

var validTransferTaskStatuses = map[string]bool{
	string(models.PlaybackTransferTaskStatusPending):      true,
	string(models.PlaybackTransferTaskStatusInitializing): true,
	string(models.PlaybackTransferTaskStatusChallenging):  true,
	string(models.PlaybackTransferTaskStatusVerifying):    true,
	string(models.PlaybackTransferTaskStatusSucceeded):    true,
	string(models.PlaybackTransferTaskStatusFailed):       true,
}

// TransferTaskQuery 是管理员转存任务筛选条件；日期为业务时区自然日，结束日包含当天。
type TransferTaskQuery struct {
	Status            string `form:"status"`
	Username          string `form:"username"`
	PlaybackAccountID string `form:"playbackAccountId"`
	SourceAccountID   string `form:"sourceAccountId"`
	StartDate         string `form:"startDate"`
	EndDate           string `form:"endDate"`
	Page              int    `form:"page"`
	PageSize          int    `form:"pageSize"`
}

// TransferTaskItem 是对管理员展示的转存任务，不含 SHA1、目标文件 ID、提取码与目录 ID。
type TransferTaskItem struct {
	ID                   string     `json:"id"`
	UserID               *string    `json:"userId,omitempty"`
	Username             *string    `json:"username,omitempty"`
	SourceAccountID      string     `json:"sourceAccountId"`
	SourceAccountAlias   string     `json:"sourceAccountAlias"`
	PlaybackAccountID    string     `json:"playbackAccountId"`
	PlaybackAccountAlias string     `json:"playbackAccountAlias"`
	FileName             string     `json:"fileName"`
	Size                 int64      `json:"size"`
	Status               string     `json:"status"`
	AttemptCount         int        `json:"attemptCount"`
	LastErrorCode        *string    `json:"lastErrorCode,omitempty"`
	StartedAt            time.Time  `json:"startedAt"`
	CompletedAt          *time.Time `json:"completedAt,omitempty"`
	LastAccessedAt       *time.Time `json:"lastAccessedAt,omitempty"`
}

// TransferTaskListResponse 是转存任务分页结果。
type TransferTaskListResponse struct {
	Data     []TransferTaskItem `json:"data"`
	Total    int64              `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"pageSize"`
}

// FailureCount 是单个失败原因码的任务数；无错误码的失败记录归入 unknown。
type FailureCount struct {
	Code  string `json:"code"`
	Count int64  `json:"count"`
}

// TransferTaskService 只读查询 playback_transfer_tasks，供管理员排查转存失败。
type TransferTaskService struct {
	database func(ctx context.Context) *gorm.DB
	location func() *time.Location
}

// NewTransferTaskService 使用全局数据库与 CRON_TIMEZONE 创建查询服务。
func NewTransferTaskService() *TransferTaskService {
	return &TransferTaskService{
		database: func(ctx context.Context) *gorm.DB { return db.DB.WithContext(ctx) },
		location: configpkg.LoadConfiguredTimezone,
	}
}

// List 按筛选条件分页返回转存任务，按开始时间倒序，并补充账号别名。
func (s *TransferTaskService) List(ctx context.Context, query TransferTaskQuery) (*TransferTaskListResponse, error) {
	filter, err := s.normalize(query)
	if err != nil {
		return nil, err
	}

	var total int64
	if err := filter.apply(s.database(ctx).Model(&models.PlaybackTransferTask{})).Count(&total).Error; err != nil {
		return nil, storeError(ctx, "count", err)
	}

	items := make([]TransferTaskItem, 0)
	page := filter.apply(s.database(ctx).Model(&models.PlaybackTransferTask{})).
		Select(`playback_transfer_tasks.id, user_id, users.username, source_account_id, playback_account_id,
			file_name, size, status, attempt_count, last_error_code, started_at, completed_at, last_accessed_at`).
		Order("started_at DESC, playback_transfer_tasks.id DESC").Limit(filter.pageSize)
	if offset := (filter.page - 1) * filter.pageSize; offset > 0 {
		page = page.Offset(offset)
	}
	if err := page.Scan(&items).Error; err != nil {
		return nil, storeError(ctx, "list", err)
	}

	aliases, err := s.accountAliases(ctx, items)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].SourceAccountAlias = aliases[items[i].SourceAccountID]
		items[i].PlaybackAccountAlias = aliases[items[i].PlaybackAccountID]
	}
	return &TransferTaskListResponse{Data: items, Total: total, Page: filter.page, PageSize: filter.pageSize}, nil
}

// FailureSummary 统计筛选范围内失败任务的原因分布；状态筛选被忽略，固定只统计 failed。
func (s *TransferTaskService) FailureSummary(ctx context.Context, query TransferTaskQuery) ([]FailureCount, error) {
	filter, err := s.normalize(query)
	if err != nil {
		return nil, err
	}
	filter.status = string(models.PlaybackTransferTaskStatusFailed)

	out := []FailureCount{}
	codeExpr := "COALESCE(last_error_code, 'unknown')"
	err = filter.apply(s.database(ctx).Model(&models.PlaybackTransferTask{})).
		Select(codeExpr + " AS code, count(*) AS count").
		Group(codeExpr).Order("count DESC, code ASC").
		Scan(&out).Error
	if err != nil {
		return nil, storeError(ctx, "failure_summary", err)
	}
	return out, nil
}

// transferTaskFilter 是校验后的查询条件；日期已转换为 UTC 半开区间。
type transferTaskFilter struct {
	status, playbackAccountID, sourceAccountID, username string
	from, to                                             *time.Time
	page, pageSize                                       int
}

func (f transferTaskFilter) apply(query *gorm.DB) *gorm.DB {
	// 保留历史任务和已删除用户的原始 ID，仅按当前用户名筛选。
	query = query.Joins("LEFT JOIN users ON users.id = playback_transfer_tasks.user_id")
	if f.username != "" {
		query = query.Where("strpos(lower(users.username), lower(?)) > 0", f.username)
	}
	if f.status != "" {
		query = query.Where("status = ?", f.status)
	}
	if f.playbackAccountID != "" {
		query = query.Where("playback_account_id = ?", f.playbackAccountID)
	}
	if f.sourceAccountID != "" {
		query = query.Where("source_account_id = ?", f.sourceAccountID)
	}
	if f.from != nil {
		query = query.Where("started_at >= ?", *f.from)
	}
	if f.to != nil {
		query = query.Where("started_at < ?", *f.to)
	}
	return query
}

// normalize 校验状态与日期，并按业务时区把自然日换算成 UTC 边界。
func (s *TransferTaskService) normalize(query TransferTaskQuery) (transferTaskFilter, error) {
	filter := transferTaskFilter{
		status:            strings.TrimSpace(query.Status),
		username:          strings.TrimSpace(query.Username),
		playbackAccountID: strings.TrimSpace(query.PlaybackAccountID),
		sourceAccountID:   strings.TrimSpace(query.SourceAccountID),
		page:              query.Page,
		pageSize:          query.PageSize,
	}
	if filter.status != "" && !validTransferTaskStatuses[filter.status] {
		return filter, fmt.Errorf("%w: status", ErrTransferTaskQueryInvalid)
	}
	location := s.location()
	if raw := strings.TrimSpace(query.StartDate); raw != "" {
		day, err := time.ParseInLocation(transferTaskDateLayout, raw, location)
		if err != nil {
			return filter, fmt.Errorf("%w: startDate", ErrTransferTaskQueryInvalid)
		}
		from := day.UTC()
		filter.from = &from
	}
	if raw := strings.TrimSpace(query.EndDate); raw != "" {
		day, err := time.ParseInLocation(transferTaskDateLayout, raw, location)
		if err != nil {
			return filter, fmt.Errorf("%w: endDate", ErrTransferTaskQueryInvalid)
		}
		to := day.AddDate(0, 0, 1).UTC()
		filter.to = &to
	}
	if filter.from != nil && filter.to != nil && !filter.from.Before(*filter.to) {
		return filter, fmt.Errorf("%w: date range", ErrTransferTaskQueryInvalid)
	}
	if filter.page < 1 {
		filter.page = 1
	}
	if filter.pageSize < 1 {
		filter.pageSize = defaultTransferTaskPageSize
	}
	if filter.pageSize > maxTransferTaskPageSize {
		filter.pageSize = maxTransferTaskPageSize
	}
	return filter, nil
}

// accountAliases 批量读取本页涉及账号的别名；账号已删除时别名留空。
func (s *TransferTaskService) accountAliases(ctx context.Context, tasks []TransferTaskItem) (map[string]string, error) {
	aliases := map[string]string{}
	ids := make([]string, 0, len(tasks)*2)
	seen := map[string]bool{}
	for _, task := range tasks {
		for _, id := range []string{task.SourceAccountID, task.PlaybackAccountID} {
			if id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return aliases, nil
	}
	var rows []struct {
		ID    string
		Alias string
	}
	if err := s.database(ctx).Model(&models.P115Account{}).Select("id, alias").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, storeError(ctx, "account_aliases", err)
	}
	for _, row := range rows {
		aliases[row.ID] = row.Alias
	}
	return aliases, nil
}

// storeError 记录操作名与底层错误，对外只返回固定错误。
func storeError(ctx context.Context, operation string, err error) error {
	logging.InfoCtx(ctx, "[P115Ops] transfer task query failed: op=%s err=%v", operation, err)
	return fmt.Errorf("%w: %s", ErrTransferTaskStoreUnavailable, operation)
}
