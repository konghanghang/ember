import { defineComponent, h, nextTick } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'

import PaymentsView from './PaymentsView.vue'
import PaymentCenterView from './PaymentCenterView.vue'
import PlaybackCenterView from './PlaybackCenterView.vue'
import RedemptionCodesView from './RedemptionCodesView.vue'
import RedemptionHistoryView from './RedemptionHistoryView.vue'
import PlaybackHistoryView from './PlaybackHistoryView.vue'
import { getAllRedemptions, getPlaybackHistory } from '@/api/admin'
import UserCenterView from './UserCenterView.vue'
import PlanGroupsView from './PlanGroupsView.vue'
import SessionsView from './SessionsView.vue'

const routeState = vi.hoisted(() => ({
  query: {} as Record<string, string | string[] | undefined>,
}))
const routerPush = vi.hoisted(() => vi.fn())
const routerReplace = vi.hoisted(() => vi.fn())

const viewer = vi.hoisted(() => ({ isAdmin: true, can: () => true }))
vi.mock('@/store/auth', () => ({ useAuthStore: () => viewer }))

vi.mock('@/api/admin', () => ({
  getAllRedemptions: vi.fn(),
  getPlaybackHistory: vi.fn(),
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
  useRouter: () => ({
    push: routerPush,
    replace: routerReplace,
  }),
}))

const pageHeaderStub = defineComponent({
  name: 'EmberPageHeaderCard',
  props: {
    title: { type: String, required: true },
  },
  setup(props, { slots }) {
    return () => h('section', {
      'data-test': 'center-header',
      'data-title': props.title,
    }, [
      h('div', { 'data-test': 'center-actions' }, slots.actions?.()),
      slots.default?.(),
    ])
  },
})

const segmentTabsStub = defineComponent({
  name: 'EmberSegmentTabs',
  props: ['tabs', 'modelValue'],
  setup() {
    return () => h('div', { 'data-test': 'center-tabs' })
  },
})

const headerCases = [
  [UserCenterView, '用户中心'],
  [PaymentCenterView, '计费中心'],
  [PlaybackCenterView, '播放中心'],
] as const

describe('管理端中心页', () => {
  it.each(headerCases)('%s 由中心页统一承载标题', (component, title) => {
    routeState.query = {}
    const wrapper = shallowMount(component, {
      global: {
        stubs: {
          EmberPageHeaderCard: pageHeaderStub,
          EmberSegmentTabs: segmentTabsStub,
          'el-icon': true,
        },
      },
    })

    const headers = wrapper.findAll('[data-test="center-header"]')
    expect(headers).toHaveLength(1)
    expect(headers[0].attributes('data-title')).toBe(title)
  })

  it('计费中心根据 tab 查询参数直接展示套餐分组', () => {
    routeState.query = { tab: 'groups', syncBatchId: 'batch_1' }
    const wrapper = shallowMount(PaymentCenterView, {
      global: {
        stubs: {
          EmberPageHeaderCard: pageHeaderStub,
          EmberSegmentTabs: segmentTabsStub,
          'el-icon': true,
        },
      },
    })

    expect(wrapper.findComponent(PlanGroupsView).exists()).toBe(true)
  })

  it('用户中心只承载用户管理，不重复提供套餐分组', () => {
    routeState.query = { tab: 'groups' }
    const wrapper = shallowMount(UserCenterView, {
      global: {
        stubs: {
          EmberPageHeaderCard: pageHeaderStub,
          EmberSegmentTabs: segmentTabsStub,
        },
      },
    })

    expect(wrapper.findComponent(PlanGroupsView).exists()).toBe(false)
    expect(wrapper.findComponent(segmentTabsStub).exists()).toBe(false)
  })

  it('计费中心切换套餐分组时只更新当前路由的 tab', async () => {
    routeState.query = {}
    routerReplace.mockClear()
    const wrapper = shallowMount(PaymentCenterView, {
      global: {
        stubs: {
          EmberPageHeaderCard: pageHeaderStub,
          EmberSegmentTabs: segmentTabsStub,
        },
      },
    })

    wrapper.findComponent(segmentTabsStub).vm.$emit('change', 'groups')
    await nextTick()

    expect(routerReplace).toHaveBeenCalledWith({ query: { tab: 'groups' } })
  })
})


describe('计费中心兑换管理', () => {
  it.each([
    ['codes', RedemptionCodesView],
    ['history', RedemptionHistoryView],
  ] as const)('%s 直接嵌入对应页面并保留计费中心唯一页头', (tab, component) => {
    routeState.query = { tab }
    routerReplace.mockClear()
    const wrapper = shallowMount(PaymentCenterView, {
      global: { stubs: { EmberPageHeaderCard: pageHeaderStub, EmberSegmentTabs: segmentTabsStub } },
    })
    expect(wrapper.findComponent(component).exists()).toBe(true)
    expect(wrapper.findComponent(component).props('embedded')).toBe(true)
    expect(wrapper.findAll('[data-test="center-header"]')).toHaveLength(1)
    expect(routerReplace).not.toHaveBeenCalled()
    const tabs = wrapper.findComponent(segmentTabsStub)
    expect(tabs.props('modelValue')).toBe(tab)
    expect(tabs.props('tabs').map((item: { label: string }) => item.label))
      .toEqual(['付费方案', '支付记录', '兑换码', '兑换记录', '套餐分组'])
  })

  it.each(['codes', 'history'])('切换到 %s 保留其他查询参数', async (tab) => {
    routeState.query = { tab: 'plans', source: 'bookmark' }
    routerReplace.mockClear()
    const wrapper = shallowMount(PaymentCenterView, {
      global: { stubs: { EmberPageHeaderCard: pageHeaderStub, EmberSegmentTabs: segmentTabsStub } },
    })
    wrapper.findComponent(segmentTabsStub).vm.$emit('change', tab)
    await nextTick()
    expect(routerReplace).toHaveBeenCalledWith({ query: { tab, source: 'bookmark' } })
  })
})


