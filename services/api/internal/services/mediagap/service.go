package mediagap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/async"
	"github.com/konghang/ember/backend/internal/common/tmdbcache"
	"github.com/konghang/ember/backend/internal/common/upstream"
	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	moviepilotint "github.com/konghang/ember/backend/internal/integrations/moviepilot"
	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	subscriptionpkg "github.com/konghang/ember/backend/internal/services/subscription"
	"gorm.io/gorm"
)

const (
	tmdbBaseURL        = "https://api.themoviedb.org/3"
	tmdbDetailCacheTTL = 24 * time.Hour
	tmdbSeasonCacheTTL = 24 * time.Hour
	scanPageSize       = 200
	systemIgnoreReason = "season not activated in library"
)

func stringPtr[T ~string](value T) *string {
	v := string(value)
	return &v
}

type tmdbTVDetailResponse struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Seasons []struct {
		SeasonNumber int `json:"season_number"`
	} `json:"seasons"`
}

type tmdbSeasonResponse struct {
	Episodes []struct {
		EpisodeNumber int    `json:"episode_number"`
		Name          string `json:"name"`
		AirDate       string `json:"air_date"`
	} `json:"episodes"`
}

type embySeriesItemsResponse struct {
	Items            []embySeriesItem `json:"Items"`
	TotalRecordCount int              `json:"TotalRecordCount"`
}

type embySeriesItem struct {
	ID           string            `json:"Id"`
	Name         string            `json:"Name"`
	Status       string            `json:"Status"`
	SeriesStatus string            `json:"SeriesStatus"`
	LocationType string            `json:"LocationType"`
	Path         string            `json:"Path"`
	ProviderIDs  map[string]string `json:"ProviderIds"`
}

type embyEpisodeItemsResponse struct {
	Items            []embyEpisodeItem `json:"Items"`
	TotalRecordCount int               `json:"TotalRecordCount"`
}

type embyEpisodeItem struct {
	ID                string                    `json:"Id"`
	SeriesID          string                    `json:"SeriesId"`
	ParentIndexNumber int                       `json:"ParentIndexNumber"`
	IndexNumber       int                       `json:"IndexNumber"`
	IndexNumberEnd    int                       `json:"IndexNumberEnd"`
	LocationType      string                    `json:"LocationType"`
	Path              string                    `json:"Path"`
	IsMissing         bool                      `json:"IsMissing"`
	MediaSources      []embyint.EmbyMediaSource `json:"MediaSources"`
}

type scanCandidate struct {
	SeriesName string
	SeriesID   string
	Season     int
	Episode    int
	AirDate    time.Time
}

type scanSeriesStats struct {
	Examined int
	Created  int
	Updated  int
	Ingested int
}

type episodeInventory map[int]map[int]struct{}
type seasonSet map[int]struct{}

type gapMoviePilotClient interface {
	SearchGapCandidates(moviepilotint.GapSearchRequest) (*moviepilotint.GapSearchResponse, error)
	DispatchGapCandidate(context.Context, moviepilotint.GapDispatchRequest) (*moviepilotint.GapDispatchResponse, error)
}

var newMediaGapMoviePilotClient = func() gapMoviePilotClient {
	return moviepilotint.NewMoviePilotClient()
}

// loadGapByIDFunc 按 id 查询单条缺集工单。拆成包级变量既能让 DispatchGap / SearchGap / Ignore
// 复用同一查询入口，也方便单元测试替换为纯函数实现，不依赖真实 DB 连接（与 subscription 包
// 的 fetchSubscriptionByID 同一模式）。
var loadGapByIDFunc = func(ctx context.Context, id string) (models.MediaGap, error) {
	var gap models.MediaGap
	if err := db.DB.WithContext(ctx).Where("id = ?", strings.TrimSpace(id)).First(&gap).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return gap, ErrMediaGapNotFound
		}
		return gap, fmt.Errorf("查询缺集工单失败: %w", err)
	}
	return gap, nil
}

// gapEmbyClient 为扫描提供库存读取边界，测试通过内存 fixture 隔离外部服务。
type gapEmbyClient interface {
	IsConfigured() bool
	GetWithAPIKey(string, map[string]string) ([]byte, error)
}

type Service struct {
	acquireDispatchLock func(context.Context, string) (func(), error)
	embyService         gapEmbyClient
	moviepilot          gapMoviePilotClient
	httpClient          *http.Client
	tmdbAPIKey          string
	notifySummaryFn     func(notifierint.MediaGapSummaryNotification)

	tmdbCache *tmdbcache.Store
}

type MediaGapService = Service

func NewService() *Service {
	svc := &Service{
		embyService: embyint.GetSharedService(),
		moviepilot:  newMediaGapMoviePilotClient(),
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
		tmdbCache: tmdbcache.NewStore(),
	}
	svc.refreshConfig()
	return svc
}

func NewMediaGapService() *Service {
	return NewService()
}

func (s *Service) refreshConfig() {
	configService := configpkg.NewConfigService()
	s.tmdbAPIKey = strings.TrimSpace(configService.GetString("TMDB_API_KEY"))
}

func (s *Service) IsConfigured() bool {
	s.refreshConfig()
	return s.tmdbAPIKey != "" && s.embyService.IsConfigured()
}

// buildListBaseQuery 统一状态及日期筛选；OPEN/ALL 是查询范围，不是持久化工单状态。
func (s *Service) buildListBaseQuery(ctx context.Context, req ListRequest) (*gorm.DB, string, string, error) {
	query := db.DB.WithContext(ctx).Model(&models.MediaGap{})

	keyword := strings.TrimSpace(req.Keyword)
	if keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("\"series_name\" ILIKE ? OR \"tmdb_id\" ILIKE ?", like, like)
	}

	status := normalizeMediaGapStatus(req.Status)
	if status == "OPEN" {
		query = query.Where("status IN ?", []models.MediaGapStatus{models.MediaGapStatusMissing, models.MediaGapStatusSearched, models.MediaGapStatusRequested, models.MediaGapStatusDispatchFailed})
	} else if status != "" && status != "ALL" {
		if !isValidMediaGapStatus(status) {
			return nil, keyword, status, ErrMediaGapInvalidStatus
		}
		query = query.Where("status = ?", status)
	}

	if req.AirDateFrom != nil {
		query = query.Where("\"air_date\" >= ?", normalizeDateUTC(*req.AirDateFrom))
	}
	if req.AirDateTo != nil {
		query = query.Where("\"air_date\" <= ?", normalizeDateUTC(*req.AirDateTo))
	}

	return query, keyword, status, nil
}

