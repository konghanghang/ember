import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ElMessage } from 'element-plus'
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

const initData = vi.fn(() => '')
vi.mock('@/utils/telegram-webapp', () => ({
  getTelegramWebAppInitData: () => initData()
}))

vi.mock('element-plus', () => ({
  ElMessage: { success: vi.fn(), error: vi.fn(), warning: vi.fn() }
}))

describe('GroupVerifyView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    initData.mockReturnValue('')
    routeState.query = { token: 'verify-tok-1' }
  })

  // 模拟已完成 Turnstile 的申请页，所有身份和状态均由当前用例提供。
  const openApplication = async (status: string, requireInitData = false) => {
    getPublicGroupVerificationMock.mockResolvedValueOnce({ data: {
      source: 'join_request', status, requireInitData, displayName: 'Alice',
      expiresAt: new Date(Date.now() + 60_000).toISOString(), turnstileSiteKey: 'test'
    } })
    const wrapper = mount(GroupVerifyView, {
      global: {
        stubs: {
          BrandMark: true,
          TurnstileWidget: { template: '<div />', mounted() { this.$emit('resolved', 'test') } },
          'el-tag': { template: '<span><slot /></span>' }
        }
      }
    })
    await flushPromises()
    return wrapper
  }

  it('Mini App 申请须附带 Telegram 身份，已批准仍需等待实际入群', async () => {
    const outside = await openApplication('join_pending', true)
    expect(outside.text()).toContain('Telegram Bot 私聊')
    expect(outside.find('button').exists()).toBe(false)
    outside.unmount()
    initData.mockReturnValue('mock-init-data')
    submitPublicGroupVerificationMock.mockResolvedValueOnce({ data: { status: 'join_approved' } })
    const wrapper = await openApplication('join_pending', true)
    expect(wrapper.text()).toContain('申请人')
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(submitPublicGroupVerificationMock).toHaveBeenCalledWith('verify-tok-1', {
      turnstileToken: 'test', initData: 'mock-init-data'
    })
    expect(wrapper.text()).toContain('已批准')
    expect(wrapper.text()).not.toMatch(/已入群|已解除/)
    expect(ElMessage.success).not.toHaveBeenCalledWith('验证通过，已解除群内禁言')
    expect(wrapper.find('button').exists()).toBe(false)
    wrapper.unmount()
  })

  it.each([
    [403, 'join_paused', '暂停'],
    [409, 'join_superseded', '最新'],
    [410, 'expired', '已超时'],
    [502, 'join_review', '待核对']
  ] as const)('申请提交遇到 %s 后重查终态，不再允许旧页面提交', async (code, status, expected) => {
    const wrapper = await openApplication('join_pending')
    getPublicGroupVerificationMock.mockResolvedValueOnce({ data: { source: 'join_request', status } })
    submitPublicGroupVerificationMock.mockRejectedValueOnce({ response: { status: code } })
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(getPublicGroupVerificationMock).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain(expected)
    expect(wrapper.find('button').exists()).toBe(false)
    wrapper.unmount()
  })

  it.each([false, true])('消息回写前进入可刷新，提交时遵守 Mini App 要求 %s', async (requireInitData) => {
    const wrapper = await openApplication('join_delivering', requireInitData)
    expect(wrapper.text()).toContain('发送中')
    expect(wrapper.get('button').text()).toBe('刷新状态')
    getPublicGroupVerificationMock.mockResolvedValueOnce({ data: {
      source: 'join_request', status: 'join_pending', requireInitData,
      expiresAt: new Date(Date.now() + 60_000).toISOString(), turnstileSiteKey: 'test'
    } })
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(wrapper.find('button').exists()).toBe(!requireInitData)
    expect(wrapper.text()).toContain(requireInitData ? 'Telegram Bot 私聊' : '确认通过验证')
    expect(submitPublicGroupVerificationMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('普通网页验证后提示在私聊确认，到期后不再显示确认入口', async () => {
    vi.useFakeTimers()
    try {
      const wrapper = await openApplication('join_pending')
      submitPublicGroupVerificationMock.mockResolvedValueOnce({ data: { status: 'join_confirm' } })
      await wrapper.get('button').trigger('click')
      await flushPromises()
      expect(submitPublicGroupVerificationMock).toHaveBeenCalledWith('verify-tok-1', { turnstileToken: 'test' })
      expect(wrapper.text()).toContain('请返回 Telegram Bot 私聊，点击「确认入群」')
      expect(wrapper.text()).not.toMatch(/已批准|已解除|已入群/)
      expect(wrapper.find('button').exists()).toBe(false)
      await vi.advanceTimersByTimeAsync(60_000)
      expect(wrapper.text()).toContain('已超时')
      expect(wrapper.text()).not.toContain('确认入群')
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it.each([
    ['expired', '已超时'],
    ['join_joined', '已入群'], ['join_declined', '已拒绝'], ['join_review', '管理员'],
    ['join_paused', '暂停'], ['join_left', '已退群'], ['join_approving', '审批中'],
    ['join_declining', '拒绝中']
  ])('申请状态 %s 不开放人机验证', async (status, hint) => {
    const wrapper = await openApplication(status)
    expect(wrapper.text()).toContain(hint)
    expect(wrapper.text()).not.toMatch(/解除|请重新加入群组/)
    expect(wrapper.find('button').exists()).toBe(false)
    wrapper.unmount()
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

  it('直接入群解禁失败时重置验证码，不进入申请待核对流程', async () => {
    const reset = vi.fn()
    getPublicGroupVerificationMock.mockResolvedValueOnce({ data: {
      source: 'direct', status: 'pending', turnstileSiteKey: 'test',
      expiresAt: new Date(Date.now() + 60_000).toISOString()
    } })
    submitPublicGroupVerificationMock.mockRejectedValueOnce({ response: { status: 502, data: { error: '解禁失败' } } })
    const wrapper = mount(GroupVerifyView, {
      global: { stubs: {
        BrandMark: true,
        TurnstileWidget: { template: '<div />', mounted() { this.$emit('resolved', 'test') }, methods: { reset } },
        'el-tag': { template: '<span><slot /></span>' }
      } }
    })
    await flushPromises()
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(getPublicGroupVerificationMock).toHaveBeenCalledTimes(1)
    expect(ElMessage.error).toHaveBeenCalledWith('解禁失败')
    expect(reset).toHaveBeenCalledOnce()
    expect(wrapper.get('button').attributes('disabled')).toBeDefined()
    wrapper.unmount()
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
