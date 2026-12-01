import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import HomeEntry from './HomeEntry.vue'

const getRegistrationModeMock = vi.fn()
const authState = { isAuthenticated: false }

vi.mock('@/api/auth', () => ({
  getRegistrationMode: (...args: unknown[]) => getRegistrationModeMock(...args),
}))

vi.mock('@/store/auth', () => ({
  useAuthStore: () => authState,
}))

async function mountEntry() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/register', name: 'register', component: { template: '<div />' } },
      { path: '/login', component: { template: '<div />' } },
      { path: '/console/dashboard', component: { template: '<div />' } },
    ],
  })
  await router.push('/')
  await router.isReady()
  const wrapper = mount(HomeEntry, { global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

const links = (wrapper: Awaited<ReturnType<typeof mountEntry>>) =>
  wrapper.findAll('a').map((a) => [a.text(), a.attributes('href')])

describe('HomeEntry', () => {
  beforeEach(() => {
    getRegistrationModeMock.mockReset()
    authState.isAuthenticated = false
  })

  it('邀请注册模式提示需要兑换码', async () => {
    getRegistrationModeMock.mockResolvedValue({ mode: 'invite' })
    const wrapper = await mountEntry()
    expect(wrapper.get('[data-testid="registration-mode"]').text()).toBe('注册需要兑换码，没有请联系服务器管理员')
  })

  it('开放注册模式提示不需要兑换码', async () => {
    getRegistrationModeMock.mockResolvedValue({ mode: 'open' })
    const wrapper = await mountEntry()
    expect(wrapper.get('[data-testid="registration-mode"]').text()).toBe('现在开放注册，不需要兑换码')
  })

  it('注册模式读取失败时不显示说明', async () => {
    getRegistrationModeMock.mockRejectedValue(new Error('network'))
    const wrapper = await mountEntry()
    expect(wrapper.find('[data-testid="registration-mode"]').exists()).toBe(false)
  })

  it('未登录时提供注册为主按钮与登录为次按钮', async () => {
    getRegistrationModeMock.mockResolvedValue({ mode: 'invite' })
    const wrapper = await mountEntry()
    expect(links(wrapper)).toEqual([['注册', '/register'], ['登录', '/login']])
    expect(wrapper.findAll('a')[0].classes()).toContain('btn-ember')
  })

  it('已登录时将进入控制台升为主按钮，注册退为次按钮', async () => {
    authState.isAuthenticated = true
    getRegistrationModeMock.mockResolvedValue({ mode: 'open' })
    const wrapper = await mountEntry()
    expect(links(wrapper)).toEqual([['进入控制台', '/console/dashboard'], ['注册', '/register']])
    expect(wrapper.findAll('a')[0].classes()).toContain('btn-ember')
  })
})
