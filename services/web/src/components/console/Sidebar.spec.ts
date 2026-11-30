import { defineComponent, h, reactive } from 'vue'
import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'

import Sidebar from './Sidebar.vue'

const authStoreState = reactive({
  role: 'user' as 'user' | 'admin',
  isAdmin: false,
})

const routeState = reactive({
  path: '/console/dashboard',
  matched: [] as Array<{ meta: Record<string, unknown> }>,
})

vi.mock('@/store/auth', () => ({
  useAuthStore: vi.fn(() => ({
    get role() {
      return authStoreState.role
    },
    get isAdmin() {
      return authStoreState.isAdmin
    },
  })),
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
}))

const routerLinkStub = defineComponent({
  name: 'RouterLink',
  props: {
    to: { type: String, required: true },
  },
  setup(props, { slots, attrs }) {
    return () => h('a', { ...attrs, href: props.to, 'data-to': props.to }, slots.default?.())
  },
})

const mountSidebar = () =>
  mount(Sidebar, {
    global: {
      stubs: {
        'router-link': routerLinkStub,
        'el-icon': true,
        ProjectSourceLink: true,
        BrandMark: true,
      },
    },
  })

const setViewer = (role: 'user' | 'admin') => {
  authStoreState.role = role
  authStoreState.isAdmin = role === 'admin'
}

describe('Sidebar', () => {
  it('普通用户没有分区切换，显示续费中心', () => {
    setViewer('user')
    routeState.path = '/console/dashboard'
    const wrapper = mountSidebar()

    expect(wrapper.find('[role="radiogroup"]').exists()).toBe(false)
    expect(wrapper.find('[data-to="/console/renewal"]').exists()).toBe(true)
  })

  it('管理员在个人页面默认展示“我的”分区，且没有个人续费中心', () => {
    setViewer('admin')
    routeState.path = '/console/dashboard'
    const wrapper = mountSidebar()

    expect(wrapper.get('nav').find('[data-to="/console/dashboard"]').exists()).toBe(true)
    expect(wrapper.find('[data-to="/console/renewal"]').exists()).toBe(false)
    expect(wrapper.find('[data-to="/console/billing"]').exists()).toBe(false)
  })

  it('管理员切到“管理”分区后显示后台入口', async () => {
    setViewer('admin')
    routeState.path = '/console/dashboard'
    const wrapper = mountSidebar()

    const adminTab = wrapper.findAll('[role="radio"]').find((tab) => tab.text() === '管理')
    await adminTab!.trigger('click')

    const nav = wrapper.get('nav')
    expect(nav.find('[data-to="/console/billing"]').exists()).toBe(true)
    expect(nav.find('[data-to="/console/dashboard"]').exists()).toBe(false)
  })

  it('后台详情页默认展示“管理”分区并高亮父级条目', () => {
    setViewer('admin')
    routeState.path = '/console/playback/users/42'
    const wrapper = mountSidebar()

    const active = wrapper.get('[aria-current="page"]')
    expect(active.attributes('data-to')).toBe('/console/playback')
  })

  it('未收录在导航里的后台页面按路由 meta 归入“管理”分区', () => {
    setViewer('admin')
    routeState.path = '/console/sessions'
    routeState.matched = [{ meta: { role: 'admin' } }]
    const wrapper = mountSidebar()

    expect(wrapper.find('[data-to="/console/billing"]').exists()).toBe(true)
    routeState.matched = []
  })
})