func (s *Service) List(ctx context.Context, req ListRequest) (*ListResponse, error) {
	page := req.Page
	if page <= 0 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}

	query, keyword, status, err := s.buildListBaseQuery(ctx, req)
	if err != nil {
		return nil, err
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("查询缺集总数失败: %w", err)
	}

	var items []models.MediaGap
	if err := query.
		Order("\"air_date\" ASC").
		Order("\"series_name\" ASC").
		Order("season ASC").
		Order("episode ASC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("查询缺集列表失败: %w", err)
	}

	logging.InfoCtx(ctx, "[MediaGap] 列表查询完成 keyword=%q status=%q page=%d pageSize=%d total=%d returned=%d", keyword, status, page, pageSize, total, len(items))
	return &ListResponse{
		Data:  items,
		Total: total,
	}, nil
}

func (s *Service) ListMediaGaps(ctx context.Context, query ListQuery) (*ListResponse, error) {
	req := ListRequest{
		Keyword:  strings.TrimSpace(query.Keyword),
		Status:   strings.TrimSpace(query.Status),
		Page:     query.Page,
		PageSize: query.PageSize,
	}

	if trimmed := strings.TrimSpace(query.AirDateFrom); trimmed != "" {
		if parsed, err := time.Parse("2006-01-02", trimmed); err == nil {
			req.AirDateFrom = cloneTimePointer(parsed)
		}
	}
	if trimmed := strings.TrimSpace(query.AirDateTo); trimmed != "" {
		if parsed, err := time.Parse("2006-01-02", trimmed); err == nil {
			req.AirDateTo = cloneTimePointer(parsed)
		}
	}

	return s.List(ctx, req)
}

// ListGrouped 默认只聚合未收口工单，历史筛选显式传 ALL 或终态；分页随结果收缩回退。
func (s *Service) ListGrouped(ctx context.Context, req GroupedListRequest) (*GroupedListResponse, error) {
	page := req.Page
	if page <= 0 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	if strings.TrimSpace(req.Status) == "" {
		req.Status = "OPEN"
	}
	baseReq := ListRequest{
		Keyword:     req.Keyword,
		Status:      req.Status,
		AirDateFrom: req.AirDateFrom,
		AirDateTo:   req.AirDateTo,
	}
	query, keyword, status, err := s.buildListBaseQuery(ctx, baseReq)
	if err != nil {
		return nil, err
	}

	var itemTotal int64
	if err := query.Count(&itemTotal).Error; err != nil {
		return nil, fmt.Errorf("查询缺集总数失败: %w", err)
	}

	var items []models.MediaGap
	if err := query.
		Order("\"series_name\" ASC").
		Order("season ASC").
		Order("episode ASC").
		Find(&items).Error; err != nil {
		return nil, fmt.Errorf("查询缺集聚合列表失败: %w", err)
	}

	grouped, summary := buildGroupedSeries(items, req.Sort)
	groupTotal := len(grouped)
	page = min(page, max(1, (groupTotal+pageSize-1)/pageSize))
	offset := max(0, (page-1)*pageSize)
	if offset > groupTotal {
		offset = groupTotal
	}
	limit := min(groupTotal, offset+pageSize)
	pagedData := grouped[offset:limit]

	logging.InfoCtx(ctx, "[MediaGap] 聚合列表查询完成 keyword=%q status=%q sort=%q page=%d pageSize=%d groupTotal=%d itemTotal=%d returned=%d",
		keyword, status, normalizeGroupedSortMode(req.Sort), page, pageSize, groupTotal, itemTotal, len(pagedData))

	return &GroupedListResponse{
		Data:      pagedData,
		Total:     int64(groupTotal),
		ItemTotal: itemTotal,
		Page:      page,
		PageSize:  pageSize,
		Summary:   summary,
	}, nil
}

func (s *Service) ListGroupedMediaGaps(ctx context.Context, query GroupedListQuery) (*GroupedListResponse, error) {
	req := GroupedListRequest{
		Keyword:  strings.TrimSpace(query.Keyword),
		Status:   strings.TrimSpace(query.Status),
		Sort:     strings.TrimSpace(query.Sort),
		Page:     query.Page,
		PageSize: query.PageSize,
	}

	if trimmed := strings.TrimSpace(query.AirDateFrom); trimmed != "" {
		if parsed, err := time.Parse("2006-01-02", trimmed); err == nil {
			req.AirDateFrom = cloneTimePointer(parsed)
		}
	}
	if trimmed := strings.TrimSpace(query.AirDateTo); trimmed != "" {
		if parsed, err := time.Parse("2006-01-02", trimmed); err == nil {
			req.AirDateTo = cloneTimePointer(parsed)
		}
	}

	return s.ListGrouped(ctx, req)
}

// Scan 扫描目标剧集并返回完整性结果；单剧失败保留安全定位信息供后台重试。
func (s *Service) Scan(ctx context.Context, req ScanRequest) (*ScanResult, error) {
	s.refreshConfig()
	if !s.IsConfigured() {
		return nil, ErrMediaGapNotConfigured
	}

	scannedAt := time.Now().UTC()
	today := currentCalendarDateInLocation(scannedAt, configpkg.LoadConfiguredTimezone())

	seriesItems, err := s.loadSeriesForScan(ctx, req.TMDBID)
	if err != nil {
		return nil, err
	}

	result := &ScanResult{
		ScannedAt: scannedAt,
	}
	if len(seriesItems) == 0 {
		logging.InfoCtx(ctx, "[MediaGap] 扫描结束：没有待扫描剧集 tmdbId=%s", strings.TrimSpace(req.TMDBID))
		return result, nil
	}

	result = scanSeriesBatch(ctx, seriesItems, func(series embySeriesItem) (*scanSeriesStats, error) {
		return s.scanSingleSeries(ctx, series, scannedAt, today, req.Force)
	})
	result.ScannedAt = scannedAt

	logging.InfoCtx(ctx, "[MediaGap] 扫描完成 tmdbId=%s scannedSeries=%d skippedSeries=%d examined=%d created=%d updated=%d ingested=%d",
		strings.TrimSpace(req.TMDBID), result.ScannedSeries, result.SkippedSeries, result.ExaminedEpisodes, result.Created, result.Updated, result.Ingested)
	if result.Created > 0 {
		s.notifyNewGapSummary(ctx, result)
	}
	return result, nil
}

