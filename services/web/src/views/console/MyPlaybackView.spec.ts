import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import MyPlaybackView from './MyPlaybackView.vue'
import { getMyNowPlaying, getMyPlaybackHistory } from '@/api/console'
import type { NowPlayingSession, UserPlaybackHistoryItem } from '@/types/api'

vi.mock('@/api/console', () => ({
  getMyNowPlaying: vi.fn(),
  getMyPlaybackHistory: vi.fn(),
}))

const pageHeaderStub = defineComponent({
  name: 'EmberPageHeaderCard',
  props: { title: { type: String, default: '' } },
  setup(props, { slots }) {
    return () =>
      h('section', { 'data-test': `header-${props.title}` }, [
        h('h1', props.title),
        slots.titleSuffix?.(),
        slots.actions?.(),
        slots.default?.(),
      ])
  },
})

const filterPanelStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', [slots.default?.(), slots.actions?.()])
  },
})

const searchInputStub = defineComponent({
  props: { modelValue: { type: String, default: '' } },
  emits: ['update:modelValue', 'enter'],
  setup(props, { emit }) {
    return () =>
      h('input', {
        'data-test': 'history-keyword',
        value: props.modelValue,
        onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
        onKeyup: () => emit('enter'),
      })
  },
})

const dateRangeStub = defineComponent({
  props: { modelValue: { type: Array, default: null } },
  emits: ['update:modelValue'],
  setup(_, { emit }) {
    return () =>
      h(
        'button',
        {
          'data-test': 'history-date-apply',
          onClick: () => emit('update:modelValue', ['2026-01-01 00:00:00', '2026-01-31 23:59:59']),
        },
        '选择日期'
      )
  },
})

const tableCardStub = defineComponent({
  props: { data: { type: Array, default: () => [] } },
  setup(props, { slots }) {
    return () =>
      h('section', [
        ...(props.data as UserPlaybackHistoryItem[]).map((row) =>
          h('div', { 'data-test': 'history-row' }, row.itemName)
        ),
        slots.pagination?.(),
      ])
  },
})

const paginationStub = defineComponent({
  props: {
    currentPage: { type: Number, default: 1 },
    pageSize: { type: Number, default: 20 },
  },
  emits: ['update:currentPage', 'update:pageSize', 'current-change', 'size-change'],
  setup(_, { emit }) {
    return () =>
      h('div', [
        h(
          'button',
          {
            'data-test': 'page-2',
            onClick: () => {
              emit('update:currentPage', 2)
              emit('current-change', 2)
            },
          },
          '第 2 页'
        ),
        h(
          'button',
          {
            'data-test': 'size-50',
            onClick: () => {
              emit('update:pageSize', 50)
              emit('size-change', 50)
            },
          },
          '每页 50'
        ),
      ])
  },
})

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('span', slots.default?.())
  },
})

function buildSession(overrides: Partial<NowPlayingSession> = {}): NowPlayingSession {
  return {
    itemName: '沙丘',
    itemType: 'Movie',
    positionTicks: 30 * 60 * 10_000_000,
    runTimeTicks: 120 * 60 * 10_000_000,
    isPaused: false,
    deviceName: 'Apple TV',
    clientName: 'Infuse',
    playMethod: 'DirectPlay',
    sourceType: 'local',
    remoteEndpoint: '203.0.113.10',
    ...overrides,
  }
}

function historyResponse(items: Partial<UserPlaybackHistoryItem>[] = [], total = items.length) {
  return {
    data: items.map((item) => ({
      itemName: '沙丘',
      itemType: 'Movie',
      playedAt: '2026-01-01T10:00:00+08:00',
      deviceName: 'Apple TV',
      clientName: 'Infuse',
      playDuration: 600,
      playDurationFormatted: '10m',
      ...item,
    })),
    total,
    page: 1,
    pageSize: 20,
  }
}

let visibilityState: DocumentVisibilityState = 'visible'

function setVisibility(state: DocumentVisibilityState) {
  visibilityState = state
  document.dispatchEvent(new Event('visibilitychange'))
}

// 记录本用例挂载的实例，afterEach 统一卸载，避免 document 监听跨用例泄漏
const mounted: Array<{ unmount: () => void }> = []

