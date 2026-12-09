import type { NowPlayingSession } from '@/types/api'

/** Emby ticks 单位为 100ns，1 秒 = 1e7 ticks */
const TICKS_PER_SECOND = 10_000_000

/** ticks 换算为整秒；非法值和负值按 0 处理 */
export function ticksToSeconds(ticks: number): number {
  if (!Number.isFinite(ticks) || ticks <= 0) return 0
  return Math.floor(ticks / TICKS_PER_SECOND)
}

/** 秒数格式化为播放器风格时长：有小时时为 H:MM:SS，否则为 M:SS */
export function formatPlaybackClock(totalSeconds: number): string {
  if (!Number.isFinite(totalSeconds) || totalSeconds < 0) return '0:00'
  const hours = Math.floor(totalSeconds / 3600)
  const minutes = Math.floor((totalSeconds % 3600) / 60)
  const seconds = Math.floor(totalSeconds % 60)
  const pad = (value: number) => String(value).padStart(2, '0')
  return hours > 0 ? `${hours}:${pad(minutes)}:${pad(seconds)}` : `${minutes}:${pad(seconds)}`
}

/**
 * 生成会话展示标题。
 * 剧集为「剧名 S02E05 · 单集名」，季集号缺失时退化为「剧名 · 单集名」；
 * 其他类型为片名，有年份时追加「(年份)」。
 */
export function formatNowPlayingTitle(session: NowPlayingSession): string {
  const itemName = session.itemName || '未知媒体'
  if (session.itemType !== 'Episode' || !session.seriesName) {
    return session.productionYear ? `${itemName} (${session.productionYear})` : itemName
  }

  const hasIndex = session.seasonNumber != null && session.episodeNumber != null
  const code = hasIndex
    ? ` S${String(session.seasonNumber).padStart(2, '0')}E${String(session.episodeNumber).padStart(2, '0')}`
    : ''
  return session.itemName ? `${session.seriesName}${code} · ${session.itemName}` : `${session.seriesName}${code}`
}

/** 是否有可用总时长；总时长缺失时页面只显示已播放时长，不画进度条 */
export function hasKnownRuntime(session: NowPlayingSession): boolean {
  return Number.isFinite(session.runTimeTicks) && session.runTimeTicks > 0
}

/** 播放进度百分比，限制在 0-100；总时长未知时为 0 */
export function nowPlayingProgressPercent(session: NowPlayingSession): number {
  if (!hasKnownRuntime(session)) return 0
  const position = Number.isFinite(session.positionTicks) ? session.positionTicks : 0
  return Math.max(0, Math.min(100, (position / session.runTimeTicks) * 100))
}

const playMethodLabels: Record<string, string> = {
  DirectPlay: '直接播放',
  DirectStream: '直接串流',
  Transcode: '转码'
}

/** 播放方式中文名；空字符串或未知值返回空串，页面据此不展示 */
export function playMethodLabel(method: string): string {
  return playMethodLabels[method] ?? ''
}

const sourceTypeLabels: Record<string, string> = {
  local: '本地硬盘',
  p115: '115',
  emby: 'Emby 原服'
}

/** 播放来源中文名；未知值返回空串，页面据此不展示 */
export function sourceTypeLabel(sourceType: string): string {
  return sourceTypeLabels[sourceType] ?? ''
}