// notifyNewGapSummary 在缺集扫描存在新增工单时向管理员推送精简摘要（零新增静默）。
func (s *Service) notifyNewGapSummary(ctx context.Context, result *ScanResult) {
	if result == nil || result.Created <= 0 {
		return
	}
	var totalOpen int64
	var sampleShows []string
	if db.DB != nil {
		openStatuses := []models.MediaGapStatus{
			models.MediaGapStatusMissing,
			models.MediaGapStatusSearched,
			models.MediaGapStatusRequested,
			models.MediaGapStatusDispatchFailed,
		}
		_ = db.DB.WithContext(ctx).Model(&models.MediaGap{}).
			Where("status IN ?", openStatuses).Count(&totalOpen).Error
		_ = db.DB.WithContext(ctx).Model(&models.MediaGap{}).
			Distinct("series_name").
			Where("status IN ?", openStatuses).
			Order("series_name ASC").
			Limit(5).
			Pluck("series_name", &sampleShows).Error
	}

	loc := configpkg.LoadConfiguredTimezone()
	payload := notifierint.MediaGapSummaryNotification{
		ScannedSeries: result.ScannedSeries,
		NewGapCount:   result.Created,
		TotalOpenGaps: totalOpen,
		SampleShows:   sampleShows,
		ScannedAt:     result.ScannedAt.In(loc).Format(time.RFC3339),
	}
	if s.notifySummaryFn != nil {
		s.notifySummaryFn(payload)
		return
	}
	async.SafeGoCtx(ctx, "media_gap.notifySummary", func(ctx context.Context) {
		notifierint.GetSharedBotNotifier().NotifyMediaGapSummary(ctx, payload)
	})
}

func (s *Service) ScanMediaGaps(ctx context.Context, tmdbID *string) (*ScanResult, error) {
	request := ScanRequest{}
	if tmdbID != nil {
		request.TMDBID = strings.TrimSpace(*tmdbID)
	}
	return s.Scan(ctx, request)
}

func (s *Service) Ignore(ctx context.Context, id, reason string) (*models.MediaGap, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrMediaGapInvalidID
	}

	var gap models.MediaGap
	if err := db.DB.WithContext(ctx).Where("id = ?", id).First(&gap).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, ErrMediaGapNotFound
		}
		return nil, fmt.Errorf("查询缺集工单失败: %w", err)
	}

	now := time.Now().UTC()
	gap.Status = models.MediaGapStatusIgnored
	gap.IgnoredAt = &now
	gap.IgnoreReasonCode = stringPtr(models.MediaGapIgnoreReasonManual)
	gap.IgnoreReason = strings.TrimSpace(reason)
	if err := db.DB.WithContext(ctx).Model(&models.MediaGap{}).
		Where("id = ?", gap.ID).
		Updates(map[string]interface{}{
			"status":             gap.Status,
			"ignored_at":         gap.IgnoredAt,
			"ignore_reason_code": gap.IgnoreReasonCode,
			"ignore_reason":      gap.IgnoreReason,
		}).Error; err != nil {
		return nil, fmt.Errorf("忽略缺集工单失败: %w", err)
	}

	logging.InfoCtx(ctx, "[MediaGap] 工单已忽略 id=%s tmdbId=%s seriesId=%s season=%d episode=%d reason=%q",
		gap.ID, gap.TmdbID, gap.EmbySeriesID, gap.Season, gap.Episode, gap.IgnoreReason)
	return &gap, nil
}

func (s *Service) IgnoreGap(ctx context.Context, id, reason string) (*models.MediaGap, error) {
	return s.Ignore(ctx, id, reason)
}

// SearchGap 保存候选快照时校验读取时状态，避免外部请求的旧结果覆盖新的状态。
func (s *Service) SearchGap(ctx context.Context, id string) (*MediaGapDTO, error) {
	gap, err := s.loadGapByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !isSearchableMediaGapStatus(gap.Status) {
		return nil, ErrMediaGapSearchState
	}

	searchResp, err := s.moviepilot.SearchGapCandidates(moviepilotint.GapSearchRequest{
		SeriesName: gap.SeriesName,
		Season:     gap.Season,
		Episode:    gap.Episode,
	})
	if err != nil {
		return nil, fmt.Errorf("搜索缺集候选失败: %w", err)
	}

	now := time.Now().UTC()
	snapshot := buildSearchSnapshot(gap, now, searchResp)
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("序列化搜索快照失败: %w", err)
	}

	originalStatus := gap.Status
	if gap.Status == models.MediaGapStatusMissing {
		gap.Status = models.MediaGapStatusSearched
	}
	gap.SearchSnapshot = string(payload)
	gap.LastSearchedAt = &now
	result := db.DB.WithContext(ctx).Model(&models.MediaGap{}).
		Where("id = ? AND status = ?", gap.ID, originalStatus).
		Updates(map[string]interface{}{
			"status":           gap.Status,
			"search_snapshot":  gap.SearchSnapshot,
			"last_searched_at": gap.LastSearchedAt,
		})
	if result.Error != nil {
		return nil, fmt.Errorf("更新搜索快照失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		logging.InfoCtx(ctx, "[MediaGap] 搜索回写状态冲突 id=%s expectedStatus=%s", gap.ID, originalStatus)
		return nil, ErrMediaGapStateConflict
	}
	gap, err = s.loadGapByID(ctx, gap.ID)
	if err != nil {
		return nil, err
	}

	dto := toDTO(gap)
	logging.InfoCtx(ctx, "[MediaGap] 搜索候选完成 id=%s tmdbId=%s season=%d episode=%d query=%q fallbackQuery=%q matchMode=%q candidates=%d",
		gap.ID, gap.TmdbID, gap.Season, gap.Episode, snapshot.Query, snapshot.FallbackQuery, snapshot.MatchMode, len(snapshot.Candidates))
	return dto, nil
}

