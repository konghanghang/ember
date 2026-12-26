import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import P115AccountSection from './P115AccountSection.vue'
import type { PersonalP115Account } from '@/types/api'
import {
  createPersonalP115Account,
  getPersonalP115Account,
  getPersonalP115Usage,
  replacePersonalP115Cookie,
  revokePersonalP115Account,
  setPersonalP115Enabled,
  updatePersonalP115CleanupCapacity,
  updatePersonalP115Concurrency,
  updatePersonalP115Directory,
  validatePersonalP115Account,
} from '@/api/console'
import * as seats from '@/api/p115Seats'
import { ElMessageBox } from 'element-plus'

vi.mock('@/components/account/P115QRBinding.vue', () => ({
  default: defineComponent({
    name: 'P115QRBinding',
    props: ['input', 'device', 'disabled'],
    emits: ['completed'],
    setup(_, { emit }) {
      return () => h('button', { 'data-test': 'qr-complete', onClick: () => emit('completed', 'personal-1') }, '模拟扫码')
    },
  }),
}))

const { withAccountChange, withDirectoryCreation } = vi.hoisted(() => ({
  withAccountChange: vi.fn((save: (confirmation: string) => Promise<unknown>) => save('verified')),
  withDirectoryCreation: vi.fn((_admin: boolean, _account: unknown, _path: string, save: () => Promise<unknown>) => save()),
}))
vi.mock('@/utils/p115Binding', () => ({ withAccountChange, withDirectoryCreation }))

const auth = vi.hoisted(() => ({ token: 'session', currentUserId: 'user' }))
vi.mock('@/store/auth', () => ({ useAuthStore: () => auth }))

vi.mock('@/api/p115Seats', () => ({
  getSeatHost: vi.fn(), getSeat: vi.fn(), setSeatSharing: vi.fn(), joinSeat: vi.fn(), leaveSeat: vi.fn(),
  createSeatInvite: vi.fn(), revokeSeatInvite: vi.fn(), removePassenger: vi.fn(),
}))

const emptyHost = {
  sharingVersion: 'v1', hostEnabled: true,
  businessTimezone: 'Asia/Tokyo',
  sharingEnabled: false, serviceable: false, unavailableReason: '', canEnable: false, canJoin: true,
  capacity: 0, maxConcurrentStreams: 0, availableSeats: 0, passengerCount: 0, ownerStreamLimit: 0,
  passengers: [], invites: [], occupiedStreams: null,
}
const emptySeat = { businessTimezone: 'Asia/Tokyo', isPassenger: false, serviceable: false, unavailableReason: '', hostName: '', passengerCount: 0 }

vi.mock('@/api/console', () => ({
  createPersonalP115Account: vi.fn(),
  getPersonalP115Account: vi.fn(),
  getPersonalP115Usage: vi.fn(),
  replacePersonalP115Cookie: vi.fn(),
  revokePersonalP115Account: vi.fn(),
  setPersonalP115Enabled: vi.fn(),
  updatePersonalP115CleanupCapacity: vi.fn(),
  updatePersonalP115Concurrency: vi.fn(),
  updatePersonalP115Directory: vi.fn(),
  validatePersonalP115Account: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: {
    success: vi.fn(),
    warning: vi.fn(),
  },
  ElMessageBox: {
    confirm: vi.fn(),
  },
}))

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', [slots.default?.(), slots.actions?.(), slots.titleSuffix?.()])
  },
})

const inputStub = defineComponent({
  props: {
    modelValue: { type: String, default: '' },
    placeholder: { type: String, default: '' },
    type: { type: String, default: 'text' },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () => h('input', {
      value: props.modelValue,
      type: props.type === 'textarea' ? 'text' : props.type,
      placeholder: props.placeholder,
      onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
    })
  },
})

const inputNumberStub = defineComponent({
  props: {
    modelValue: { type: Number, default: 1 },
    max: { type: Number, default: 100 },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () => h('input', {
      value: String(props.modelValue),
      type: 'number',
      max: String(props.max),
      onInput: (event: Event) => emit('update:modelValue', Number((event.target as HTMLInputElement).value)),
    })
  },
})

function personalAccount(overrides: Partial<PersonalP115Account> = {}): PersonalP115Account {
  return {
    id: 'personal-1',
    appType: 'android',
    status: 'pending',
    enabled: false,
    usageAvailable: false,
    reservedStreams: null,
    activeStreams: null,
    occupiedStreams: null,
    createdAt: '2026-09-04T00:00:00Z',
    updatedAt: '2026-09-04T00:00:00Z',
    ...overrides,
  }
}

