// Package nowplaying 组装 Emby 活跃播放会话与 Gateway 播放来源，供管理端实时会话与用户端正在播放共用。
package nowplaying

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
	"gorm.io/gorm"
)

// sessionCacheTTL 是 Emby 会话列表的进程内共享缓存时长，需小于前端 10 秒轮询间隔。
const sessionCacheTTL = 5 * time.Second

// 用户端来源类型：只区分本地硬盘、115 与 Emby 原服，不暴露账号归属与缓存细节。
const (
	SourceTypeLocal = "local"
	SourceTypeP115  = "p115"
	SourceTypeEmby  = "emby"
)

// ErrSessionsUnavailable 表示 Emby 会话列表暂时无法获取（未配置、连接失败或非 200）。
var ErrSessionsUnavailable = errors.New("正在播放信息暂时不可用")

var knownPlayMethods = map[string]bool{"DirectPlay": true, "DirectStream": true, "Transcode": true}

// Session 是带已解析播放来源的 Emby 会话；未在播放的会话 Source 为 nil。
type Session struct {
	embyint.EmbySession
	Source *playbacksource.Record
}

// UserSession 是返回给普通用户的精简会话，不含会话/设备/条目 ID、路径与 115 账号细节。
type UserSession struct {
	ItemName       string `json:"itemName"`
	ItemType       string `json:"itemType"`
	SeriesName     string `json:"seriesName,omitempty"`
	SeasonNumber   int    `json:"seasonNumber,omitempty"`
	EpisodeNumber  int    `json:"episodeNumber,omitempty"`
	ProductionYear int    `json:"productionYear,omitempty"`
	PositionTicks  int64  `json:"positionTicks"`
	RunTimeTicks   int64  `json:"runTimeTicks"`
	IsPaused       bool   `json:"isPaused"`
	DeviceName     string `json:"deviceName"`
	ClientName     string `json:"clientName"`
	PlayMethod     string `json:"playMethod"`
	SourceType     string `json:"sourceType"`
	RemoteEndpoint string `json:"remoteEndpoint"`
}

// Service 拉取并短暂缓存 Emby 会话列表，再按需补充 Gateway 写入 Redis 的播放来源。
type Service struct {
	fetch             func() ([]embyint.EmbySession, error)
	sources           playbacksource.Store
	resolveEmbyUserID func(ctx context.Context, userID string) (string, error)
	now               func() time.Time

	mu       sync.Mutex
	cached   []embyint.EmbySession
	cachedAt time.Time
}

// NewService 使用共享 Emby 客户端与数据库用户映射创建服务；sources 为 nil 时不读取 Gateway 来源。
func NewService(sources playbacksource.Store) *Service {
	return NewServiceWithDeps(embyint.GetSharedService().GetSessions, sources, lookupEmbyUserID)
}

// NewServiceWithDeps 以可替换的会话拉取与用户映射创建服务，供装配与测试注入；resolve 为 nil 时使用数据库映射。
func NewServiceWithDeps(
	fetch func() ([]embyint.EmbySession, error),
	sources playbacksource.Store,
	resolve func(ctx context.Context, userID string) (string, error),
) *Service {
	if sources == nil {
		sources = playbacksource.NoopStore{}
	}
	if resolve == nil {
		resolve = lookupEmbyUserID
	}
	return &Service{fetch: fetch, sources: sources, resolveEmbyUserID: resolve, now: time.Now}
}

// ActiveSessions 返回全服会话，按稳定键排序避免轮询时列表跳动，播放中会话带已解析来源；供管理端使用。
func (s *Service) ActiveSessions(ctx context.Context) ([]Session, error) {
	sessions, err := s.loadSessions(ctx)
	if err != nil {
		return nil, err
	}
	resolved := s.resolveSources(ctx, sessions)
	sortSessionsStable(resolved)
	return resolved, nil
}

// UserSessions 返回 Ember 用户 userID 名下正在播放的会话，按最近活跃倒序；未绑定 Emby 时返回空列表。
func (s *Service) UserSessions(ctx context.Context, userID string) ([]UserSession, error) {
	embyUserID, err := s.resolveEmbyUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := []UserSession{}
	if embyUserID == "" {
		return out, nil
	}

	all, err := s.loadSessions(ctx)
	if err != nil {
		return nil, err
	}
	owned := make([]embyint.EmbySession, 0, len(all))
	for _, sess := range all {
		if sess.NowPlayingItem != nil && strings.TrimSpace(sess.UserID) == embyUserID {
			owned = append(owned, sess)
		}
	}
	sort.SliceStable(owned, func(i, j int) bool {
		return activityTime(owned[i]).After(activityTime(owned[j]))
	})

	for _, sess := range s.resolveSources(ctx, owned) {
		out = append(out, toUserSession(sess))
	}
	return out, nil
}

// loadSessions 在 TTL 内复用上次成功结果；失败不缓存，持锁期间的并发请求共享同一次上游调用。
func (s *Service) loadSessions(ctx context.Context) ([]embyint.EmbySession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cached != nil && s.now().Sub(s.cachedAt) < sessionCacheTTL {
		return s.cached, nil
	}
	sessions, err := s.fetch()
	if err != nil {
		logging.InfoCtx(ctx, "[NowPlaying] fetch Emby sessions failed: err=%v", err)
		return nil, fmt.Errorf("%w: %v", ErrSessionsUnavailable, err)
	}
	if sessions == nil {
		sessions = []embyint.EmbySession{}
	}
	s.cached = sessions
	s.cachedAt = s.now()
	return sessions, nil
}