// DispatchGap 先跨副本互斥并持久化发送意图，再调用上游；结果未知保留 REQUESTED，禁止静默重试。
func (s *Service) DispatchGap(ctx context.Context, id string, req DispatchRequest) (*MediaGapDTO, error) {
	acquire := s.acquireDispatchLock
	if acquire == nil {
		acquire = acquireGapDispatchLock
	}
	release, err := acquire(ctx, id)
	if err != nil {
		return nil, err
	}
	defer release()
	gap, err := s.loadGapByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !isDispatchableMediaGapStatus(gap.Status) {
		return nil, ErrMediaGapDispatchState
	}
	if gap.Status == models.MediaGapStatusRequested && (!req.Retry || req.ExpectedUpdatedAt.IsZero() || !req.ExpectedUpdatedAt.Equal(gap.UpdatedAt)) {
		return nil, ErrMediaGapStateConflict
	}
	if len(req.Candidate.Payload) == 0 {
		return nil, ErrMediaGapCandidate
	}
	now := time.Now().UTC()
	snapshot, err := json.Marshal(DispatchSnapshot{RequestedAt: now, Candidate: req.Candidate})
	if err != nil {
		return nil, fmt.Errorf("序列化下发快照失败: %w", err)
	}
	// 进程中断、HTTP 取消或结果写回失败时，仍有可审计的意图；管理员需核对上游后显式重发。
	unknownMessage := "下发结果待确认，请先核对 MoviePilot 任务"
	claim := db.DB.WithContext(ctx).Model(&models.MediaGap{}).
		Where("id = ? AND status = ? AND dispatch_snapshot = ?", gap.ID, gap.Status, gap.DispatchSnapshot).
		Updates(map[string]interface{}{"status": models.MediaGapStatusRequested, "dispatch_snapshot": string(snapshot), "requested_at": now, "last_dispatch_error": unknownMessage})
	if claim.Error != nil {
		return nil, fmt.Errorf("记录下发意图失败: %w", claim.Error)
	}
	if claim.RowsAffected == 0 {
		logging.InfoCtx(ctx, "[MediaGap] 下发前状态冲突 id=%s expectedStatus=%s", gap.ID, gap.Status)
		return nil, ErrMediaGapStateConflict
	}
	logging.InfoCtx(ctx, "[MediaGap] 开始下发 id=%s tmdbId=%s season=%d episode=%d retry=%t", gap.ID, gap.TmdbID, gap.Season, gap.Episode, req.Retry)
	_, dispatchErr := s.moviepilot.DispatchGapCandidate(ctx, moviepilotint.GapDispatchRequest{CandidatePayload: req.Candidate.Payload, TmdbID: gap.TmdbID})
	status := models.MediaGapStatusRequested
	var lastError *string
	var publicErr error
	if dispatchErr != nil {
		publicErr = upstream.SafeUpstreamError(dispatchErr, "moviepilot")
		lastError = &unknownMessage
		if errors.Is(dispatchErr, moviepilotint.ErrMoviePilotBusinessRejected) {
			publicErr = dispatchErr
			status = models.MediaGapStatusDispatchFailed
			runes := []rune(dispatchErr.Error())
			message := string(runes[:min(500, len(runes))])
			lastError = &message
		}
		logging.InfoCtx(ctx, "[MediaGap] 下发未成功 id=%s status=%s err=%v", gap.ID, status, publicErr)
	}
	// 请求 context 可能已取消；已发送外部请求的审计回写必须独立完成。
	finalizeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	result := db.DB.WithContext(finalizeCtx).Model(&models.MediaGap{}).
		Where("id = ? AND status = ? AND dispatch_snapshot = ?", gap.ID, models.MediaGapStatusRequested, string(snapshot)).
		Updates(map[string]interface{}{"status": status, "last_dispatch_error": lastError})
	if result.Error != nil {
		logging.InfoCtx(ctx, "[MediaGap] 下发结果回写失败 id=%s status=%s", gap.ID, status)
		return nil, fmt.Errorf("更新下发结果失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		logging.InfoCtx(ctx, "[MediaGap] 下发结果状态冲突 id=%s status=%s", gap.ID, status)
		return nil, ErrMediaGapStateConflict
	}
	if publicErr != nil {
		return nil, fmt.Errorf("下发候选资源失败: %w", publicErr)
	}
	gap, err = s.loadGapByID(finalizeCtx, gap.ID)
	if err != nil {
		return nil, err
	}
	logging.InfoCtx(ctx, "[MediaGap] 下发已受理 id=%s", gap.ID)
	return toDTO(gap), nil
}

// MarkIngestedByWebhook 核销匹配工单，写入时仍保留管理员的忽略决定。
func (s *Service) MarkIngestedByWebhook(ctx context.Context, payload subscriptionpkg.SubscriptionIngestWebhookPayload) (int64, error) {
	if strings.ToLower(strings.TrimSpace(payload.ItemType)) != "episode" {
		return 0, nil
	}
	if payload.Season <= 0 || payload.Episode <= 0 {
		logging.InfoCtx(ctx, "[MediaGap] Webhook 跳过核销：季集号无效 tmdbId=%s seriesId=%s season=%d episode=%d itemName=%q",
			strings.TrimSpace(payload.TmdbID), strings.TrimSpace(payload.SeriesID), payload.Season, payload.Episode, strings.TrimSpace(payload.ItemName))
		return 0, nil
	}

	var matches []models.MediaGap
	matchBy := ""
	trimmedTMDBID := strings.TrimSpace(payload.TmdbID)
	trimmedSeriesID := strings.TrimSpace(payload.SeriesID)

	if trimmedTMDBID != "" {
		if err := db.DB.WithContext(ctx).
			Where("\"tmdb_id\" = ? AND season = ? AND episode = ?", trimmedTMDBID, payload.Season, payload.Episode).
			Find(&matches).Error; err != nil {
			return 0, fmt.Errorf("按 tmdbId 查询缺集工单失败: %w", err)
		}
		if len(matches) > 0 {
			matchBy = "tmdbId"
		}
	}

	if len(matches) == 0 && trimmedSeriesID != "" {
		if err := db.DB.WithContext(ctx).
			Where("\"emby_series_id\" = ? AND season = ? AND episode = ?", trimmedSeriesID, payload.Season, payload.Episode).
			Find(&matches).Error; err != nil {
			return 0, fmt.Errorf("按 seriesId 查询缺集工单失败: %w", err)
		}
		if len(matches) > 0 {
			matchBy = "seriesId"
		}
	}

	if len(matches) == 0 {
		logging.InfoCtx(ctx, "[MediaGap] Webhook 未命中缺集工单 tmdbId=%s seriesId=%s season=%d episode=%d itemName=%q",
			trimmedTMDBID, trimmedSeriesID, payload.Season, payload.Episode, strings.TrimSpace(payload.ItemName))
		return 0, nil
	}

	now := time.Now().UTC()
	var updatedCount int64
	for _, gap := range matches {
		updatedGap, changed := applyWebhookIngestTransition(&gap, trimmedSeriesID, now)
		if !changed && gap.Status == models.MediaGapStatusIgnored {
			logging.InfoCtx(ctx, "[MediaGap] Webhook 命中 IGNORED 工单，按管理员决定保留 gapId=%s tmdbId=%s season=%d episode=%d ignoreReason=%q",
				gap.ID, gap.TmdbID, gap.Season, gap.Episode, gap.IgnoreReason)
			continue
		}
		if !changed {
			continue
		}
		result := db.DB.WithContext(ctx).Model(&models.MediaGap{}).
			Where("id = ? AND status <> ?", gap.ID, models.MediaGapStatusIgnored).
			Updates(map[string]interface{}{
				"status":         updatedGap.Status,
				"ingested_at":    gorm.Expr("COALESCE(ingested_at, ?)", now),
				"emby_series_id": updatedGap.EmbySeriesID,
			})
		if result.Error != nil {
			return updatedCount, fmt.Errorf("回写缺集工单入库状态失败: %w", result.Error)
		}
		updatedCount += result.RowsAffected
	}

	logging.InfoCtx(ctx, "[MediaGap] Webhook 核销完成 matchBy=%s tmdbId=%s seriesId=%s season=%d episode=%d updated=%d itemName=%q",
		matchBy, trimmedTMDBID, trimmedSeriesID, payload.Season, payload.Episode, updatedCount, strings.TrimSpace(payload.ItemName))
	return updatedCount, nil
}

func applyWebhookIngestTransition(gap *models.MediaGap, seriesID string, ingestedAt time.Time) (models.MediaGap, bool) {
	if gap == nil {
		return models.MediaGap{}, false
	}
	updated := *gap
	if updated.Status == models.MediaGapStatusIgnored {
		return updated, false
	}

	changed := false
	if updated.Status != models.MediaGapStatusIngested {
		updated.Status = models.MediaGapStatusIngested
		changed = true
	}
	if updated.IngestedAt == nil {
		updated.IngestedAt = &ingestedAt
		changed = true
	}
	if trimmedSeriesID := strings.TrimSpace(seriesID); trimmedSeriesID != "" && updated.EmbySeriesID != trimmedSeriesID {
		updated.EmbySeriesID = trimmedSeriesID
		changed = true
	}
	return updated, changed
}

func (s *Service) loadGapByID(ctx context.Context, id string) (models.MediaGap, error) {
	return loadGapByIDFunc(ctx, id)
}

func (s *Service) loadSeriesForScan(ctx context.Context, tmdbID string) ([]embySeriesItem, error) {
	trimmedTMDBID := strings.TrimSpace(tmdbID)
	if trimmedTMDBID != "" {
		return s.findSeriesByTMDBID(ctx, trimmedTMDBID)
	}

	startIndex := 0
	items := make([]embySeriesItem, 0)
	for {
		body, err := s.embyService.GetWithAPIKey("/emby/Items", map[string]string{
			"Recursive":        "true",
			"IncludeItemTypes": "Series",
			"Fields":           "ProviderIds,Path,LocationType,Status,SeriesStatus",
			"Status":           "Continuing",
			"StartIndex":       strconv.Itoa(startIndex),
			"Limit":            strconv.Itoa(scanPageSize),
		})
		if err != nil {
			return nil, fmt.Errorf("拉取 Emby 连载剧失败: %w", err)
		}

		var resp embySeriesItemsResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("解析 Emby 连载剧失败: %w", err)
		}
		if len(resp.Items) == 0 {
			break
		}

		for _, item := range resp.Items {
			if !isScannableSeries(item, true) {
				continue
			}
			items = append(items, item)
		}

		startIndex += len(resp.Items)
		if resp.TotalRecordCount > 0 && startIndex >= resp.TotalRecordCount {
			break
		}
		if len(resp.Items) < scanPageSize {
			break
		}
	}

	return items, nil
}

