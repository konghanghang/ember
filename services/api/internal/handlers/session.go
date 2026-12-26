package handlers

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/konghang/ember/backend/internal/common/httpx"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/middleware"
	"github.com/konghang/ember/backend/internal/services/nowplaying"
	"github.com/konghang/ember/backend/internal/services/permission"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
)

// SessionHandler 活跃会话处理器：管理端实时会话与用户端正在播放共用同一会话服务（含共享缓存）。
type SessionHandler struct {
	service *nowplaying.Service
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

// NewSessionHandler 创建不读取 Gateway 播放来源的活跃会话处理器。
func NewSessionHandler() *SessionHandler {
	return NewSessionHandlerWithSourceStore(playbacksource.NoopStore{})
}

// NewSessionHandlerWithSourceStore 创建带播放来源存储的活跃会话处理器。
func NewSessionHandlerWithSourceStore(sourceStore playbacksource.Store) *SessionHandler {
	return NewSessionHandlerWithService(nowplaying.NewService(sourceStore))
}

// NewSessionHandlerWithService 使用指定会话服务创建处理器，供测试注入。
func NewSessionHandlerWithService(service *nowplaying.Service) *SessionHandler {
	return &SessionHandler{service: service}
}

// GetActiveSessions 获取当前活跃播放会话
// GET /api/v1/admin/sessions
func (h *SessionHandler) GetActiveSessions(c *gin.Context) {
	sessions, err := h.service.ActiveSessions(c.Request.Context())
	if err != nil {
		httpx.InternalError(c, err)
		return
	}

	out := make([]ActiveSession, 0, len(sessions))
	operator := middleware.IsOperator(c)
	for _, s := range sessions {
		item := toActiveSession(s)
		if operator {
			item.RemoteEndpoint = permission.MaskIP(item.RemoteEndpoint)
		}
		out = append(out, item)
	}
	c.JSON(http.StatusOK, gin.H{"data": out})
}

// GetCurrentUserNowPlaying 返回当前登录用户自己的正在播放会话；Emby 不可用时返回 503。
// GET /api/v1/profile/now-playing
func (h *SessionHandler) GetCurrentUserNowPlaying(c *gin.Context) {
	userID := c.GetString("userID")
	if userID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}

	sessions, err := h.service.UserSessions(c.Request.Context(), userID)
	if err != nil {
		if errors.Is(err, nowplaying.ErrSessionsUnavailable) {
			logging.InfoCtx(c.Request.Context(), "[NowPlaying] user sessions unavailable: userId=%s", userID)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": nowplaying.ErrSessionsUnavailable.Error()})
			return
		}
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": sessions})
}

// toActiveSession 把带来源的会话映射为管理端 DTO，保留账号归属与缓存命中等管理员可见细节。
func toActiveSession(s nowplaying.Session) ActiveSession {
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
	if item := s.NowPlayingItem; item != nil {
		dto.NowPlayingItem = &ActiveNowPlayingItem{
			Name:              item.Name,
			ID:                item.ID,
			Type:              item.Type,
			MediaType:         item.MediaType,
			RunTimeTicks:      item.RunTimeTicks,
			SeriesName:        item.SeriesName,
			IndexNumber:       item.IndexNumber,
			ParentIndexNumber: item.ParentIndexNumber,
			ProductionYear:    item.ProductionYear,
		}
	}
	if s.Source != nil {
		dto.PlaybackSource = &ActivePlaybackSource{
			Type:         s.Source.Source,
			AccountOwner: s.Source.AccountOwner,
			CacheHit:     s.Source.CacheHit,
		}
	}
	if state := s.PlayState; state != nil {
		dto.PlayState = &ActivePlayState{
			PositionTicks: state.PositionTicks,
			IsPaused:      state.IsPaused,
			IsMuted:       state.IsMuted,
			PlayMethod:    state.PlayMethod,
		}
	}
	return dto
}
