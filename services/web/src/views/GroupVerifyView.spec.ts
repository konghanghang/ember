import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import GroupVerifyView from './GroupVerifyView.vue'

const routeState = { query: { token: 'verify-tok-1' } as Record<string, string> }
vi.mock('vue-router', () => ({
  useRoute: () => routeState
}))

const getPublicGroupVerificationMock = vi.fn()
const submitPublicGroupVerificationMock = vi.fn()
vi.mock('@/api/admin', () => ({
  getPublicGroupVerification: (...args: any[]) => getPublicGroupVerificationMock(...args),
  submitPublicGroupVerification: (...args: any[]) => submitPublicGroupVerificationMock(...args)
}))

vi.mock('@/utils/telegram-webapp', () => ({
  getTelegramWebAppInitData: () => ''
}))

vi.mock('element-plus', () => ({
  ElMessage: { success: vi.fn(), error: vi.fn(), warning: vi.fn() }
}))

describe('GroupVerifyView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    routeState.query = { token: 'verify-tok-1' }
  })

  it('loads pending verification and submits turnstile token', async () => {
    getPublicGroupVerificationMock.mockResolvedValue({
      data: {
        status: 'pending',
        displayName: 'Alice',
        expiresAt: new Date(Date.now() + 60_000).toISOString(),
        turnstileSiteKey: '0x4AAAA_test',
        requireInitData: false
      }
    })
    submitPublicGroupVerificationMock.mockResolvedValue({ data: { status: 'passed' } })

    const wrapper = mount(GroupVerifyView, {
      global: {
        stubs: {
          BrandMark: true,
          TurnstileWidget: {
            template: '<div class="stub-turnstile" />',
            emits: ['ready', 'resolved', 'error'],
            mounted() {
              this.$emit('ready')
              this.$emit('resolved', 'cf-token-ok')
            }
          },
          'el-tag': { template: '<span><slot /></span>' },
          'el-button': { template: '<button :disabled="disabled" @click="$emit(\'click\')"><slot /></button>', props: ['disabled', 'loading'] }
        }
      }
    })

    await flushPromises()
    expect(wrapper.text()).toContain('Alice')

    await wrapper.get('button').trigger('click')
    await flushPromises()

    expect(submitPublicGroupVerificationMock).toHaveBeenCalledWith('verify-tok-1', {
      turnstileToken: 'cf-token-ok'
    })
    expect(wrapper.text()).toContain('验证已通过')
  })

  it('管理员在网页验证期间封禁后，按冲突响应重查终态并关闭提交入口', async () => {
    const info = { expiresAt: new Date(Date.now() + 60_000).toISOString(), turnstileSiteKey: 'test' }
    getPublicGroupVerificationMock
      .mockResolvedValueOnce({ data: { ...info, status: 'pending' } })
      .mockResolvedValueOnce({ data: { ...info, status: 'manual_banned' } })
    submitPublicGroupVerificationMock.mockRejectedValueOnce({ response: { status: 409 } })
    const wrapper = mount(GroupVerifyView, {
      global: {
        stubs: {
          BrandMark: true,
          TurnstileWidget: { template: '<div />', mounted() { this.$emit('resolved', 'test') }, methods: { reset() {} } },
          'el-tag': { template: '<span><slot /></span>' }
        }
      }
    })
    await flushPromises()
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('管理员已封禁')
    expect(wrapper.text()).not.toContain('请重新加入')
    expect(wrapper.find('button').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows expired notice when status is not pending', async () => {
    getPublicGroupVerificationMock.mockResolvedValue({
      data: {
        status: 'expired',
        displayName: 'Bob',
        expiresAt: new Date(Date.now() - 10_000).toISOString(),
        turnstileSiteKey: '0x4AAAA_test',
        requireInitData: false
      }
    })

    const wrapper = mount(GroupVerifyView, {
      global: {
        stubs: {
          BrandMark: true,
          TurnstileWidget: true,
          'el-tag': { template: '<span><slot /></span>' },
          'el-button': true
        }
      }
    })

    await flushPromises()
    expect(wrapper.text()).toContain('该验证已超时或已结束')
  })

  it('transitions to expired notice when countdown reaches zero', async () => {
    vi.useFakeTimers()
    try {
      const now = new Date('2026-12-03T10:00:00Z')
      vi.setSystemTime(now)
      getPublicGroupVerificationMock.mockResolvedValue({
        data: {
          status: 'pending',
          displayName: 'Charlie',
          expiresAt: new Date(now.getTime() + 2_000).toISOString(),
          turnstileSiteKey: '0x4AAAA_test',
          requireInitData: false
        }
      })

      const wrapper = mount(GroupVerifyView, {
        global: {
          stubs: {
            BrandMark: true,
            TurnstileWidget: true,
            'el-tag': { template: '<span><slot /></span>' }
          }
        }
      })

      await flushPromises()
      expect(wrapper.text()).toContain('2 秒')

      await vi.advanceTimersByTimeAsync(2_000)
      await flushPromises()
      expect(wrapper.text()).toContain('该验证已超时或已结束')
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })
})