func (s *Service) findSeriesByTMDBID(ctx context.Context, tmdbID string) ([]embySeriesItem, error) {
	body, err := s.embyService.GetWithAPIKey("/emby/Items", map[string]string{
		"Recursive":           "true",
		"IncludeItemTypes":    "Series",
		"Fields":              "ProviderIds,Path,LocationType,Status,SeriesStatus",
		"AnyProviderIdEquals": "Tmdb." + tmdbID,
		"Limit":               "20",
	})
	if err != nil {
		return nil, fmt.Errorf("按 tmdbId 查询 Emby 剧集失败: %w", err)
	}

	var resp embySeriesItemsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("解析 Emby 剧集查询结果失败: %w", err)
	}

	items := make([]embySeriesItem, 0, len(resp.Items))
	for _, item := range resp.Items {
		if extractProviderID(item.ProviderIDs, "Tmdb") != tmdbID {
			continue
		}
		if !isScannableSeries(item, false) {
			continue
		}
		items = append(items, item)
	}

	if len(items) == 0 {
		logging.InfoCtx(ctx, "[MediaGap] 指定剧集未命中 Emby tmdbId=%s", tmdbID)
	}
	return items, nil
}

// scanSingleSeries 汇总单剧缺集并刷新元数据，入库和清理状态在写入时校验并发边界。
func (s *Service) scanSingleSeries(ctx context.Context, series embySeriesItem, scannedAt, today time.Time, force bool) (*scanSeriesStats, error) {
	tmdbID := extractProviderID(series.ProviderIDs, "Tmdb")
	seriesID := strings.TrimSpace(series.ID)
	seriesName := strings.TrimSpace(series.Name)
	if tmdbID == "" || seriesID == "" {
		return nil, fmt.Errorf("缺少扫描所需的 tmdbId 或 seriesId")
	}

	detail, err := s.fetchTVDetail(ctx, tmdbID, force)
	if err != nil {
		return nil, err
	}
	if seriesName == "" {
		seriesName = strings.TrimSpace(detail.Name)
	}

	inventory, err := s.fetchEpisodeInventory(seriesID)
	if err != nil {
		return nil, err
	}
	activeSeasons := inventory.activeSeasons()

	existingByKey, err := s.loadExistingGapMap(ctx, tmdbID)
	if err != nil {
		return nil, err
	}

	stats := &scanSeriesStats{}
	if len(activeSeasons) == 0 {
		cleaned, err := s.cleanupInactiveSeasonGaps(ctx, seriesID, seriesName, scannedAt, existingByKey, nil)
		if err != nil {
			return nil, err
		}
		stats.Updated += cleaned
		logging.InfoCtx(ctx, "[MediaGap] 跳过整剧缺集生成：未发现已激活季 seriesId=%s tmdbId=%s seriesName=%q cleaned=%d", seriesID, tmdbID, seriesName, cleaned)
		return stats, nil
	}

	missing := make(map[string]scanCandidate)
	for _, seasonMeta := range detail.Seasons {
		seasonNumber := seasonMeta.SeasonNumber
		if seasonNumber <= 0 {
			continue
		}
		if !activeSeasons.contains(seasonNumber) {
			continue
		}

		seasonDetail, err := s.fetchSeasonDetail(ctx, tmdbID, seasonNumber, force)
		if err != nil {
			logging.InfoCtx(ctx, "[MediaGap] 季扫描失败 tmdbId=%s seriesId=%s season=%d err=%v", tmdbID, seriesID, seasonNumber, upstream.SafeUpstreamError(err, "tmdb"))
			return nil, &ScanFailure{TmdbID: tmdbID, SeriesName: seriesName, Season: seasonNumber, Reason: "季元数据获取失败"}
		}

		for _, episodeMeta := range seasonDetail.Episodes {
			if episodeMeta.EpisodeNumber <= 0 {
				continue
			}
			airDate, ok := parseTMDBAirDate(episodeMeta.AirDate)
			if !ok || !airDate.Before(today) {
				continue
			}

			stats.Examined++
			if inventory.has(seasonNumber, episodeMeta.EpisodeNumber) {
				continue
			}

			key := buildEpisodeKey(seasonNumber, episodeMeta.EpisodeNumber)
			missing[key] = scanCandidate{
				SeriesName: seriesName,
				SeriesID:   seriesID,
				Season:     seasonNumber,
				Episode:    episodeMeta.EpisodeNumber,
				AirDate:    airDate,
			}
		}
	}

	cleaned, err := s.cleanupInactiveSeasonGaps(ctx, seriesID, seriesName, scannedAt, existingByKey, activeSeasons)
	if err != nil {
		return nil, err
	}
	stats.Updated += cleaned

	for key, candidate := range missing {
		existing := existingByKey[key]
		if existing == nil {
			gap := models.MediaGap{
				TmdbID:        tmdbID,
				EmbySeriesID:  candidate.SeriesID,
				SeriesName:    candidate.SeriesName,
				Season:        candidate.Season,
				Episode:       candidate.Episode,
				AirDate:       candidate.AirDate,
				Status:        models.MediaGapStatusMissing,
				LastScannedAt: cloneTimePointer(scannedAt),
			}
			if err := db.DB.WithContext(ctx).Create(&gap).Error; err != nil {
				return nil, fmt.Errorf("创建缺集工单失败: %w", err)
			}
			stats.Created++
			continue
		}

		changed := false
		if existing.EmbySeriesID != candidate.SeriesID && candidate.SeriesID != "" {
			existing.EmbySeriesID = candidate.SeriesID
			changed = true
		}
		if existing.SeriesName != candidate.SeriesName && candidate.SeriesName != "" {
			existing.SeriesName = candidate.SeriesName
			changed = true
		}
		if !existing.AirDate.Equal(candidate.AirDate) {
			existing.AirDate = candidate.AirDate
			changed = true
		}
		if !timePointerEqual(existing.LastScannedAt, &scannedAt) {
			existing.LastScannedAt = cloneTimePointer(scannedAt)
			changed = true
		}
		if existing.Status == "" {
			changed = true
		}
		if !changed {
			continue
		}
		if err := updateScannedGapMetadata(ctx, existing); err != nil {
			return nil, err
		}
		stats.Updated++
	}

	for key, existing := range existingByKey {
		if existing == nil {
			continue
		}
		if _, stillMissing := missing[key]; stillMissing {
			continue
		}
		if !inventory.has(existing.Season, existing.Episode) {
			continue
		}
		if existing.Status == models.MediaGapStatusIgnored {
			logging.InfoCtx(ctx, "[MediaGap] 扫描命中人工/系统忽略工单，保持 IGNORED 不自动回写 seriesId=%s tmdbId=%s season=%d episode=%d reason=%q",
				seriesID, tmdbID, existing.Season, existing.Episode, existing.IgnoreReason)
			continue
		}

		changed := false
		if existing.Status != models.MediaGapStatusIngested {
			existing.Status = models.MediaGapStatusIngested
			changed = true
		}
		if existing.IngestedAt == nil {
			existing.IngestedAt = cloneTimePointer(scannedAt)
			changed = true
		}
		if existing.EmbySeriesID != seriesID && seriesID != "" {
			existing.EmbySeriesID = seriesID
			changed = true
		}
		if !timePointerEqual(existing.LastScannedAt, &scannedAt) {
			existing.LastScannedAt = cloneTimePointer(scannedAt)
			changed = true
		}
		if !changed {
			continue
		}
		result := db.DB.WithContext(ctx).
			Model(&models.MediaGap{}).
			Where("id = ? AND status <> ?", existing.ID, models.MediaGapStatusIgnored).
			Updates(map[string]interface{}{
				"status":          existing.Status,
				"ingested_at":     gorm.Expr("COALESCE(ingested_at, ?)", scannedAt),
				"emby_series_id":  existing.EmbySeriesID,
				"last_scanned_at": existing.LastScannedAt,
			})
		if result.Error != nil {
			return nil, fmt.Errorf("回写已入库缺集工单失败: %w", result.Error)
		}
		stats.Ingested += int(result.RowsAffected)
	}

	logging.InfoCtx(ctx, "[MediaGap] 单剧扫描完成 seriesId=%s tmdbId=%s seriesName=%q examined=%d created=%d updated=%d ingested=%d",
		seriesID, tmdbID, seriesName, stats.Examined, stats.Created, stats.Updated, stats.Ingested)
	return stats, nil
}