function mountView() {
  const wrapper = mount(MyPlaybackView, {
    global: {
      stubs: {
        EmberPageHeaderCard: pageHeaderStub,
        EmberFilterPanel: filterPanelStub,
        EmberSearchInput: searchInputStub,
        EmberDateRangeField: dateRangeStub,
        EmberTableCard: tableCardStub,
        'el-pagination': paginationStub,
        'el-table-column': true,
        'el-icon': passthroughStub,
      },
      directives: {
        loading: {},
      },
    },
  })
  let unmounted = false
  const unmount = wrapper.unmount.bind(wrapper)
  wrapper.unmount = () => {
    if (unmounted) return
    unmounted = true
    unmount()
  }
  mounted.push(wrapper)
  return wrapper
}

describe('MyPlaybackView', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
    visibilityState = 'visible'
    Object.defineProperty(document, 'visibilityState', {
      configurable: true,
      get: () => visibilityState,
    })
    vi.mocked(getMyNowPlaying).mockResolvedValue({ data: [] })
    vi.mocked(getMyPlaybackHistory).mockResolvedValue(historyResponse())
  })

  afterEach(() => {
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
    vi.useRealTimers()
  })

  it('剧集标题按「剧名 SxxExx · 单集名」补零展示', async () => {
    vi.mocked(getMyNowPlaying).mockResolvedValue({
      data: [
        buildSession({
          itemName: '重逢',
          itemType: 'Episode',
          seriesName: '漫长的季节',
          seasonNumber: 2,
          episodeNumber: 5,
        }),
      ],
    })

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-test="session-title"]').text()).toBe('漫长的季节 S02E05 · 重逢')
  })

  it('渲染进度、暂停、设备、客户端、播放方式、来源与完整 IP', async () => {
    vi.mocked(getMyNowPlaying).mockResolvedValue({
      data: [
        buildSession({ isPaused: true, playMethod: 'Transcode', sourceType: 'p115', remoteEndpoint: '2001:db8::1' }),
      ],
    })

    const wrapper = mountView()
    await flushPromises()

    const session = wrapper.get('[data-test="now-playing-session"]')
    expect(session.get('[data-test="session-progress"]').attributes('aria-valuenow')).toBe('25')
    expect(session.get('[data-test="session-progress-text"]').text()).toBe('30:00 / 2:00:00')
    expect(session.find('[data-test="session-paused"]').exists()).toBe(true)
    expect(session.get('[data-test="session-device"]').text()).toBe('Apple TV')
    expect(session.get('[data-test="session-client"]').text()).toBe('Infuse')
    expect(session.get('[data-test="session-play-method"]').text()).toBe('转码')
    expect(session.get('[data-test="session-source"]').text()).toBe('115')
    expect(session.get('[data-test="session-ip"]').text()).toBe('2001:db8::1')
  })

  it('总时长未知时只显示已播放时长，播放方式为空时不展示', async () => {
    vi.mocked(getMyNowPlaying).mockResolvedValue({
      data: [buildSession({ runTimeTicks: 0, playMethod: '', sourceType: 'emby' })],
    })

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-test="session-progress"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="session-progress-text"]').text()).toBe('30:00')
    expect(wrapper.find('[data-test="session-play-method"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="session-source"]').text()).toBe('Emby 原服')
    expect(wrapper.find('[data-test="session-paused"]').exists()).toBe(false)
  })

  it('没有会话时只显示一行空态', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-test="now-playing-empty"]').text()).toBe('当前没有正在播放的内容')
    expect(wrapper.find('[data-test="now-playing-session"]').exists()).toBe(false)
  })

  it('获取失败时只在正在播放区块显示失败与重试，历史区不受影响', async () => {
    vi.mocked(getMyNowPlaying).mockRejectedValueOnce(new Error('503'))
    vi.mocked(getMyPlaybackHistory).mockResolvedValue(historyResponse([{ itemName: '星际穿越' }]))

    const wrapper = mountView()
    await flushPromises()

    expect(getMyNowPlaying).toHaveBeenCalledWith({ silent: true })
    expect(wrapper.find('[data-test="now-playing-error"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-test="history-row"]').map((row) => row.text())).toEqual(['星际穿越'])

    vi.mocked(getMyNowPlaying).mockResolvedValueOnce({ data: [buildSession()] })
    await wrapper.get('[data-test="now-playing-retry"]').trigger('click')
    await flushPromises()

    expect(getMyNowPlaying).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-test="now-playing-error"]').exists()).toBe(false)
    expect(wrapper.findAll('[data-test="now-playing-session"]')).toHaveLength(1)
  })

  it('手动刷新按钮立即重新获取正在播放', async () => {
    const wrapper = mountView()
    await flushPromises()

    await wrapper.get('[data-test="now-playing-refresh"]').trigger('click')
    await flushPromises()

    expect(getMyNowPlaying).toHaveBeenCalledTimes(2)
  })

  it('每 10 秒静默轮询正在播放，历史记录不自动刷新', async () => {
    const wrapper = mountView()
    await flushPromises()
    expect(getMyNowPlaying).toHaveBeenCalledTimes(1)
    expect(getMyPlaybackHistory).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(9_999)
    expect(getMyNowPlaying).toHaveBeenCalledTimes(1)

    await vi.advanceTimersByTimeAsync(1)
    expect(getMyNowPlaying).toHaveBeenCalledTimes(2)

    await vi.advanceTimersByTimeAsync(20_000)
    expect(getMyNowPlaying).toHaveBeenCalledTimes(4)
    expect(getMyPlaybackHistory).toHaveBeenCalledTimes(1)

    wrapper.unmount()
  })

  it('标签页隐藏时暂停轮询，重新可见时立即刷新并恢复轮询', async () => {
    const wrapper = mountView()
    await flushPromises()

    setVisibility('hidden')
    await vi.advanceTimersByTimeAsync(30_000)
    expect(getMyNowPlaying).toHaveBeenCalledTimes(1)

    setVisibility('visible')
    await flushPromises()
    expect(getMyNowPlaying).toHaveBeenCalledTimes(2)

    await vi.advanceTimersByTimeAsync(10_000)
    expect(getMyNowPlaying).toHaveBeenCalledTimes(3)

    wrapper.unmount()
  })

  it('卸载后清理定时器与可见性监听', async () => {
    const wrapper = mountView()
    await flushPromises()
    wrapper.unmount()

    await vi.advanceTimersByTimeAsync(30_000)
    setVisibility('visible')
    await flushPromises()

    expect(getMyNowPlaying).toHaveBeenCalledTimes(1)
  })

  it('筛选与翻页触发历史请求并携带对应参数', async () => {
    vi.mocked(getMyPlaybackHistory).mockResolvedValue(historyResponse([{ itemName: '沙丘' }], 60))

    const wrapper = mountView()
    await flushPromises()
    expect(getMyPlaybackHistory).toHaveBeenLastCalledWith({ page: 1, pageSize: 20, keyword: undefined })

    await wrapper.get('[data-test="page-2"]').trigger('click')
    await flushPromises()
    expect(getMyPlaybackHistory).toHaveBeenLastCalledWith({ page: 2, pageSize: 20, keyword: undefined })

    await wrapper.get('[data-test="history-keyword"]').setValue(' 沙丘 ')
    await wrapper.get('[data-test="history-date-apply"]').trigger('click')
    await wrapper.get('[data-test="history-search"]').trigger('click')
    await flushPromises()
    expect(getMyPlaybackHistory).toHaveBeenLastCalledWith({
      page: 1,
      pageSize: 20,
      keyword: '沙丘',
      startDate: '2026-01-01 00:00:00',
      endDate: '2026-01-31 23:59:59',
    })

    await wrapper.get('[data-test="size-50"]').trigger('click')
    await flushPromises()
    expect(getMyPlaybackHistory).toHaveBeenLastCalledWith({
      page: 1,
      pageSize: 50,
      keyword: '沙丘',
      startDate: '2026-01-01 00:00:00',
      endDate: '2026-01-31 23:59:59',
    })

    await wrapper.get('[data-test="history-reset"]').trigger('click')
    await flushPromises()
    expect(getMyPlaybackHistory).toHaveBeenLastCalledWith({ page: 1, pageSize: 20, keyword: undefined })
    expect(getMyPlaybackHistory).toHaveBeenCalledTimes(5)

    wrapper.unmount()
  })
})
