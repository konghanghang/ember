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
import { ElMessageBox } from 'element-plus'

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

  it('未绑定时只要求 Cookie，创建成功后清空并重新读取完整摘要', async () => {
    vi.mocked(getPersonalP115Account)
      .mockRejectedValueOnce({ response: { status: 404 } })
      .mockResolvedValueOnce(personalAccount())

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).not.toContain('User-Agent')
    expect(wrapper.text()).not.toContain('客户端类型输入')
    expect(getPersonalP115Usage).toHaveBeenCalledTimes(1)
    const cookie = wrapper.get('input[placeholder="粘贴完整 Cookie"]')
    await cookie.setValue('UID=100_F1_1700000000')
    await findButton(wrapper, '绑定账号').trigger('click')
    await flushPromises()

    expect(createPersonalP115Account).toHaveBeenCalledWith('UID=100_F1_1700000000')
    expect(wrapper.find('input[placeholder="粘贴完整 Cookie"]').exists()).toBe(false)
    expect(wrapper.html()).not.toContain('UID=100_F1_1700000000')
    expect(getPersonalP115Account).toHaveBeenCalledTimes(2)
  })

  it('管理员账号模式未绑定个人账号时仍展示本人用量和转存额度', async () => {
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

  it('验证后按当前套餐上限配置目录和并发', async () => {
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
    expect(maxInput.attributes('max')).toBe('3')
    await maxInput.setValue('2')
    await findButton(wrapper, '保存播放路数').trigger('click')
    await flushPromises()
    expect(updatePersonalP115Concurrency).toHaveBeenCalledWith(2)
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
    expect(wrapper.text()).toContain('绑定账号')
  })

  it('嵌入态未绑定时不渲染外层页头卡，且保留 Cookie 安全提示', async () => {
    vi.mocked(getPersonalP115Account).mockRejectedValueOnce({ response: { status: 404 } })
    const wrapper = mountView({ embedded: true })
    await flushPromises()

    expect(wrapper.findComponent({ name: 'EmberPageHeaderCard' }).exists()).toBe(false)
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
})