// resolveSources 批量读取 Gateway 来源标记，按条目路径补全缺失来源或校正 Emby 原服标签。
func (s *Service) resolveSources(ctx context.Context, sessions []embyint.EmbySession) []Session {
	keys := make([]playbacksource.Key, 0, len(sessions))
	for _, sess := range sessions {
		if sess.NowPlayingItem != nil {
			keys = append(keys, sourceKey(sess))
		}
	}

	var records map[playbacksource.Key]playbacksource.Record
	if len(keys) > 0 {
		loaded, err := s.sources.BatchGet(ctx, keys)
		if err != nil {
			logging.InfoCtx(ctx, "[NowPlaying] BatchGet playback sources failed, falling back to Emby path: sessions=%d err=%v", len(keys), err)
		} else {
			records = loaded
		}
	}

	out := make([]Session, 0, len(sessions))
	for _, sess := range sessions {
		resolved := Session{EmbySession: sess}
		if sess.NowPlayingItem != nil {
			record, ok := records[sourceKey(sess)]
			if !ok || record.Source == "" {
				record = playbacksource.Record{Source: inferFallbackSource(sess.NowPlayingItem.Path)}
			} else if record.Source == playbacksource.SourceEmbyDirect &&
				inferFallbackSource(sess.NowPlayingItem.Path) == playbacksource.SourceEmbySTRM {
				// Gateway 回退时媒体路径可能为空或已展开为目标路径，使用 Emby 条目原始路径补判 STRM。
				record.Source = playbacksource.SourceEmbySTRM
			}
			resolved.Source = &record
		}
		out = append(out, resolved)
	}
	return out
}

func sourceKey(sess embyint.EmbySession) playbacksource.Key {
	return playbacksource.Key{
		EmbyUserID: strings.TrimSpace(sess.UserID),
		DeviceID:   strings.TrimSpace(sess.DeviceID),
		ItemID:     strings.TrimSpace(sess.NowPlayingItem.ID),
	}
}

// inferFallbackSource 按条目路径的 .strm 后缀识别 STRM，路径为空时默认归为 Emby 原服。
func inferFallbackSource(itemPath string) string {
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(itemPath)), ".strm") {
		return playbacksource.SourceEmbySTRM
	}
	return playbacksource.SourceEmbyDirect
}

// toUserSourceType 把内部来源折叠为用户可见的三类。
func toUserSourceType(source string) string {
	switch source {
	case playbacksource.SourceLocal:
		return SourceTypeLocal
	case playbacksource.SourceP115Transfer, playbacksource.SourceP115Reuse:
		return SourceTypeP115
	default:
		return SourceTypeEmby
	}
}

func toUserSession(sess Session) UserSession {
	item := sess.NowPlayingItem
	out := UserSession{
		ItemName:       item.Name,
		ItemType:       item.Type,
		SeriesName:     item.SeriesName,
		SeasonNumber:   item.ParentIndexNumber,
		EpisodeNumber:  item.IndexNumber,
		ProductionYear: item.ProductionYear,
		RunTimeTicks:   item.RunTimeTicks,
		DeviceName:     sess.DeviceName,
		ClientName:     sess.Client,
		RemoteEndpoint: sess.RemoteEndPoint,
	}
	if sess.Source != nil {
		out.SourceType = toUserSourceType(sess.Source.Source)
	}
	if state := sess.PlayState; state != nil {
		out.PositionTicks = state.PositionTicks
		out.IsPaused = state.IsPaused
		if knownPlayMethods[state.PlayMethod] {
			out.PlayMethod = state.PlayMethod
		}
	}
	return out
}

// sortSessionsStable 按播放中优先、用户名（忽略大小写）、设备名、会话 ID 排序；
// 只用播放期间不变的字段，避免 Emby 按活跃时间返回导致刷新时顺序抖动。
func sortSessionsStable(sessions []Session) {
	sort.SliceStable(sessions, func(i, j int) bool {
		a, b := sessions[i], sessions[j]
		if aPlaying, bPlaying := a.NowPlayingItem != nil, b.NowPlayingItem != nil; aPlaying != bPlaying {
			return aPlaying
		}
		if c := strings.Compare(strings.ToLower(a.UserName), strings.ToLower(b.UserName)); c != 0 {
			return c < 0
		}
		if c := strings.Compare(strings.ToLower(a.DeviceName), strings.ToLower(b.DeviceName)); c != 0 {
			return c < 0
		}
		return a.ID < b.ID
	})
}

// activityTime 解析 Emby LastActivityDate；无法解析时视为最早，排在末尾。
func activityTime(sess embyint.EmbySession) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(sess.LastActivityDate))
	if err != nil {
		return time.Time{}
	}
	return parsed
}

// lookupEmbyUserID 读取本地用户绑定的 emby_id；用户不存在或未绑定时返回空串。
func lookupEmbyUserID(ctx context.Context, userID string) (string, error) {
	var user models.User
	err := db.DB.WithContext(ctx).Select("id", "\"emby_id\"").Where("id = ?", userID).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("查询用户 Emby 绑定失败: %w", err)
	}
	return strings.TrimSpace(user.EmbyID), nil
}
