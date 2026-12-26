import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import SessionsView from './SessionsView.vue'
import { getActiveSessions } from '@/api/admin'

const viewer = vi.hoisted(() => ({ isAdmin: true }))
vi.mock('@/store/auth', () => ({ useAuthStore: () => viewer }))

vi.mock('@/api/admin', () => ({
  getActiveSessions: vi.fn(),
}))

const pageHeaderStub = defineComponent({
  name: 'EmberPageHeaderCard',
  props: {
    hideTitle: Boolean,
    title: String,
  },
  setup(props, { slots }) {
    return () => h('div', { 'data-test': 'page-header', 'data-hide-title': String(props.hideTitle) }, [
      slots.titleSuffix?.(),
      slots.actions?.(),
      slots.default?.(),
    ])
  },
})

const emptyStateStub = defineComponent({
  name: 'EmberEmptyStateCard',
  props: {
    title: String,
    description: String,
  },
  setup(props, { slots }) {
    return () => h('div', { 'data-test': 'empty-state' }, [
      h('p', props.title),
      slots.actions?.(),
    ])
  },
})

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', slots.default?.())
  },
})

function mountView(props: { embedded?: boolean } = {}) {
  return mount(SessionsView, {
    props,
    global: {
      stubs: {
        EmberPageHeaderCard: pageHeaderStub,
        EmberEmptyStateCard: emptyStateStub,
        'el-icon': passthroughStub,
        'el-switch': passthroughStub,
      },
    },
  })
}

describe('SessionsView', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
  })

  afterEach(() => {
    viewer.isAdmin = true
    vi.useRealTimers()
  })

  it('运营打开旧会话页时不请求或轮询', async () => {
    viewer.isAdmin = false
    const wrapper = mountView()
    await vi.advanceTimersByTimeAsync(20000)
    expect(getActiveSessions).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it.each([['personal', '个人 115'], ['current_user', '个人 115'], ['shared', '共享 115'], ['seat_host', '车主 115']])('嵌入态展示 %s 来源及会话详情', async (accountOwner, label) => {
    vi.mocked(getActiveSessions).mockResolvedValue({
      data: [
        {
          id: 's1',
          userId: 'u1',
          userName: 'alice',
          client: 'Infuse',
          deviceId: 'dev-1',
          deviceName: 'Apple TV',
          remoteEndpoint: '127.0.0.1',
          applicationVersion: '8.0',
          lastActivityDate: '2026-10-20T10:00:00Z',
          playState: {
            isPaused: false,
            isMuted: false,
            playMethod: 'DirectPlay',
            positionTicks: 300_0000000,
          },
          nowPlayingItem: {
            id: 'm1',
            name: 'Dune',
            type: 'Movie',
            mediaType: 'Video',
            productionYear: 2021,
            runTimeTicks: 600_0000000,
          },
          playbackSource: {
            type: 'p115_transfer',
            accountOwner,
            cacheHit: true,
          },
        },
        {
          id: 's2',
          userId: 'u2',
          userName: 'bob',
          client: 'SenPlayer',
          deviceId: 'dev-2',
          deviceName: 'iPad',
          remoteEndpoint: '127.0.0.2',
          applicationVersion: '1.0',
          lastActivityDate: '2026-10-20T10:00:05Z',
          playState: {
            isPaused: false,
            isMuted: false,
            playMethod: 'DirectPlay',
            positionTicks: 100_0000000,
          },
          nowPlayingItem: {
            id: 'm2',
            name: 'Arrival',
            type: 'Movie',
            mediaType: 'Video',
            productionYear: 2016,
            runTimeTicks: 600_0000000,
          },
          playbackSource: {
            type: 'local',
          },
        },
      ],
    })

    const wrapper = mountView({ embedded: true })
    await flushPromises()

    expect(wrapper.get('[data-test="page-header"]').attributes('data-hide-title')).toBe('true')
    expect(wrapper.text()).toContain('alice')
    expect(wrapper.text()).toContain('Dune (2021)')
    expect(wrapper.text()).toContain('直接播放')
    const sourceBadges = wrapper.findAll('[data-test="playback-source-badge"]')
    expect(sourceBadges).toHaveLength(2)
    expect(sourceBadges[0].text()).toBe('115 首次转存')
    expect(sourceBadges[0].attributes('title')).toContain(label)
    expect(sourceBadges[0].attributes('title')).toContain('命中直链缓存')
    expect(sourceBadges[1].text()).toBe('本地硬盘')
    wrapper.unmount()
  })

  it('加载失败时展示可点击重试按钮并支持重新获取', async () => {
    vi.mocked(getActiveSessions)
      .mockRejectedValueOnce(new Error('network error'))
      .mockResolvedValueOnce({ data: [] })

    const wrapper = mountView()
    await flushPromises()

    const retryButton = wrapper.findAll('button').find(btn => btn.text().includes('重新获取'))
    expect(retryButton).toBeTruthy()
    expect(retryButton!.classes()).toContain('cursor-pointer')

    await retryButton!.trigger('click')
    await flushPromises()

    expect(getActiveSessions).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('当前没有活跃的播放会话')
    wrapper.unmount()
  })
})