// updateScannedGapMetadata 仅写扫描元数据；历史空状态独立条件修复，避免旧扫描覆盖并发人工或入库状态。
func updateScannedGapMetadata(ctx context.Context, gap *models.MediaGap) error {
	if gap.Status == "" {
		if err := db.DB.WithContext(ctx).Model(&models.MediaGap{}).
			Where("id = ? AND status = ?", gap.ID, "").Update("status", models.MediaGapStatusMissing).Error; err != nil {
			return fmt.Errorf("修复缺集空状态失败: %w", err)
		}
	}
	if err := db.DB.WithContext(ctx).Model(&models.MediaGap{}).Where("id = ?", gap.ID).
		Updates(map[string]interface{}{
			"emby_series_id":  gap.EmbySeriesID,
			"series_name":     gap.SeriesName,
			"air_date":        gap.AirDate,
			"last_scanned_at": gap.LastScannedAt,
		}).Error; err != nil {
		return fmt.Errorf("更新缺集工单失败: %w", err)
	}
	return nil
}

// cleanupInactiveSeasonGaps 仅收口尚未下发的未激活季工单，按实际条件写入行数计数。
func (s *Service) cleanupInactiveSeasonGaps(ctx context.Context, seriesID, seriesName string, scannedAt time.Time, existingByKey map[string]*models.MediaGap, activeSeasons seasonSet) (int, error) {
	cleaned := 0
	for _, existing := range existingByKey {
		if existing == nil {
			continue
		}
		if activeSeasons != nil && activeSeasons.contains(existing.Season) {
			continue
		}

		switch existing.Status {
		case models.MediaGapStatusMissing, models.MediaGapStatusSearched:
		default:
			continue
		}

		changed := false
		if existing.Status != models.MediaGapStatusIgnored {
			existing.Status = models.MediaGapStatusIgnored
			changed = true
		}
		if existing.IgnoredAt == nil {
			existing.IgnoredAt = cloneTimePointer(scannedAt)
			changed = true
		}
		if existing.IgnoreReasonCode == nil || strings.TrimSpace(*existing.IgnoreReasonCode) != string(models.MediaGapIgnoreReasonSeasonNotActivated) {
			existing.IgnoreReasonCode = stringPtr(models.MediaGapIgnoreReasonSeasonNotActivated)
			changed = true
		}

		reason := systemIgnoreReason
		if existing.IgnoreReason != reason {
			existing.IgnoreReason = reason
			changed = true
		}
		if existing.EmbySeriesID != seriesID && seriesID != "" {
			existing.EmbySeriesID = seriesID
			changed = true
		}
		if existing.SeriesName != seriesName && seriesName != "" {
			existing.SeriesName = seriesName
			changed = true
		}
		if !timePointerEqual(existing.LastScannedAt, &scannedAt) {
			existing.LastScannedAt = cloneTimePointer(scannedAt)
			changed = true
		}
		if !changed {
			continue
		}
		result := db.DB.WithContext(ctx).
			Model(&models.MediaGap{}).
			Where("id = ? AND status IN ?", existing.ID, []models.MediaGapStatus{models.MediaGapStatusMissing, models.MediaGapStatusSearched}).
			Updates(map[string]interface{}{
				"status":             existing.Status,
				"ignored_at":         existing.IgnoredAt,
				"ignore_reason_code": existing.IgnoreReasonCode,
				"ignore_reason":      existing.IgnoreReason,
				"emby_series_id":     existing.EmbySeriesID,
				"series_name":        existing.SeriesName,
				"last_scanned_at":    existing.LastScannedAt,
			})
		if result.Error != nil {
			return cleaned, fmt.Errorf("收口未激活季缺集工单失败: %w", result.Error)
		}
		cleaned += int(result.RowsAffected)
	}
	if cleaned > 0 {
		logging.InfoCtx(ctx, "[MediaGap] 已收口未激活季缺集工单 seriesId=%s seriesName=%q cleaned=%d", seriesID, seriesName, cleaned)
	}
	return cleaned, nil
}

