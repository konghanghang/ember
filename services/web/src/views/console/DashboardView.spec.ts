import { defineComponent, h, reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import DashboardView from './DashboardView.vue'
import { getEntitlements } from '@/api/entitlements'
vi.mock('@/api/entitlements', () => ({ getEntitlements: vi.fn() }))
import { getMediaStats } from '@/api/console'

vi.mock('@/api/console', () => ({
  getMediaStats: vi.fn(),
}))

vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-router')>()
  return {
    ...actual,
    useRouter: () => ({ push: vi.fn() }),
  }
})

vi.mock('element-plus', () => ({
  ElMessage: {
    success: vi.fn(),
    error: vi.fn(),
  },
}))

const authStoreState = reactive({
  isAdmin: false,
})

const userStoreState = reactive({
  profile: {
    id: 'user_1',
    username: 'demo',
    role: 'user' as 'user' | 'admin',
    email: 'demo@example.com',
    embyId: 'emby_1',
    resourceAccessGranted: false,
      expiresAt: '2026-01-01T00:00:00Z',
    embyDisabled: true,
    isActive: true,
    createdAt: '2025-01-01T00:00:00Z',
  },
  embyUrl: 'https://emby.example.com',
  embyGatewayUrl: '',
  embyConfigured: true,
})

const fetchEmbyConfigMock = vi.fn()
const clearEmbyUrlMock = vi.fn()
const setEmbyConfiguredMock = vi.fn()

vi.mock('@/store/auth', () => ({
  useAuthStore: vi.fn(() => ({
    get isAdmin() {
      return authStoreState.isAdmin
    },
  })),
}))

vi.mock('@/store/user', () => ({
  useUserStore: vi.fn(() => ({
    get profile() {
      return userStoreState.profile
    },
    get embyUrl() {
      return userStoreState.embyUrl
    },
    get embyGatewayUrl() {
      return userStoreState.embyGatewayUrl
    },
    get embyConfigured() {
      return userStoreState.embyConfigured
    },
    fetchEmbyConfig: fetchEmbyConfigMock,
    clearEmbyUrl: clearEmbyUrlMock,
    setEmbyConfigured: setEmbyConfiguredMock,
  })),
}))

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', slots.default?.())
  },
})

const EmberEmptyStateCardStub = defineComponent({
  props: {
    title: { type: String, default: '' },
    description: { type: String, default: '' },
  },
  setup(props, { slots }) {
    return () =>
      h('div', { 'data-test': 'empty-state-card' }, [
        h('div', props.title),
        h('div', props.description),
        slots.actions?.(),
      ])
  },
})

function mountView() {
  return mount(DashboardView, {
    global: {
      directives: {
        loading: {
          mounted() {},
          updated() {},
        },
      },
      stubs: {
        'el-icon': passthroughStub,
        RecentLibrarySection: defineComponent({
          setup() {
            return () => h('div', { 'data-test': 'recent-library' }, 'recent-library')
          },
        }),
        EmberEmptyStateCard: EmberEmptyStateCardStub,
        CircleCloseFilled: passthroughStub,
        CopyDocument: passthroughStub,
        Film: passthroughStub,
        Monitor: passthroughStub,
        VideoPlay: passthroughStub,
      },
    },
  })
}

