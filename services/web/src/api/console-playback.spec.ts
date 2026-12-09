import { beforeEach, describe, expect, it, vi } from 'vitest'

import { getMyNowPlaying, getMyPlaybackHistory } from './console'
import { request } from './request'

vi.mock('./request', () => ({
  request: vi.fn(),
}))

describe('用户端播放记录 API', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(request).mockResolvedValue({} as never)
  })

  it('正在播放走当前用户路由，并按需静默错误提示', async () => {
    await getMyNowPlaying()
    await getMyNowPlaying({ silent: true })

    expect(vi.mocked(request).mock.calls).toEqual([
      [{ url: '/profile/now-playing', method: 'get', silent: false }],
      [{ url: '/profile/now-playing', method: 'get', silent: true }],
    ])
  })

  it('播放历史透传筛选与分页参数', async () => {
    const params = {
      page: 2,
      pageSize: 50,
      keyword: '沙丘',
      startDate: '2026-01-01 00:00:00',
      endDate: '2026-01-31 23:59:59',
    }

    await getMyPlaybackHistory(params)

    expect(request).toHaveBeenCalledWith({
      url: '/profile/playback-history',
      method: 'get',
      params,
    })
  })
})