func (s *Service) loadExistingGapMap(ctx context.Context, tmdbID string) (map[string]*models.MediaGap, error) {
	var items []models.MediaGap
	if err := db.DB.WithContext(ctx).Where("\"tmdb_id\" = ?", tmdbID).Find(&items).Error; err != nil {
		return nil, fmt.Errorf("查询历史缺集工单失败: %w", err)
	}

	result := make(map[string]*models.MediaGap, len(items))
	for i := range items {
		result[buildEpisodeKey(items[i].Season, items[i].Episode)] = &items[i]
	}
	return result, nil
}

func (s *Service) fetchEpisodeInventory(seriesID string) (episodeInventory, error) {
	inventory := make(episodeInventory)
	startIndex := 0
	for {
		body, err := s.embyService.GetWithAPIKey("/emby/Items", map[string]string{
			"ParentId":         seriesID,
			"Recursive":        "true",
			"IncludeItemTypes": "Episode",
			"Fields":           "SeriesId,ParentIndexNumber,IndexNumber,IndexNumberEnd,LocationType,Path,MediaSources,IsMissing",
			"StartIndex":       strconv.Itoa(startIndex),
			"Limit":            strconv.Itoa(scanPageSize),
		})
		if err != nil {
			return nil, fmt.Errorf("拉取 Emby 剧集库存失败: %w", err)
		}

		var resp embyEpisodeItemsResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("解析 Emby 剧集库存失败: %w", err)
		}
		if len(resp.Items) == 0 {
			break
		}

		for _, item := range resp.Items {
			if !hasPhysicalEpisodeMedia(item) {
				continue
			}
			if item.ParentIndexNumber <= 0 || item.IndexNumber <= 0 {
				continue
			}
			if _, ok := inventory[item.ParentIndexNumber]; !ok {
				inventory[item.ParentIndexNumber] = make(map[int]struct{})
			}
			end := item.IndexNumberEnd
			if end <= 0 || end < item.IndexNumber {
				end = item.IndexNumber
			}
			for episode := item.IndexNumber; episode <= end; episode++ {
				inventory[item.ParentIndexNumber][episode] = struct{}{}
			}
		}

		startIndex += len(resp.Items)
		if resp.TotalRecordCount > 0 && startIndex >= resp.TotalRecordCount {
			break
		}
		if len(resp.Items) < scanPageSize {
			break
		}
	}

	return inventory, nil
}

