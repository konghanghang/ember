package handlers

import (
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
)

// SessionHandler 活跃会话处理器
type SessionHandler struct {
	embyService *embyint.EmbyService
	// getSessions 用于轻量测试注入；生产路径默认指向 embyService.GetSessions。
	getSessions func() ([]embyint.EmbySession, error)
	// playbackSourceStore 读取 Gateway 写入 Redis 的播放来源标记；不可用时静默降级。
	playbackSourceStore playbacksource.Store
}

// ActivePlaybackSource 表示正在播放会话的实际数据来源，供管理后台区分 115 / 本地硬盘 / STRM / 原服。
type ActivePlaybackSource struct {
	Type         string `json:"type"`
	AccountOwner string `json:"accountOwner,omitempty"`
	CacheHit     bool   `json:"cacheHit,omitempty"`
}

type ActiveNowPlayingItem struct {
	Name              string `json:"name"`
	ID                string `json:"id"`
	Type              string `json:"type"` // "Movie" 或 "Episode"
	MediaType         string `json:"mediaType"`
	RunTimeTicks      int64  `json:"runTimeTicks"`                // ticks（÷10000000=秒）
	SeriesName        string `json:"seriesName,omitempty"`        // 仅 Episode
	IndexNumber       int    `json:"indexNumber,omitempty"`       // 仅 Episode
	ParentIndexNumber int    `json:"parentIndexNumber,omitempty"` // 仅 Episode
	ProductionYear    int    `json:"productionYear,omitempty"`
}

type ActivePlayState struct {
	PositionTicks int64  `json:"positionTicks"`
	IsPaused      bool   `json:"isPaused"`
	IsMuted       bool   `json:"isMuted"`
	PlayMethod    string `json:"playMethod"` // "DirectPlay" / "DirectStream" / "Transcode"
}

type ActiveSession struct {
	ID                 string                `json:"id"`
	UserID             string                `json:"userId"`
	UserName           string                `json:"userName"`
	Client             string                `json:"client"`
	DeviceName         string                `json:"deviceName"`
	DeviceID           string                `json:"deviceId"`
	RemoteEndpoint     string                `json:"remoteEndpoint"`
	ApplicationVersion string                `json:"applicationVersion"`
	LastActivityDate   string                `json:"lastActivityDate"`
	NowPlayingItem     *ActiveNowPlayingItem `json:"nowPlayingItem,omitempty"`
	PlayState          *ActivePlayState      `json:"playState,omitempty"`
	PlaybackSource     *ActivePlaybackSource `json:"playbackSource,omitempty"`
}

// NewSessionHandler 创建活跃会话处理器
func NewSessionHandler() *SessionHandler {
	return NewSessionHandlerWithSourceStore(playbacksource.NoopStore{})
}

// NewSessionHandlerWithSourceStore 创建带播放来源存储的活跃会话处理器。
func NewSessionHandlerWithSourceStore(sourceStore playbacksource.Store) *SessionHandler {
	service := embyint.GetSharedService()
	if sourceStore == nil {
		sourceStore = playbacksource.NoopStore{}
	}
	return &SessionHandler{
		embyService:         service,
		getSessions:         service.GetSessions,
		playbackSourceStore: sourceStore,
	}
}

// inferFallbackPlaybackSource 在未命中网关 Redis 标记（如直连原服或 Redis 不可用）时根据路径后缀兜底判断。
func inferFallbackPlaybackSource(itemPath string) *ActivePlaybackSource {
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(itemPath)), ".strm") {
		return &ActivePlaybackSource{Type: playbacksource.SourceEmbySTRM}
	}
	return &ActivePlaybackSource{Type: playbacksource.SourceEmbyDirect}
}

// GetActiveSessions 获取当前活跃播放会话
// GET /api/v1/admin/sessions
func (h *SessionHandler) GetActiveSessions(c *gin.Context) {
	sessions, err := h.getSessions()
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	keys := make([]playbacksource.Key, 0, len(sessions))
	for _, s := range sessions {
		if s.NowPlayingItem == nil {
			continue
		}
		keys = append(keys, playbacksource.Key{
			EmbyUserID: s.UserID,
			DeviceID:   s.DeviceID,
			ItemID:     s.NowPlayingItem.ID,
		})
	}

	var sourceMap map[playbacksource.Key]playbacksource.Record
	if h.playbackSourceStore != nil && len(keys) > 0 {
		loaded, loadErr := h.playbackSourceStore.BatchGet(c.Request.Context(), keys)
		if loadErr != nil {
			log.Printf("[Session] BatchGet playback sources failed, falling back to Emby path: err=%v", loadErr)
		} else {
			sourceMap = loaded
		}
	}

	out := make([]ActiveSession, 0, len(sessions))
	for _, s := range sessions {
		dto := ActiveSession{
			ID:                 s.ID,
			UserID:             s.UserID,
			UserName:           s.UserName,
			Client:             s.Client,
			DeviceName:         s.DeviceName,
			DeviceID:           s.DeviceID,
			RemoteEndpoint:     s.RemoteEndPoint,
			ApplicationVersion: s.ApplicationVersion,
			LastActivityDate:   s.LastActivityDate,
		}

		if s.NowPlayingItem != nil {
			dto.NowPlayingItem = &ActiveNowPlayingItem{
				Name:              s.NowPlayingItem.Name,
				ID:                s.NowPlayingItem.ID,
				Type:              s.NowPlayingItem.Type,
				MediaType:         s.NowPlayingItem.MediaType,
				RunTimeTicks:      s.NowPlayingItem.RunTimeTicks,
				SeriesName:        s.NowPlayingItem.SeriesName,
				IndexNumber:       s.NowPlayingItem.IndexNumber,
				ParentIndexNumber: s.NowPlayingItem.ParentIndexNumber,
				ProductionYear:    s.NowPlayingItem.ProductionYear,
			}

			lookupKey := playbacksource.Key{
				EmbyUserID: strings.TrimSpace(s.UserID),
				DeviceID:   strings.TrimSpace(s.DeviceID),
				ItemID:     strings.TrimSpace(s.NowPlayingItem.ID),
			}
			if record, ok := sourceMap[lookupKey]; ok && record.Source != "" {
				dto.PlaybackSource = &ActivePlaybackSource{
					Type:         record.Source,
					AccountOwner: record.AccountOwner,
					CacheHit:     record.CacheHit,
				}
			} else {
				dto.PlaybackSource = inferFallbackPlaybackSource(s.NowPlayingItem.Path)
			}
		}

		if s.PlayState != nil {
			dto.PlayState = &ActivePlayState{
				PositionTicks: s.PlayState.PositionTicks,
				IsPaused:      s.PlayState.IsPaused,
				IsMuted:       s.PlayState.IsMuted,
				PlayMethod:    s.PlayState.PlayMethod,
			}
		}

		out = append(out, dto)
	}

	c.JSON(http.StatusOK, gin.H{"data": out})
}
