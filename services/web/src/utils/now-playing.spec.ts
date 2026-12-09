import { describe, expect, it } from 'vitest'

import {
  formatNowPlayingTitle,
  formatPlaybackClock,
  hasKnownRuntime,
  nowPlayingProgressPercent,
  playMethodLabel,
  sourceTypeLabel,
  ticksToSeconds,
} from './now-playing'
import type { NowPlayingSession } from '@/types/api'

function buildSession(overrides: Partial<NowPlayingSession> = {}): NowPlayingSession {
  return {
    itemName: '沙丘',
    itemType: 'Movie',
    positionTicks: 0,
    runTimeTicks: 0,
    isPaused: false,
    deviceName: 'Apple TV',
    clientName: 'Infuse',
    playMethod: 'DirectPlay',
    sourceType: 'local',
    remoteEndpoint: '203.0.113.10',
    ...overrides,
  }
}

describe('now-playing utils', () => {
  it('剧集标题补零为两位季集号', () => {
    const session = buildSession({
      itemName: '重逢',
      itemType: 'Episode',
      seriesName: '漫长的季节',
      seasonNumber: 2,
      episodeNumber: 5,
    })
    expect(formatNowPlayingTitle(session)).toBe('漫长的季节 S02E05 · 重逢')
  })

  it('剧集缺少季集号时只保留剧名与单集名', () => {
    const session = buildSession({ itemName: '特别篇', itemType: 'Episode', seriesName: '漫长的季节' })
    expect(formatNowPlayingTitle(session)).toBe('漫长的季节 · 特别篇')
  })

  it('电影标题带年份，无年份时只显示片名', () => {
    expect(formatNowPlayingTitle(buildSession({ productionYear: 2021 }))).toBe('沙丘 (2021)')
    expect(formatNowPlayingTitle(buildSession())).toBe('沙丘')
  })

  it('ticks 换算与时长格式化', () => {
    expect(ticksToSeconds(65 * 10_000_000)).toBe(65)
    expect(ticksToSeconds(-1)).toBe(0)
    expect(formatPlaybackClock(65)).toBe('1:05')
    expect(formatPlaybackClock(3600 + 2 * 60 + 3)).toBe('1:02:03')
  })

  it('进度按总时长计算并限制在 0-100，总时长未知时为 0', () => {
    expect(nowPlayingProgressPercent(buildSession({ positionTicks: 30, runTimeTicks: 120 }))).toBe(25)
    expect(nowPlayingProgressPercent(buildSession({ positionTicks: 200, runTimeTicks: 100 }))).toBe(100)
    expect(nowPlayingProgressPercent(buildSession({ positionTicks: 30, runTimeTicks: 0 }))).toBe(0)
    expect(hasKnownRuntime(buildSession({ runTimeTicks: 0 }))).toBe(false)
  })

  it('播放方式与来源映射中文，空值或未知值返回空串', () => {
    expect(playMethodLabel('DirectPlay')).toBe('直接播放')
    expect(playMethodLabel('DirectStream')).toBe('直接串流')
    expect(playMethodLabel('Transcode')).toBe('转码')
    expect(playMethodLabel('')).toBe('')
    expect(sourceTypeLabel('local')).toBe('本地硬盘')
    expect(sourceTypeLabel('p115')).toBe('115')
    expect(sourceTypeLabel('emby')).toBe('Emby 原服')
    expect(sourceTypeLabel('unknown')).toBe('')
  })
})
