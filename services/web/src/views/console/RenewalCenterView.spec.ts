import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import RenewalCenterView from './RenewalCenterView.vue'

const mocks = vi.hoisted(() => ({
  createCheckout: vi.fn(),
  getActivePlans: vi.fn(),
  getMyPayments: vi.fn(),
  getRedemptions: vi.fn(),
  openExternalLink: vi.fn(),
}))

vi.mock('vue-router', () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ replace: vi.fn() }),
}))

vi.mock('element-plus', () => ({
  ElMessage: { success: vi.fn(), warning: vi.fn(), error: vi.fn() },
}))

vi.mock('@/api/console', () => ({
  createCheckout: mocks.createCheckout,
  getActivePlans: mocks.getActivePlans,
  getMyPayments: mocks.getMyPayments,
}))

vi.mock('@/api/user', () => ({
  getRedemptions: mocks.getRedemptions,
  redeemCode: vi.fn(),
}))

vi.mock('@/utils/telegram-webapp', () => ({
  openExternalLink: mocks.openExternalLink,
}))

const plan = {
  id: 'plan_1',
  name: '月付',
  price: 1000,
  currency: 'usd',
  days: 30,
  validityType: 'duration',
  planGroup: 'VIP',
  purchasable: true,
}

const mountView = async () => {
  const wrapper = mount(RenewalCenterView, {
    global: {
      directives: { loading: {} },
      stubs: {
        EmberPageHeaderCard: { template: '<div><slot name="actions" /><slot /></div>' },
        EmberSegmentTabs: true,
        EmberEmptyStateCard: true,
        EmberTableCard: true,
        'el-icon': true,
      },
    },
  })
  await flushPromises()
  return wrapper
}

const buyButton = (wrapper: Awaited<ReturnType<typeof mountView>>) =>
  wrapper.findAll('button').find((item) => /立即购买|跳转中/.test(item.text()))!

describe('RenewalCenterView 购买按钮状态', () => {
  beforeEach(() => {
    Object.values(mocks).forEach((mock) => mock.mockReset())
    mocks.getActivePlans.mockResolvedValue({ data: [plan] })
    mocks.getMyPayments.mockResolvedValue({ data: [], total: 0 })
    mocks.getRedemptions.mockResolvedValue({ data: [], total: 0 })
    mocks.createCheckout.mockResolvedValue({ url: 'https://checkout.stripe.com/c/pay/cs_test_1' })
  })

  it('支付页在当前页面之外打开时立即恢复购买按钮', async () => {
    mocks.openExternalLink.mockReturnValue(false)
    const wrapper = await mountView()

    await buyButton(wrapper).trigger('click')
    await flushPromises()

    expect(mocks.openExternalLink).toHaveBeenCalledWith('https://checkout.stripe.com/c/pay/cs_test_1')
    expect(buyButton(wrapper).text()).toContain('立即购买')
    expect(buyButton(wrapper).attributes('disabled')).toBeUndefined()
  })

  it('当前页面跳转离开时保持跳转中，从后退缓存恢复后可再次购买', async () => {
    mocks.openExternalLink.mockReturnValue(true)
    const wrapper = await mountView()

    await buyButton(wrapper).trigger('click')
    await flushPromises()
    expect(buyButton(wrapper).text()).toContain('跳转中')
    expect(buyButton(wrapper).attributes('disabled')).toBeDefined()

    const restored = new Event('pageshow')
    Object.defineProperty(restored, 'persisted', { value: true })
    window.dispatchEvent(restored)
    await flushPromises()

    expect(buyButton(wrapper).text()).toContain('立即购买')
    expect(buyButton(wrapper).attributes('disabled')).toBeUndefined()
  })
})
