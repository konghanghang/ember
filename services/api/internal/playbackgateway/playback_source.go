package playbackgateway

import (
	"context"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/services/embytoken"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
)

const playbackSourceWriteTimeout = 500 * time.Millisecond

// fallbackPlaybackSourceType 根据 Emby 媒体路径后缀区分 STRM 与普通原服回退。
func fallbackPlaybackSourceType(mediaPath string) string {
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(mediaPath)), ".strm") {
		return playbacksource.SourceEmbySTRM
	}
	return playbacksource.SourceEmbyDirect
}

// recordPlaybackSource 将当前视频决策写入共享播放来源存储；写入失败不影响播放。
func (gateway *Gateway) recordPlaybackSource(
	ctx context.Context,
	principal embytoken.Principal,
	itemID string,
	record playbacksource.Record,
) {
	if gateway == nil || gateway.playbackSourceStore == nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), playbackSourceWriteTimeout)
	defer cancel()
	if err := gateway.playbackSourceStore.Record(writeCtx, playbacksource.Key{
		EmbyUserID: principal.User.EmbyID,
		DeviceID:   principal.DeviceID,
		ItemID:     itemID,
	}, record); err != nil {
		gateway.debugf("[PlaybackGateway] level=debug code=playback_source_record_failed itemId=%q source=%s errorType=%T", itemID, record.Source, err)
	}
}

// refreshPlaybackSource 在 Playing/Progress 事件后为来源标记续期，避免长片播放途中过期。
func (gateway *Gateway) refreshPlaybackSource(
	ctx context.Context,
	principal embytoken.Principal,
	itemID string,
) {
	if gateway == nil || gateway.playbackSourceStore == nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), playbackSourceWriteTimeout)
	defer cancel()
	if err := gateway.playbackSourceStore.Refresh(writeCtx, playbacksource.Key{
		EmbyUserID: principal.User.EmbyID,
		DeviceID:   principal.DeviceID,
		ItemID:     itemID,
	}); err != nil {
		gateway.debugf("[PlaybackGateway] level=debug code=playback_source_refresh_failed itemId=%q errorType=%T", itemID, err)
	}
}

// deletePlaybackSource 在 Stopped 事件后清理来源标记，避免下次播放沿用旧会话的首次转存状态。
func (gateway *Gateway) deletePlaybackSource(
	ctx context.Context,
	principal embytoken.Principal,
	itemID string,
) {
	if gateway == nil || gateway.playbackSourceStore == nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), playbackSourceWriteTimeout)
	defer cancel()
	if err := gateway.playbackSourceStore.Delete(writeCtx, playbacksource.Key{
		EmbyUserID: principal.User.EmbyID,
		DeviceID:   principal.DeviceID,
		ItemID:     itemID,
	}); err != nil {
		gateway.debugf("[PlaybackGateway] level=debug code=playback_source_delete_failed itemId=%q errorType=%T", itemID, err)
	}
}
