import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import LoginView from './LoginView.vue'
import { installAuthGuards, routes } from '@/router'
import { useAuthStore } from '@/store/auth'
import type { UserInfo } from '@/types/api'

const getProfileMock = vi.fn()
const getLoginProtectionConfigMock = vi.fn()
const loginMock = vi.fn()
const loginWithTelegramMock = vi.fn()
const warningMock = vi.fn()
const errorMock = vi.fn()
const successMock = vi.fn()

vi.mock('@/api/console', () => ({
  getProfile: (...args: unknown[]) => getProfileMock(...args),
}))

vi.mock('@/api/auth', () => ({
  login: (...args: unknown[]) => loginMock(...args),
  loginWithTelegram: (...args: unknown[]) => loginWithTelegramMock(...args),
  logout: vi.fn(),
  register: vi.fn(),
  getLoginProtectionConfig: (...args: unknown[]) => getLoginProtectionConfigMock(...args),
}))

vi.mock('element-plus', () => ({
  ElMessage: {
    warning: (...args: unknown[]) => warningMock(...args),
    error: (...args: unknown[]) => errorMock(...args),
    success: (...args: unknown[]) => successMock(...args),
  },
}))

function buildUser(overrides: Partial<UserInfo> = {}): UserInfo {
  return {
    id: 'u1',
    username: 'tester',
    role: 'user',
    passwordResetRequired: false,
    ...overrides,
  } as UserInfo
}

async function mountLoginAt(path: string) {
  const pinia = createPinia()
  setActivePinia(pinia)
  const router = createRouter({
    history: createMemoryHistory(),
    routes,
  })
  installAuthGuards(router)
  useAuthStore().setAuth('recoverable-token')
  await router.push(path)
  await router.isReady()

  const wrapper = mount(LoginView, {
    global: {
      plugins: [pinia, router],
      stubs: {
        RouterLink: { template: '<a><slot /></a>' },
        ElIcon: { template: '<span><slot /></span>' },
        ElForm: { template: '<form><slot /></form>' },
        ElInput: { template: '<input />' },
        ElButton: {
          props: ['disabled', 'loading'],
          template: '<button type="button" :disabled="disabled || loading"><slot /></button>',
        },
        TurnstileWidget: true,
        TelegramLoginWidget: {
          name: 'TelegramLoginWidget',
          props: ['botUsername'],
          emits: ['auth', 'error'],
          template: '<div data-testid="telegram-widget-stub" :data-bot="botUsername"></div>',
        },
      },
    },
  })
  await flushPromises()
  return { wrapper, router }
}

describe('LoginView session recovery', () => {
  beforeEach(() => {
    window.localStorage.clear()
    getProfileMock.mockReset()
    getLoginProtectionConfigMock.mockResolvedValue({
      turnstileLoginEnabled: false,
      turnstileSiteKey: '',
    })
    warningMock.mockReset()
    errorMock.mockReset()
    successMock.mockReset()
  })

  it('retries profile loading from the existing login page recovery state', async () => {
    getProfileMock.mockResolvedValue(buildUser())
    const { wrapper, router } = await mountLoginAt('/login?redirect=/console/dashboard&recovery=profile')

    expect(wrapper.text()).toContain('会话暂时无法恢复')
    expect(wrapper.find('[role="status"][aria-live="polite"]').exists()).toBe(true)

    const retryButton = wrapper.findAll('button').find((button) => button.text().includes('重试'))
    expect(retryButton, '未找到恢复重试按钮').toBeTruthy()
    await retryButton!.trigger('click')
    await flushPromises()

    expect(getProfileMock).toHaveBeenCalledTimes(1)
    await vi.waitFor(() => {
      expect(router.currentRoute.value.name).toBe('console-dashboard')
    })
  })

  it('keeps the token and recovery page when retrying profile loading still fails', async () => {
    getProfileMock.mockRejectedValue({ response: { status: 503 } })
    const { wrapper, router } = await mountLoginAt('/login?redirect=/console/dashboard&recovery=profile')

    const retryButton = wrapper.findAll('button').find((button) => button.text().includes('重试'))
    expect(retryButton, '未找到恢复重试按钮').toBeTruthy()
    await retryButton!.trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.name).toBe('login')
    expect(useAuthStore().token).toBe('recoverable-token')
    expect(wrapper.text()).toContain('会话暂时无法恢复')
    expect(warningMock).not.toHaveBeenCalled()
  })

  it('lets the guard send a recovered forced-password-reset user to account center', async () => {
    getProfileMock.mockResolvedValue(buildUser({ passwordResetRequired: true }))
    const { wrapper, router } = await mountLoginAt('/login?redirect=/console/dashboard&recovery=profile')

    const retryButton = wrapper.findAll('button').find((button) => button.text().includes('重试'))
    expect(retryButton, '未找到恢复重试按钮').toBeTruthy()
    await retryButton!.trigger('click')
    await flushPromises()

    await vi.waitFor(() => {
      expect(router.currentRoute.value.name).toBe('console-account')
    })
    expect(warningMock).toHaveBeenCalledWith('当前账号必须先修改密码')
  })

  it('lets the guard enforce role checks after recovery succeeds', async () => {
    getProfileMock.mockResolvedValue(buildUser({ role: 'user' }))
    const { wrapper, router } = await mountLoginAt('/login?redirect=/console/users&recovery=profile')

    const retryButton = wrapper.findAll('button').find((button) => button.text().includes('重试'))
    expect(retryButton, '未找到恢复重试按钮').toBeTruthy()
    await retryButton!.trigger('click')
    await flushPromises()

    await vi.waitFor(() => {
      expect(router.currentRoute.value.name).toBe('console-dashboard')
    })
    expect(warningMock).toHaveBeenCalledWith('当前账号无权访问该页面')
  })

  it('clears recovery state on retry 401 without adding a local warning toast', async () => {
    getProfileMock.mockRejectedValue({ response: { status: 401 } })
    const { wrapper, router } = await mountLoginAt('/login?redirect=/console/dashboard&recovery=profile')

    const retryButton = wrapper.findAll('button').find((button) => button.text().includes('重试'))
    expect(retryButton, '未找到恢复重试按钮').toBeTruthy()
    await retryButton!.trigger('click')
    await flushPromises()

    await vi.waitFor(() => {
      expect(router.currentRoute.value.name).toBe('login')
      expect(router.currentRoute.value.query).toEqual({ redirect: '/console/dashboard' })
    })
    expect(useAuthStore().token).toBeNull()
    expect(warningMock).not.toHaveBeenCalled()
  })
})