function mountView(props: { embedded?: boolean } = {}) {
  return mount(P115AccountSection, {
    props,
    global: {
      directives: {
        loading: {
          mounted() {},
          updated() {},
        },
      },
      stubs: {
        EmberEmptyStateCard: passthroughStub,
        EmberPageHeaderCard: passthroughStub,
        'el-icon': passthroughStub,
        'el-input': inputStub,
        'el-input-number': inputNumberStub,
      },
    },
  })
}

function findButton(wrapper: ReturnType<typeof mountView>, label: string) {
  const button = wrapper.findAll('button').find(item => item.text().includes(label))
  expect(button, `未找到按钮: ${label}`).toBeTruthy()
  return button!
}

describe('P115AccountSection', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(seats.getSeatHost).mockResolvedValue(emptyHost)
    vi.mocked(seats.getSeat).mockResolvedValue(emptySeat)
    vi.mocked(createPersonalP115Account).mockResolvedValue(personalAccount())
    vi.mocked(getPersonalP115Usage).mockResolvedValue({
      p115PlaybackMode: 'personal',
      usageAvailable: true,
      userReservedStreams: 0,
      userActiveStreams: 0,
      userOccupiedStreams: 0,
      transferPending: 0,
      transferHourlyUsed: 0,
      transferHourlyLimit: 5,
      transferDailyUsed: 0,
      transferDailyLimit: 10,
    })
    vi.mocked(replacePersonalP115Cookie).mockResolvedValue(personalAccount())
    vi.mocked(validatePersonalP115Account).mockResolvedValue({ valid: true, account: personalAccount({ status: 'active' }) })
    vi.mocked(updatePersonalP115Directory).mockResolvedValue(personalAccount({ status: 'active', targetParentPath: '/Playback' }))
    vi.mocked(updatePersonalP115Concurrency).mockResolvedValue(personalAccount({ status: 'active', maxConcurrentStreams: 2 }))
    vi.mocked(setPersonalP115Enabled).mockResolvedValue(personalAccount({ status: 'active', enabled: true }))
    vi.mocked(updatePersonalP115CleanupCapacity).mockResolvedValue(personalAccount({ status: 'active' }))
    vi.mocked(revokePersonalP115Account).mockResolvedValue({ message: '115 账号已解绑' })
    vi.mocked(ElMessageBox.confirm).mockResolvedValue('confirm' as never)
  })

  it('首次默认扫码，绑定完成后重查摘要并显示待配置信息', async () => {
    vi.mocked(getPersonalP115Account)
      .mockRejectedValueOnce({ response: { status: 404 } })
      .mockResolvedValueOnce(personalAccount({ status: 'active', enableRequested: true }))
    const view = mountView()
    await flushPromises()
    expect(view.getComponent({ name: 'P115QRBinding' }).props('input')).toEqual({})
    expect(view.find('input[type="password"]').exists()).toBe(false)
    await view.get('[data-test="qr-complete"]').trigger('click')
    await flushPromises()
    expect(getPersonalP115Account).toHaveBeenCalledTimes(2)
    expect(view.text()).toContain('待配置')
    expect(view.text()).not.toContain('模拟扫码')
    expect(createPersonalP115Account).not.toHaveBeenCalled()
  })

  it('更新凭证时复用账号与设备，切换入口或关闭面板后销毁旧状态', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({ status: 'expired' }))
    const view = mountView()
    await flushPromises()
    await findButton(view, '更新凭证').trigger('click')
    const qr = view.getComponent({ name: 'P115QRBinding' })
    expect(qr.props('input')).toEqual({ accountId: 'personal-1' })
    expect(qr.props('device')).toBe('android')
    await findButton(view, '手动绑定').trigger('click')
    expect(view.find('[data-test="qr-complete"]').exists()).toBe(false)
    await view.get('input[type="password"]').setValue('placeholder')
    await findButton(view, '收起').trigger('click')
    await findButton(view, '更新凭证').trigger('click')
    expect(view.find('[data-test="qr-complete"]').exists()).toBe(true)
    await findButton(view, '手动绑定').trigger('click')
    expect(view.get<HTMLInputElement>('input[type="password"]').element.value).toBe('')
  })

  it('失效期间允许取消自动恢复，无须先验证凭证', async () => {
    vi.mocked(getPersonalP115Account)
      .mockResolvedValueOnce(personalAccount({ status: 'expired', enableRequested: true }))
      .mockResolvedValueOnce(personalAccount({ status: 'expired', enableRequested: false }))
    const view = mountView()
    await flushPromises()
    await findButton(view, '取消自动恢复').trigger('click')
    await flushPromises()
    expect(setPersonalP115Enabled).toHaveBeenCalledWith(false)
    expect(view.text()).not.toContain('取消自动恢复')
    expect(findButton(view, '启用账号').attributes('disabled')).toBeDefined()
  })

  it('未核实的目录仅保留路径，重验后允许手动启用', async () => {
    const pending = personalAccount({ status: 'active', targetParentPath: '/Playback', directoryVerified: false, configVersion: 3, maxConcurrentStreams: 2 })
    vi.mocked(getPersonalP115Account)
      .mockResolvedValueOnce(pending)
      .mockResolvedValueOnce({ ...pending, directoryVerified: true })
    const view = mountView()
    await flushPromises()
    expect(view.text()).toContain('待核实')
    expect(findButton(view, '启用账号').attributes('disabled')).toBeDefined()
    await findButton(view, '重新核实目录').trigger('click')
    await flushPromises()
    expect(withDirectoryCreation).toHaveBeenCalledWith(false, pending, '/Playback', expect.any(Function))
    expect(updatePersonalP115Directory).toHaveBeenCalledWith('/Playback', { accountId: pending.id, configVersion: 3 })
    expect(view.text()).not.toContain('待核实')
    await findButton(view, '启用账号').trigger('click')
    await flushPromises()
    expect(setPersonalP115Enabled).toHaveBeenCalledWith(true)
  })

  it('目录创建前后两次保存都带原账号版本，冲突后重读新账号的目录', async () => {
    const current = personalAccount({ status: 'active', configVersion: 3 })
    vi.mocked(getPersonalP115Account)
      .mockResolvedValueOnce(current)
      .mockResolvedValueOnce(personalAccount({ status: 'active', configVersion: 4, targetParentPath: '/Other' }))
    vi.mocked(updatePersonalP115Directory)
      .mockRejectedValueOnce({ response: { status: 400, data: { code: 'directory_not_found' } } })
      .mockRejectedValueOnce({ response: { status: 409 } })
    withDirectoryCreation.mockImplementationOnce(async (_admin, _account, _path, save) => {
      await save().catch(() => {})
      current.configVersion = 4
      return save()
    })
    const view = mountView()
    await flushPromises()
    await view.get('input[placeholder="例如：/Ember/Playback"]').setValue('/Current')
    await findButton(view, '保存目录').trigger('click')
    await flushPromises()
    const expected = ['/Current', { accountId: current.id, configVersion: 3 }]
    expect(vi.mocked(updatePersonalP115Directory).mock.calls).toEqual([expected, expected])
    expect(getPersonalP115Account).toHaveBeenCalledTimes(2)
    expect(view.get<HTMLInputElement>('input[placeholder="例如：/Ember/Playback"]').element.value).toBe('/Other')
  })

  it('手动绑定只要求 Cookie，创建成功后清空并重新读取完整摘要', async () => {
    vi.mocked(getPersonalP115Account)
      .mockRejectedValueOnce({ response: { status: 404 } })
      .mockResolvedValueOnce(personalAccount())

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).not.toContain('User-Agent')
    expect(wrapper.text()).not.toContain('客户端类型输入')
    expect(getPersonalP115Usage).toHaveBeenCalledTimes(1)
    await findButton(wrapper, '手动绑定').trigger('click')
    const cookie = wrapper.get('input[placeholder="粘贴完整 Cookie"]')
    await cookie.setValue('UID=100_F1_1700000000')
    await findButton(wrapper, '绑定账号').trigger('click')
    await flushPromises()

    expect(createPersonalP115Account).toHaveBeenCalledWith('UID=100_F1_1700000000')
    expect(wrapper.find('input[placeholder="粘贴完整 Cookie"]').exists()).toBe(false)
    expect(wrapper.html()).not.toContain('UID=100_F1_1700000000')
    expect(getPersonalP115Account).toHaveBeenCalledTimes(2)
  })

  it.each([false, true])('管理员账号模式未绑定个人账号时展示本人用量，按车主资格 %s 提示共享', async (hostEnabled) => {
    vi.mocked(seats.getSeatHost).mockResolvedValueOnce({ ...emptyHost, hostEnabled })
    vi.mocked(getPersonalP115Account).mockRejectedValueOnce({ response: { status: 404 } })
    vi.mocked(getPersonalP115Usage).mockResolvedValueOnce({
      p115PlaybackMode: 'system', usageAvailable: true,
      userReservedStreams: 0, userActiveStreams: 2, userOccupiedStreams: 2,
      transferPending: 1, transferHourlyUsed: 3, transferDailyUsed: 7,
      transferHourlyLimit: 5, transferDailyLimit: 10,
    })
    const wrapper = mountView({ embedded: true })
    await flushPromises()

    expect(wrapper.text()).toContain('绑定个人账号')
    expect(wrapper.text()).toContain('套餐默认使用管理员账号')
    expect(wrapper.text().includes('开启共享后使用个人账号')).toBe(hostEnabled)
    expect(wrapper.text()).toContain('2本人播放中')
    expect(wrapper.text()).toContain('3 / 5')
    expect(wrapper.text()).toContain('7 / 10')
    expect(wrapper.text()).toContain('转存处理中')
    expect(wrapper.text()).not.toContain('同时播放')
    expect(wrapper.text()).not.toContain('个人账号播放用量')
  })

  it('管理员账号模式未绑定且本人用量不可用时不伪造零值', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValueOnce({ response: { status: 404 } })
    vi.mocked(getPersonalP115Usage).mockResolvedValueOnce({
      p115PlaybackMode: 'system', usageAvailable: false,
      userReservedStreams: null, userActiveStreams: null, userOccupiedStreams: null,
      transferPending: null, transferHourlyUsed: null, transferDailyUsed: null,
      transferHourlyLimit: 5, transferDailyLimit: 10,
    })
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('用量不可用')
    expect(wrapper.text()).not.toContain('0 / 5')
  })

  it('待验证账号只突出下一步验证，不提前开放配置和启用', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount())
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('待验证')
    expect(findButton(wrapper, '验证 Cookie').attributes('disabled')).toBeUndefined()
    expect(wrapper.find('input[placeholder="例如：/Ember/Playback"]').exists()).toBe(false)
    expect(findButton(wrapper, '启用账号').attributes('disabled')).toBeDefined()
  })

  it('验证请求失败后仍重读后端已经持久化的错误状态', async () => {
    vi.mocked(validatePersonalP115Account).mockRejectedValueOnce(new Error('provider unavailable'))
    vi.mocked(getPersonalP115Account)
      .mockResolvedValueOnce(personalAccount())
      .mockResolvedValueOnce(personalAccount({ status: 'error', lastErrorCode: 'provider_unavailable' }))
    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, '验证 Cookie').trigger('click')
    await flushPromises()

    expect(getPersonalP115Account).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('验证异常')
  })

  it('允许保存高于本人套餐上限的账号容量', async () => {
    vi.mocked(getPersonalP115Account)
      .mockResolvedValueOnce(personalAccount({
        status: 'active',
        simultaneousStreamLimit: 3,
        p115PlaybackMode: 'personal',
        transferHourlyLimit: 5,
        transferDailyLimit: 10,
      }))
      .mockResolvedValue(personalAccount({
        status: 'active',
        targetParentPath: '/Playback',
        maxConcurrentStreams: 2,
        effectiveMaxConcurrentStreams: 2,
        simultaneousStreamLimit: 3,
      }))
    const wrapper = mountView()
    await flushPromises()

    await wrapper.get('input[placeholder="例如：/Ember/Playback"]').setValue('/Playback')
    await findButton(wrapper, '保存目录').trigger('click')
    await flushPromises()
    expect(updatePersonalP115Directory).toHaveBeenCalledWith('/Playback')

    const maxInput = wrapper.get('input[type="number"]')
    expect(maxInput.attributes('max')).toBe('100')
    await maxInput.setValue('5')
    await findButton(wrapper, '保存播放路数').trigger('click')
    await flushPromises()
    expect(updatePersonalP115Concurrency).toHaveBeenCalledWith(5)
  })

  it('套餐降低时分别展示配置值和有效值，不把较小值写回表单', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({
      status: 'active',
      targetParentPath: '/Playback',
      maxConcurrentStreams: 8,
      effectiveMaxConcurrentStreams: 3,
      simultaneousStreamLimit: 3,
    }))
    const wrapper = mountView()
    await flushPromises()

    expect(findButton(wrapper, '启用账号').attributes('disabled')).toBeUndefined()
    expect(wrapper.text()).toContain('配置 8 路')
    expect(wrapper.text()).toContain('当前有效 3 路')
    expect((wrapper.get('input[type="number"]').element as HTMLInputElement).value).toBe('8')
  })

  it('用量不可用不会显示成零，未知客户端显示未识别', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({
      appType: 'unknown',
      status: 'active',
      usageAvailable: false,
    }))
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('未识别')
    expect(wrapper.text()).toContain('用量不可用')
    expect(wrapper.text()).not.toContain('总占用 0')
  })

  it('展示本人播放归因和小时每日转存用量', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({
      status: 'active', usageAvailable: true,
      reservedStreams: 1, activeStreams: 2, occupiedStreams: 3,
      p115PlaybackMode: 'system',
      userReservedStreams: 1,
      userActiveStreams: 1,
      userOccupiedStreams: 2,
      transferPending: 1,
      transferHourlyUsed: 3,
      transferHourlyLimit: 5,
      transferDailyUsed: 4,
      transferDailyLimit: 10,
    }))
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('本人播放中')
    expect(wrapper.text()).toContain('3 / 5')
    expect(wrapper.text()).toContain('4 / 10')
    expect(getPersonalP115Usage).not.toHaveBeenCalled()
  })

  it('账号统计不可用时仍可独立读取本人用量', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount())
    const wrapper = mountView()
    await flushPromises()

    expect(getPersonalP115Usage).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('用量不可用')
    expect(wrapper.text()).toContain('0 / 5')
  })

  it('账号摘要的零用量是有效统计，不触发重复读取', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({
      usageAvailable: true, transferPending: 0,
      transferHourlyUsed: 0, transferHourlyLimit: 5,
      transferDailyUsed: 0, transferDailyLimit: 10,
    }))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('0 / 5')
    expect(wrapper.text()).toContain('0 / 10')
    expect(getPersonalP115Usage).not.toHaveBeenCalled()
  })

  it('独立用量明确不可用时保留空值展示', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount())
    vi.mocked(getPersonalP115Usage).mockResolvedValue({
      p115PlaybackMode: 'personal', usageAvailable: false,
      userReservedStreams: null, userActiveStreams: null, userOccupiedStreams: null,
      transferPending: null, transferHourlyUsed: null, transferDailyUsed: null,
      transferHourlyLimit: 5, transferDailyLimit: 10,
    })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('用量不可用')
    expect(wrapper.text()).not.toContain('0 / 5')
    expect(wrapper.text()).not.toContain('0 / 10')
  })

  it('刷新后用量读取失败会清除旧统计，不显示为零', async () => {
    vi.mocked(getPersonalP115Account)
      .mockResolvedValueOnce(personalAccount({
        status: 'active', usageAvailable: true,
        transferHourlyUsed: 3, transferHourlyLimit: 5,
        transferDailyUsed: 4, transferDailyLimit: 10,
      }))
      .mockResolvedValue(personalAccount({ status: 'active' }))
    vi.mocked(getPersonalP115Usage).mockRejectedValue(new Error('unavailable'))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('3 / 5')

    await findButton(wrapper, '验证 Cookie').trigger('click')
    await flushPromises()
    expect(getPersonalP115Usage).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).not.toContain('3 / 5')
    expect(wrapper.text()).not.toContain('0 / 5')
  })

  it('账号查询失败仍查询独立用量，保留页面错误状态', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValue(new Error('unavailable'))
    const wrapper = mountView()
    await flushPromises()
    expect(getPersonalP115Usage).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('重新加载')
  })

  it('解绑需要确认，成功后回到未绑定状态', async () => {
    vi.mocked(getPersonalP115Account)
      .mockResolvedValueOnce(personalAccount({ status: 'active' }))
      .mockRejectedValueOnce({ response: { status: 404 } })
    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, '解绑账号').trigger('click')
    await flushPromises()

    expect(ElMessageBox.confirm).toHaveBeenCalled()
    expect(revokePersonalP115Account).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('扫码绑定')
  })

  it('嵌入态未绑定时不渲染外层页头卡，且保留 Cookie 安全提示', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValueOnce({ response: { status: 404 } })
    const wrapper = mountView({ embedded: true })
    await flushPromises()

    expect(wrapper.findComponent({ name: 'EmberPageHeaderCard' }).exists()).toBe(false)
    await findButton(wrapper, '手动绑定').trigger('click')
    expect(wrapper.text()).toContain('Cookie 只在提交时写入，保存后不会回显。')
  })

  it('嵌入态已绑定时不渲染外层页头卡，并在账号状态卡片内保留状态徽章', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValueOnce(personalAccount({ status: 'active', enabled: true }))
    const wrapper = mountView({ embedded: true })
    await flushPromises()

    expect(wrapper.findComponent({ name: 'EmberPageHeaderCard' }).exists()).toBe(false)
    expect(wrapper.text()).toContain('有效')
    expect(wrapper.text()).toContain('已启用')
  })

  it.each([
    [{ cleanupCapacityGb: 500, transferUsageBytes: 150 * 1024 ** 3 }, '转存占用 150.00 GB / 上限 500 GB'],
    [{ transferUsageBytes: 0 }, '转存占用 0 B / 上限 不清理'],
    [{ cleanupCapacityGb: 300 }, '转存占用 - / 上限 300 GB'],
  ])('展示转存占用与上限 %#', async (overrides, expected) => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({ status: 'active', ...overrides }))
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-test="cleanup-capacity"]').text()).toContain(expected)
    expect(wrapper.text()).not.toContain('上次清理')
  })

  it('有清理记录时展示上次清理时间与删除数量', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({
      status: 'active',
      lastCleanupAt: '2026-12-09T04:00:00+08:00',
      lastCleanupDeletedCount: 4,
    }))
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-test="cleanup-capacity"]').text()).toMatch(/上次清理 .+ · 删除 4 个文件/)
  })

  it('容量上限保存时透传数值，留空提交 null', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({ status: 'active', cleanupCapacityGb: 500 }))
    const wrapper = mountView()
    await flushPromises()

    const input = wrapper.get('input[placeholder="例如：500"]')
    expect((input.element as HTMLInputElement).value).toBe('500')
    await input.setValue('1200')
    await findButton(wrapper, '保存容量上限').trigger('click')
    await flushPromises()
    expect(updatePersonalP115CleanupCapacity).toHaveBeenLastCalledWith(1200)
    expect(getPersonalP115Account).toHaveBeenCalledTimes(2)

    await wrapper.get('input[placeholder="例如：500"]').setValue('')
    await findButton(wrapper, '保存容量上限').trigger('click')
    await flushPromises()
    expect(updatePersonalP115CleanupCapacity).toHaveBeenLastCalledWith(null)
  })

  it.each(['150', '300.5'])('容量上限为 %s 时行内提示且不发请求', async (raw) => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({ status: 'active' }))
    const wrapper = mountView()
    await flushPromises()

    await wrapper.get('input[placeholder="例如：500"]').setValue(raw)
    await findButton(wrapper, '保存容量上限').trigger('click')
    await flushPromises()

    expect(updatePersonalP115CleanupCapacity).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="cleanup-capacity-error"]').text()).toBe('容量上限必须留空或不小于 200GB')
  })

  it('共享期间阻止降到在车人数以下和清空清理容量，容量不足仍能逐步调高', async () => {
    const account = personalAccount({ enabled: true, status: 'active', maxConcurrentStreams: 5, cleanupCapacityGb: 500 })
    vi.mocked(getPersonalP115Account).mockResolvedValue(account)
    const host = { ...emptyHost, sharingEnabled: true, canJoin: false, maxConcurrentStreams: 5, passengerCount: 4 }
    vi.mocked(seats.getSeatHost).mockResolvedValue(host)
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('input[type="number"]').setValue('4')
    expect(findButton(wrapper, '保存播放路数').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('至少需要 5 路')
    await wrapper.get('input[placeholder="例如：500"]').setValue('')
    await findButton(wrapper, '保存容量上限').trigger('click')
    expect(updatePersonalP115CleanupCapacity).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('不能清空容量上限')
    vi.mocked(getPersonalP115Account).mockResolvedValue({ ...account, maxConcurrentStreams: 2 })
    vi.mocked(seats.getSeatHost).mockResolvedValue({ ...host, maxConcurrentStreams: 2 })
    await findButton(wrapper, '刷新车队').trigger('click')
    await flushPromises()
    await wrapper.get('input[type="number"]').setValue('3')
    await findButton(wrapper, '保存播放路数').trigger('click')
    await flushPromises()
    expect(updatePersonalP115Concurrency).toHaveBeenCalledWith(3)
  })

  it('取消手动换号保留原账号，再次切回扫码时清除输入', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({ providerUserId: '****2345', status: 'active', enabled: true }))
    withAccountChange.mockRejectedValueOnce('cancel')
    const view = mountView()
    await flushPromises()
    await findButton(view, '更新凭证').trigger('click')
    await findButton(view, '手动绑定').trigger('click')
    await view.get('input[type="password"]').setValue('test-placeholder')
    await findButton(view, '确认替换').trigger('click')
    await flushPromises()
    expect(getPersonalP115Account).toHaveBeenCalledOnce()
    expect(view.text()).toContain('****2345')
    expect(view.text()).toContain('已启用')
    await findButton(view, '扫码绑定').trigger('click')
    await findButton(view, '手动绑定').trigger('click')
    expect(view.get<HTMLInputElement>('input[type="password"]').element.value).toBe('')
  })

  it('手动换号须经确认，成功后重读并发和车队限制', async () => {
    const old = personalAccount({ status: 'active', maxConcurrentStreams: 5, enabled: true })
    vi.mocked(getPersonalP115Account).mockResolvedValueOnce(old).mockResolvedValue({ ...old, providerUserId: '****2345' })
    vi.mocked(seats.getSeatHost).mockResolvedValue({ ...emptyHost, sharingEnabled: true, passengerCount: 4, maxConcurrentStreams: 5 })
    const view = mountView()
    await flushPromises()
    await findButton(view, '更新凭证').trigger('click')
    await findButton(view, '手动绑定').trigger('click')
    await view.get('input[placeholder="粘贴新的完整 Cookie"]').setValue('test-placeholder')
    await findButton(view, '确认替换').trigger('click')
    await flushPromises()
    expect(withAccountChange).toHaveBeenCalledOnce()
    expect(replacePersonalP115Cookie).toHaveBeenCalledWith('test-placeholder', 'verified')
    expect(view.text()).toContain('****2345')
    expect(view.find('input[type="password"]').exists()).toBe(false)
    await view.get('input[type="number"]').setValue('2')
    await findButton(view, '保存播放路数').trigger('click')
    expect(updatePersonalP115Concurrency).not.toHaveBeenCalled()
  })

  it('车队接口单侧失败不将身份推断为未入队，不允许写账号', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValue({ response: { status: 404 } })
    vi.mocked(seats.getSeat).mockRejectedValueOnce(new Error('offline'))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('车队信息暂不可用')
    expect(wrapper.text()).not.toContain('绑定个人账号')
    expect(wrapper.text()).not.toContain('开启共享')
  })

  it('创建邀请成功后即使刷新失败，也能复制本次邀请码', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount())
    vi.mocked(seats.getSeatHost).mockResolvedValueOnce({ ...emptyHost, sharingEnabled: true, serviceable: true, availableSeats: 1 })
      .mockRejectedValueOnce(new Error('offline'))
    vi.mocked(seats.createSeatInvite).mockResolvedValueOnce({ id: 'invite', inviteCode: 'EXAMPLE', expiresAt: '2026-12-26T00:00:00Z', businessTimezone: 'Asia/Tokyo' })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '生成邀请码').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('EXAMPLE')
    expect(wrapper.text()).toContain('车队信息暂不可用')
  })

  it.each(['unmount', 'switch'])('关闭车队等待确认时发生 %s 则不提交', async (event) => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount())
    vi.mocked(seats.getSeatHost).mockResolvedValueOnce({ ...emptyHost, sharingEnabled: true })
    const wrapper = mountView()
    await flushPromises()
    vi.mocked(ElMessageBox.confirm).mockImplementationOnce(async () => {
      if (event === 'unmount') wrapper.unmount()
      else auth.token = 'other'
      return 'confirm' as never
    })
    await findButton(wrapper, '关闭共享').trigger('click')
    await flushPromises()
    auth.token = 'session'
    expect(seats.setSeatSharing).not.toHaveBeenCalled()
  })

  it('旧车位退出遇到冲突重新读取，不能再次对新成员关系操作', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValue({ response: { status: 404 } })
    vi.mocked(seats.getSeat).mockResolvedValueOnce({ ...emptySeat, isPassenger: true, seatId: 'old', seatNumber: 'old' })
    vi.mocked(seats.leaveSeat).mockRejectedValueOnce({ response: { status: 409 } })
    const view = mountView()
    await flushPromises()
    await findButton(view, '退出车队').trigger('click')
    await flushPromises()
    expect(seats.leaveSeat).toHaveBeenCalledWith('old')
    expect(view.text()).not.toContain('退出车队')
  })

  it('大量未用邀请按页显示，最后一个仍可核对与撤销', async () => {
    const invites = Array.from({ length: 11 }, (_, id) => ({ id: 'invite-' + id, expiresAt: '2026-12-26T00:00:00Z' }))
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount())
    vi.mocked(seats.getSeatHost).mockResolvedValue({ ...emptyHost, sharingEnabled: true, invites })
    const view = mountView()
    await flushPromises()
    expect(view.findAll('button[aria-label^="撤销邀请"]')).toHaveLength(10)
    await findButton(view, '下一页').trigger('click')
    await findButton(view, '撤销').trigger('click')
    await flushPromises()
    expect(seats.revokeSeatInvite).toHaveBeenCalledWith('invite-10')
  })

  it('上车后代替原套餐来源，隐藏个人配置，展示本人用量，退出后恢复绑定入口', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValue({ response: { status: 404 } })
    vi.mocked(seats.getSeat).mockResolvedValueOnce(emptySeat).mockResolvedValueOnce({
      ...emptySeat, isPassenger: true, hostName: 'a***z', joinedAt: '2026-12-26T00:10:00Z', seatId: 'full-1xy234', seatNumber: '1xy234', serviceable: true, passengerCount: 1,
    }).mockResolvedValueOnce(emptySeat)
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('input[placeholder="输入车位邀请码"]').setValue(' example ')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(seats.joinSeat).toHaveBeenCalledWith('example')
    expect(wrapper.text()).toContain('a***z')
    expect(wrapper.text()).toContain('1xy234')
    expect(wrapper.text()).toContain('09:10')
    expect(wrapper.text()).toContain('本人播放中')
    expect(wrapper.text()).not.toContain('绑定个人账号')
    expect(wrapper.find('[data-test="qr-complete"]').exists()).toBe(false)
    expect(wrapper.html()).not.toContain('example')
    await findButton(wrapper, '退出车队').trigger('click')
    await flushPromises()
    expect(seats.leaveSeat).toHaveBeenCalledWith('full-1xy234')
    expect(wrapper.text()).toContain('绑定个人账号')
  })

  it('分组不允许成为车主时隐藏开通入口，仍能绑定账号和加入车队', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValue({ response: { status: 404 } })
    vi.mocked(seats.getSeatHost).mockResolvedValue({ ...emptyHost, hostEnabled: false })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).not.toContain('开启共享')
    expect(wrapper.text()).toContain('绑定个人账号')
    await wrapper.get('input[placeholder="输入车位邀请码"]').setValue('SAMPLE')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(seats.joinSeat).toHaveBeenCalledWith('SAMPLE')
    wrapper.unmount()
  })

  it('车主资格关闭时保留车队管理并展示暂停原因，不能继续发码', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({ enabled: true, status: 'active' }))
    vi.mocked(seats.getSeatHost).mockResolvedValue({
      ...emptyHost, hostEnabled: false, sharingEnabled: true, canJoin: false,
      unavailableReason: '当前套餐分组不允许成为车主',
    })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('当前套餐分组不允许成为车主')
    expect(findButton(wrapper, '生成邀请码').attributes('disabled')).toBeDefined()
    await findButton(wrapper, '关闭共享').trigger('click')
    await flushPromises()
    expect(seats.setSeatSharing).toHaveBeenCalledWith(false, 'v1')
    wrapper.unmount()
  })

  it('解绑后车主仍能管理车队，不能新增邀请或加入他人车队', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValue({ response: { status: 404 } })
    vi.mocked(seats.getSeatHost).mockResolvedValue({
      ...emptyHost, sharingEnabled: true, canJoin: false, unavailableReason: '账号未绑定', passengerCount: 2,
      passengers: ['seat-a12345', 'seat-b12345'].map(seatId => ({
        seatId, username: 'b***e', serviceable: false, unavailableReason: '暂停', joinedAt: '2026-12-25T00:00:00Z', canEnd: true,
      })),
    })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('账号未绑定')
    expect(wrapper.text()).not.toContain('加入车队')
    expect(findButton(wrapper, '生成邀请码').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('a12345')
    expect(wrapper.text()).toContain('b12345')
    expect(wrapper.text()).toContain('09:00')
    await wrapper.get('button[aria-label*="b12345"]').trigger('click')
    await flushPromises()
    expect(vi.mocked(ElMessageBox.confirm).mock.calls[0][0]).toContain('b12345')
    expect(seats.removePassenger).toHaveBeenCalledWith('seat-b12345')
    await findButton(wrapper, '关闭共享').trigger('click')
    await flushPromises()
    expect(seats.setSeatSharing).toHaveBeenCalledWith(false, 'v1')
  })

  it('启用共享需确认风险，邀请码仅生成时显示，撤销后销毁', async () => {
    vi.mocked(getPersonalP115Account).mockResolvedValue(personalAccount({ enabled: true, status: 'active', maxConcurrentStreams: 3 }))
    const invite = { id: 'inv-abc123', expiresAt: '2026-12-27T00:00:00Z' }
    const host = { ...emptyHost, sharingEnabled: true, canJoin: false, serviceable: true, availableSeats: 2, capacity: 2, maxConcurrentStreams: 3 }
    vi.mocked(seats.getSeatHost).mockResolvedValueOnce({ ...emptyHost, canEnable: true }).mockResolvedValueOnce(host)
      .mockResolvedValueOnce({ ...host, invites: [{ ...invite, id: 'inv-abc124' }, invite] }).mockResolvedValue(host)
    vi.mocked(seats.createSeatInvite).mockResolvedValue({ ...invite, inviteCode: 'SAMPLE', businessTimezone: 'Asia/Tokyo' })
    const wrapper = mountView()
    await flushPromises()
    vi.mocked(ElMessageBox.confirm).mockRejectedValueOnce('cancel')
    await findButton(wrapper, '开启共享').trigger('click')
    await flushPromises()
    expect(seats.setSeatSharing).not.toHaveBeenCalled()
    await findButton(wrapper, '开启共享').trigger('click')
    await flushPromises()
    expect(seats.setSeatSharing).toHaveBeenCalledWith(true)
    await findButton(wrapper, '生成邀请码').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('SAMPLE')
    expect(wrapper.text().match(/abc123/g)).toHaveLength(2)
    expect(wrapper.text()).toContain('abc124')
    expect(wrapper.text()).toContain('09:00')
    await wrapper.get('button[aria-label*="abc123"]').trigger('click')
    await flushPromises()
    expect(vi.mocked(ElMessageBox.confirm).mock.calls.at(-1)?.[0]).toContain('abc123')
    expect(seats.revokeSeatInvite).toHaveBeenCalledWith('inv-abc123')
    expect(wrapper.text()).not.toContain('SAMPLE')
  })
})