func (s *Service) fetchTVDetail(ctx context.Context, tmdbID string, force bool) (*tmdbTVDetailResponse, error) {
	endpoint := fmt.Sprintf("%s/tv/%s?api_key=%s&language=zh-CN", tmdbBaseURL, url.PathEscape(tmdbID), url.QueryEscape(s.tmdbAPIKey))
	cacheKey := fmt.Sprintf("mediagap:tv-detail:%s", tmdbID)
	var resp tmdbTVDetailResponse
	if err := s.fetchTMDBJSON(ctx, cacheKey, endpoint, tmdbDetailCacheTTL, force, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (s *Service) fetchSeasonDetail(ctx context.Context, tmdbID string, season int, force bool) (*tmdbSeasonResponse, error) {
	endpoint := fmt.Sprintf("%s/tv/%s/season/%d?api_key=%s&language=zh-CN", tmdbBaseURL, url.PathEscape(tmdbID), season, url.QueryEscape(s.tmdbAPIKey))
	cacheKey := fmt.Sprintf("mediagap:tv-season:%s:%d", tmdbID, season)
	var resp tmdbSeasonResponse
	if err := s.fetchTMDBJSON(ctx, cacheKey, endpoint, tmdbSeasonCacheTTL, force, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func (s *Service) fetchTMDBJSON(ctx context.Context, cacheKey, requestURL string, ttl time.Duration, force bool, out interface{}) error {
	return s.tmdbCache.FetchJSON(ctx, db.DB, s.httpClient, cacheKey, requestURL, ttl, force, out)
}

func isScannableSeries(item embySeriesItem, requireContinuing bool) bool {
	if strings.EqualFold(strings.TrimSpace(item.LocationType), "Virtual") {
		return false
	}
	if extractProviderID(item.ProviderIDs, "Tmdb") == "" {
		return false
	}
	if !requireContinuing {
		return true
	}

	status := strings.TrimSpace(item.Status)
	if status == "" {
		status = strings.TrimSpace(item.SeriesStatus)
	}
	if status == "" {
		return true
	}
	return strings.EqualFold(status, "Continuing")
}

func hasPhysicalEpisodeMedia(item embyEpisodeItem) bool {
	if strings.EqualFold(strings.TrimSpace(item.LocationType), "Virtual") {
		return false
	}
	if item.IsMissing {
		return false
	}
	if strings.TrimSpace(item.Path) != "" {
		return true
	}
	return len(item.MediaSources) > 0
}

func extractProviderID(providerIDs map[string]string, key string) string {
	if len(providerIDs) == 0 {
		return ""
	}
	for providerKey, providerValue := range providerIDs {
		if strings.EqualFold(strings.TrimSpace(providerKey), key) {
			return strings.TrimSpace(providerValue)
		}
	}
	return ""
}

func parseTMDBAirDate(value string) (time.Time, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return time.Time{}, false
	}
	return normalizeDateUTC(parsed), true
}

func normalizeDateUTC(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func currentCalendarDateInLocation(now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func buildEpisodeKey(season, episode int) string {
	return fmt.Sprintf("%d:%d", season, episode)
}

func cloneTimePointer(value time.Time) *time.Time {
	cloned := value.UTC()
	return &cloned
}

func timePointerEqual(left *time.Time, right *time.Time) bool {
	if left == nil && right == nil {
		return true
	}
	if left == nil || right == nil {
		return false
	}
	return left.UTC().Equal(right.UTC())
}

func isValidMediaGapStatus(status string) bool {
	switch normalizeMediaGapStatus(status) {
	case "",
		string(models.MediaGapStatusMissing),
		string(models.MediaGapStatusSearched),
		string(models.MediaGapStatusRequested),
		string(models.MediaGapStatusIngested),
		string(models.MediaGapStatusIgnored),
		string(models.MediaGapStatusDispatchFailed):
		return true
	default:
		return false
	}
}

func normalizeMediaGapStatus(status string) string {
	return strings.ToUpper(strings.TrimSpace(status))
}

func (i episodeInventory) has(season, episode int) bool {
	if season <= 0 || episode <= 0 {
		return false
	}
	seasonInventory, ok := i[season]
	if !ok {
		return false
	}
	_, ok = seasonInventory[episode]
	return ok
}

func (i episodeInventory) activeSeasons() seasonSet {
	result := make(seasonSet)
	for season, episodes := range i {
		if season <= 0 || len(episodes) == 0 {
			continue
		}
		result[season] = struct{}{}
	}
	return result
}

func (s seasonSet) contains(season int) bool {
	if len(s) == 0 {
		return false
	}
	_, ok := s[season]
	return ok
}