describe('LoginView Telegram Login Widget', () => {
  beforeEach(() => {
    window.localStorage.clear()
    getProfileMock.mockReset()
    loginMock.mockReset()
    loginWithTelegramMock.mockReset()
    warningMock.mockReset()
    errorMock.mockReset()
    successMock.mockReset()
  })

  it('hides telegram login section when disabled', async () => {
    getLoginProtectionConfigMock.mockResolvedValue({
      turnstileLoginEnabled: false,
      turnstileSiteKey: '',
      telegramLoginEnabled: false,
    })

    const { wrapper } = await mountLoginAt('/login')
    expect(wrapper.find('[data-testid="telegram-login-section"]').exists()).toBe(false)
  })

  it('mounts telegram widget when enabled and logs in on auth callback', async () => {
    getLoginProtectionConfigMock.mockResolvedValue({
      turnstileLoginEnabled: false,
      turnstileSiteKey: '',
      telegramLoginEnabled: true,
      telegramBotUsername: 'ember_demo_bot',
    })
    loginWithTelegramMock.mockResolvedValue({
      token: 'tg-jwt-token',
      user: buildUser({ id: 'u_tg', username: 'alice' }),
      isExpired: false,
    })

    const { wrapper, router } = await mountLoginAt('/login?redirect=/console/dashboard')
    const section = wrapper.find('[data-testid="telegram-login-section"]')
    expect(section.exists()).toBe(true)

    const widget = wrapper.findComponent({ name: 'TelegramLoginWidget' })
    expect(widget.exists()).toBe(true)
    expect(widget.attributes('data-bot')).toBe('ember_demo_bot')

    const payload = { id: 1001, firstName: 'Alice', authDate: 1764600000, hash: 'deadbeef' }
    widget.vm.$emit('auth', payload)
    await flushPromises()

    expect(loginWithTelegramMock).toHaveBeenCalledWith(payload)
    expect(successMock).toHaveBeenCalledWith('登录成功')
    await vi.waitFor(() => {
      expect(router.currentRoute.value.name).toBe('console-dashboard')
    })
  })

  it('shows fallback hint on widget error without blocking password login button', async () => {
    getLoginProtectionConfigMock.mockResolvedValue({
      turnstileLoginEnabled: false,
      turnstileSiteKey: '',
      telegramLoginEnabled: true,
      telegramBotUsername: 'ember_demo_bot',
    })

    const { wrapper } = await mountLoginAt('/login')
    const widget = wrapper.findComponent({ name: 'TelegramLoginWidget' })
    widget.vm.$emit('error', 'Telegram 登录组件加载失败，请使用账号密码登录')
    await flushPromises()

    expect(wrapper.text()).toContain('Telegram 登录组件加载失败，请使用账号密码登录')
    const loginButton = wrapper.findAll('button').find((btn) => btn.text().includes('登 录'))
    expect(loginButton).toBeTruthy()
    expect(loginButton!.attributes('disabled')).toBeUndefined()
  })
})
