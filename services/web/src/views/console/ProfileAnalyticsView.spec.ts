import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import ProfileAnalyticsView from './ProfileAnalyticsView.vue'
import { getProfileAnalytics } from '@/api/console'

vi.mock('@/api/console', () => ({
  getProfileAnalytics: vi.fn(),
}))

vi.mock('vue-router', () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ replace: vi.fn() }),
}))

vi.mock('element-plus', () => ({
  ElMessage: { warning: vi.fn() },
}))

// 记录用户端传给共享画像组件的属性，并渲染 toolbar-suffix 插槽以检查跳转入口。
const profileContentStub = defineComponent({
  name: 'PlaybackProfileContent',
  props: {
    showRecentRecords: { type: Boolean, default: true },
  },
  setup(props, { slots }) {
    return () =>
      h('div', { 'data-test': 'profile-content', 'data-show-recent': String(props.showRecentRecords) }, [
        slots['toolbar-suffix']?.(),
      ])
  },
})

const routerLinkStub = defineComponent({
  props: {
    to: { type: String, required: true },
  },
  setup(props, { slots, attrs }) {
    return () => h('a', { ...attrs, href: props.to }, slots.default?.())
  },
})

describe('ProfileAnalyticsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getProfileAnalytics).mockResolvedValue({ data: null } as never)
  })

  it('用户端不展示最近播放记录，并提供播放记录页入口', async () => {
    const wrapper = mount(ProfileAnalyticsView, {
      global: {
        stubs: {
          PlaybackProfileContent: profileContentStub,
          RouterLink: routerLinkStub,
          'el-icon': true,
        },
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-test="profile-content"]').attributes('data-show-recent')).toBe('false')
    const link = wrapper.get('[data-test="my-playback-link"]')
    expect(link.attributes('href')).toBe('/console/my-playback')
    expect(link.text()).toContain('查看播放记录')
  })
})
