import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import TopBar from './TopBar.vue'

const routeState = vi.hoisted(() => ({
  name: 'console-dashboard',
  query: {} as Record<string, string | string[] | undefined>,
}))

const mocks = vi.hoisted(() => ({
  push: vi.fn(),
  success: vi.fn(),
  logout: vi.fn(),
  clearUserData: vi.fn(),
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
  useRouter: () => ({ push: mocks.push }),
}))

vi.mock('element-plus', () => ({
  ElMessage: { success: mocks.success },
}))

vi.mock('@/store/auth', () => ({
  useAuthStore: () => ({
    isAdmin: true,
    logout: mocks.logout,
  }),
}))

vi.mock('@/store/user', () => ({
  useUserStore: () => ({
    profile: {
      username: 'admin',
      email: 'admin@example.com',
    },
    clearUserData: mocks.clearUserData,
  }),
}))

const routeTitles = [
  ['console-users', '用户中心'],
  ['console-billing', '计费中心'],
  ['console-playback', '播放中心'],
  ['console-media-gaps', '缺集管理'],
  ['console-p115-seats', '115 车位'],
  ['console-p115-accounts', '115 账号'],
  ['console-p115', '115 网盘'],
  ['console-resource-submissions', '积分中心'],
  ['console-submission-review', '投稿管理'],
  ['console-my-playback', '播放记录'],
] as const

describe('TopBar', () => {
  it.each(routeTitles)('路由 %s 展示统一页面标题', (routeName, title) => {
    routeState.name = routeName
    const wrapper = shallowMount(TopBar, {
      props: { collapsed: false },
      global: {
        stubs: {
          DefaultAvatar: true,
          'el-dropdown': true,
          'el-icon': true,
        },
      },
    })

    expect(wrapper.get('p.text-lg').text()).toBe(title)
  })

  describe('退出登录', () => {
    const mountWithDropdown = () =>
      shallowMount(TopBar, {
        props: { collapsed: false },
        global: {
          stubs: {
            DefaultAvatar: true,
            'el-dropdown': { template: '<div><slot /><slot name="dropdown" /></div>' },
            'el-icon': true,
          },
        },
      })
    const clickLogout = async (wrapper: ReturnType<typeof mountWithDropdown>) => {
      const button = wrapper.findAll('button').find((item) => item.text().includes('退出登录'))
      await button!.trigger('click')
      await flushPromises()
    }

    beforeEach(() => {
      Object.values(mocks).forEach((mock) => mock.mockReset())
    })

    it('登出成功后提示并跳转登录页', async () => {
      mocks.logout.mockResolvedValue(undefined)

      await clickLogout(mountWithDropdown())

      expect(mocks.clearUserData).toHaveBeenCalledTimes(1)
      expect(mocks.success).toHaveBeenCalledWith('已登出')
      expect(mocks.push).toHaveBeenCalledWith('/login')
    })

    it('登出请求失败时仍清理本地数据并跳转登录页，不提示已登出', async () => {
      mocks.logout.mockRejectedValue(new Error('network'))

      await clickLogout(mountWithDropdown())

      expect(mocks.clearUserData).toHaveBeenCalledTimes(1)
      expect(mocks.push).toHaveBeenCalledWith('/login')
      expect(mocks.success).not.toHaveBeenCalled()
    })
  })
})