describe('计费中心非法分段', () => {
  it.each(['unknown', ['codes', 'history']])('非法 tab %s 回到付费方案并保留其他参数', (tab) => {
    routeState.query = { tab, source: 'bookmark' }
    routerReplace.mockClear()
    const wrapper = shallowMount(PaymentCenterView, {
      global: { stubs: { EmberPageHeaderCard: pageHeaderStub, EmberSegmentTabs: segmentTabsStub } },
    })
    expect(wrapper.findComponent(segmentTabsStub).props('modelValue')).toBe('plans')
    expect(routerReplace).toHaveBeenCalledWith({ query: { tab: 'plans', source: 'bookmark' } })
  })
})


describe('播放中心默认分段', () => {
  it.each([[undefined], ['unknown']])('tab 为 %s 时默认展示实时会话', (tab) => {
    routeState.query = tab === undefined ? {} : { tab }
    routerReplace.mockClear()
    const wrapper = shallowMount(PlaybackCenterView, {
      global: { stubs: { EmberPageHeaderCard: pageHeaderStub, EmberSegmentTabs: segmentTabsStub } },
    })
    expect(wrapper.findComponent(segmentTabsStub).props('modelValue')).toBe('sessions')
    expect(wrapper.findComponent(SessionsView).exists()).toBe(true)
    if (tab !== undefined) {
      expect(routerReplace).toHaveBeenCalledWith({ query: { tab: 'sessions' } })
    }
  })
})

it('运营通过深链打开支付记录时回到付费方案', () => {
  const tab = 'payments'
  viewer.isAdmin = false
  routeState.query = { tab }
  const wrapper = shallowMount(PaymentCenterView, {
    global: { stubs: { EmberPageHeaderCard: pageHeaderStub, EmberSegmentTabs: segmentTabsStub } },
  })
  const tabs = wrapper.findComponent(segmentTabsStub).props()
  expect(tabs.modelValue).toBe('plans')
  expect(tabs.tabs.map((item: { key: string }) => item.key)).not.toContain(tab)
  expect(wrapper.findComponent(PaymentsView).exists()).toBe(false)
  wrapper.unmount()
  viewer.isAdmin = true
})

it('运营可直达兑换码列表，超级管理员可进入管理支付', () => {
  viewer.isAdmin = false
  routeState.query = { tab: 'codes' }
  const wrapper = shallowMount(PaymentCenterView)
  expect(wrapper.findComponent(RedemptionCodesView).exists()).toBe(true)
  wrapper.unmount()
  viewer.isAdmin = true
  routeState.query = { tab: 'payments' }
  expect(shallowMount(PaymentCenterView).findComponent(PaymentsView).exists()).toBe(true)
})

it('运营进入兑换记录即查询全部，支持用户名和完整兑换码组合筛选及重置', async () => {
  viewer.isAdmin = false
  vi.mocked(getAllRedemptions).mockResolvedValue({ data: [{ code: 'TEST-CODE' }], total: 1 } as never)
  const wrapper = shallowMount(RedemptionHistoryView, { global: { stubs: ['el-icon', 'el-table-column', 'el-pagination'] } })
  await flushPromises()
  expect(getAllRedemptions).toHaveBeenCalledWith({ page: 1, pageSize: 10 })
  const vm = wrapper.vm as unknown as {
    queryParams: { username: string; code: string }
    tableData: unknown[]
    handleSearch(): void
    handleReset(): void
  }
  expect(vm.tableData).toEqual([{ code: 'TEST-CODE' }])
  vm.queryParams.username = ' part '
  vm.queryParams.code = ' TEST-CODE '
  vm.handleSearch()
  expect(getAllRedemptions).toHaveBeenLastCalledWith({ page: 1, pageSize: 10, username: 'part', code: 'TEST-CODE' })
  vm.handleReset()
  expect(getAllRedemptions).toHaveBeenLastCalledWith({ page: 1, pageSize: 10 })
  wrapper.unmount()
  viewer.isAdmin = true
})

it('运营即使持有旧权限也不能打开播放中心或按用户名查询', async () => {
  viewer.isAdmin = false
  routeState.query = { tab: 'sessions' }
  const center = shallowMount(PlaybackCenterView, {
    global: { stubs: { EmberPageHeaderCard: pageHeaderStub, EmberSegmentTabs: segmentTabsStub } },
  })
  expect(center.findComponent(SessionsView).exists()).toBe(false)
  center.unmount()
  routeState.query = { username: 'member' }
  const wrapper = shallowMount(PlaybackHistoryView, {
    global: { stubs: ['el-table-column', 'el-icon', 'el-pagination'] },
  })
  const vm = wrapper.vm as unknown as { queryParams: { username: string }; fetchData(): Promise<void> }
  vm.queryParams.username = 'member'
  await vm.fetchData()
  expect(getPlaybackHistory).not.toHaveBeenCalled()
  wrapper.unmount()
  viewer.isAdmin = true
})