describe('DashboardView 过期用户概览', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getEntitlements).mockResolvedValue({data: [], businessTimezone: 'Asia/Shanghai'})
    authStoreState.isAdmin = false
    userStoreState.profile.expiresAt = '2026-01-01T00:00:00Z'
    userStoreState.profile.embyDisabled = true
    userStoreState.embyUrl = 'https://emby.example.com'
    userStoreState.embyGatewayUrl = ''
    userStoreState.embyConfigured = true

    fetchEmbyConfigMock.mockResolvedValue({
      configured: true,
      url: 'https://emby.example.com',
    })
    vi.mocked(getMediaStats).mockResolvedValue({
      success: true,
      configured: true,
      data: {
        movieCount: 321,
        seriesCount: 45,
        episodeCount: 6789,
      },
    })
  })

  it('仅展示当前生效权益的观看要求', async () => {
    vi.mocked(getEntitlements).mockResolvedValue({businessTimezone: 'Asia/Shanghai',data:[
      {userId:'user_1',planGroup:'A',planGroupName:'A',validityType:'permanent',expiresAt:null,isCurrent:false,watchRetention:{days:30,minMinutes:60,state:'waiting'}},
      {userId:'user_1',planGroup:'B',planGroupName:'B',validityType:'permanent',expiresAt:null,isCurrent:true},
    ]})
    const wrapper=mountView(); await flushPromises()
    expect(wrapper.text()).not.toContain('观看要求')
    wrapper.unmount()
    vi.mocked(getEntitlements).mockResolvedValue({businessTimezone:'Asia/Shanghai',data:[
      {userId:'user_1',planGroup:'A',planGroupName:'A',validityType:'permanent',expiresAt:null,isCurrent:true,watchRetention:{days:14,minMinutes:90,state:'checking'}},
    ]})
    const active=mountView();await flushPromises()
    expect(active.text()).toContain('观看要求：最近 14 天累计观看至少 90 分钟，每天检查。')
    active.unmount()
  })

  it('过期用户仍请求并展示片库统计，同时保持 Emby 入口锁定', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(fetchEmbyConfigMock).toHaveBeenCalledTimes(1)
    expect(getMediaStats).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('321')
    expect(wrapper.text()).toContain('45')
    expect(wrapper.text()).toContain('6789')
    expect(wrapper.text()).toContain('服务器访问已锁定')
    expect(wrapper.text()).not.toContain('当前可用')
    expect(wrapper.text()).not.toContain('打开')
  })

  it('配置 Gateway 地址时主推 Gateway 并将默认入口作为次入口，未配置时主推默认入口', async () => {
    userStoreState.profile.resourceAccessGranted = true
    userStoreState.profile.expiresAt = '2099-01-01T00:00:00Z'
    userStoreState.profile.embyDisabled = false
    userStoreState.embyUrl = 'https://emby.example.com'
    userStoreState.embyGatewayUrl = 'https://gateway.example.com'

    const dualWrapper = mountView()
    await flushPromises()

    const dualRows = dualWrapper.findAll('[data-test="emby-access-link"]')
    expect(dualRows).toHaveLength(2)
    expect(dualRows[0].text()).toContain('Gateway 入口')
    expect(dualRows[0].text()).toContain('推荐')
    expect(dualRows[0].text()).toContain('支持 115 直链播放')
    expect(dualRows[0].text()).toContain('https://gateway.example.com')
    expect(dualRows[0].findAll('button')[1].classes()).toContain('btn-ember')

    expect(dualRows[1].text()).toContain('默认入口')
    expect(dualRows[1].text()).toContain('原服地址，网页端或备用访问')
    expect(dualRows[1].text()).toContain('https://emby.example.com')
    expect(dualRows[1].findAll('button')[1].classes()).not.toContain('btn-ember')
    dualWrapper.unmount()

    userStoreState.embyGatewayUrl = ''
    const singleWrapper = mountView()
    await flushPromises()

    const singleRows = singleWrapper.findAll('[data-test="emby-access-link"]')
    expect(singleRows).toHaveLength(1)
    expect(singleRows[0].text()).toContain('默认入口')
    expect(singleRows[0].text()).not.toContain('Gateway 入口')
    expect(singleRows[0].findAll('button')[1].classes()).toContain('btn-ember')
    singleWrapper.unmount()

    userStoreState.embyGatewayUrl = 'https://emby.example.com/'
    const dedupWrapper = mountView()
    await flushPromises()

    const dedupRows = dedupWrapper.findAll('[data-test="emby-access-link"]')
    expect(dedupRows).toHaveLength(1)
    expect(dedupRows[0].text()).toContain('Gateway 入口')
    dedupWrapper.unmount()
  })
})
