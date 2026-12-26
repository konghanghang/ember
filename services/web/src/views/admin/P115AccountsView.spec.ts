import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import P115AccountsView from './P115AccountsView.vue'
import type { P115Account } from '@/types/api'
import {
  createP115Account,
  getP115Accounts,
  replaceP115AccountCookie,
  setP115AccountEnabled,
  updateP115AccountCleanupCapacity,
  updateP115AccountPlaybackConfig,
  updateP115AccountSourceLocation,
  validateP115Account,
} from '@/api/admin'
import { ElMessage, ElMessageBox } from 'element-plus'

vi.mock('@/api/admin', () => ({
  createP115Account: vi.fn(),
  getP115Accounts: vi.fn(),
  replaceP115AccountCookie: vi.fn(),
  setP115AccountEnabled: vi.fn(),
  updateP115AccountCleanupCapacity: vi.fn(),
  updateP115AccountPlaybackConfig: vi.fn(),
  updateP115AccountSourceLocation: vi.fn(),
  validateP115Account: vi.fn(),
}))

const binding = vi.hoisted(() => ({
  withAccountChange: vi.fn((save: (confirmation: string) => Promise<unknown>) => save('test-confirmation')),
  withDirectoryCreation: vi.fn((_admin: boolean, _account: unknown, _path: string, save: () => Promise<unknown>) => save()),
}))
vi.mock('@/utils/p115Binding', () => binding)

const qrStub = defineComponent({
  props: { admin: Boolean, input: Object, device: String, disabled: Boolean },
  emits: ['completed'],
  template: '<div data-test="binding-qr" />',
})

const routeState = vi.hoisted(() => ({ query: {} as Record<string, string> }))
const routerReplace = vi.hoisted(() => vi.fn())

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
  useRouter: () => ({ replace: routerReplace }),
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

const segmentTabsStub = defineComponent({
  props: {
    modelValue: { type: String, default: '' },
    tabs: { type: Array as () => Array<{ key: string; label: string }>, default: () => [] },
  },
  emits: ['change'],
  setup(props, { emit }) {
    return () => h('div', { 'data-test': 'segment-tabs', 'data-active': props.modelValue }, props.tabs.map(tab => h('button', {
      type: 'button',
      'data-tab': tab.key,
      onClick: () => emit('change', tab.key),
    }, tab.label)))
  },
})

const transferPanelStub = defineComponent({
  props: {
    accounts: { type: Array, default: () => [] },
  },
  setup(props) {
    return () => h('section', { 'data-test': 'transfer-panel', 'data-count': String(props.accounts.length) })
  },
})

const formDialogStub = defineComponent({
  props: {
    modelValue: { type: Boolean, default: false },
    title: { type: String, default: '' },
  },
  emits: ['update:modelValue'],
  setup(props, { slots }) {
    return () => props.modelValue
      ? h('section', { 'data-test': 'form-dialog', 'data-title': props.title }, [
          slots.default?.(),
          slots.footer?.(),
        ])
      : null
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

const selectStub = defineComponent({
  props: {
    modelValue: { type: String, default: '' },
  },
  emits: ['update:modelValue'],
  setup(props, { emit, slots }) {
    return () => h('select', {
      value: props.modelValue,
      onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
    }, slots.default?.())
  },
})

const optionStub = defineComponent({
  props: {
    label: { type: String, default: '' },
    value: { type: String, default: '' },
  },
  setup(props) {
    return () => h('option', { value: props.value }, props.label)
  },
})

const inputNumberStub = defineComponent({
  props: {
    modelValue: { type: Number, default: 1 },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () => h('input', {
      value: String(props.modelValue),
      type: 'number',
      onInput: (event: Event) => emit('update:modelValue', Number((event.target as HTMLInputElement).value)),
    })
  },
})

function account(overrides: Partial<P115Account> = {}): P115Account {
  return {
    id: 'p115_source',
    role: 'source',
    alias: '源账号',
    authMode: 'legacy_cookie',
    appType: 'web',
    userAgent: 'Ember Test',
    embyPathPrefix: '/mnt/cloudNAS/115lifetime',
    sourceRootId: '0',
    status: 'pending',
    enabled: false,
    createdAt: '2026-08-18T00:00:00Z',
    updatedAt: '2026-08-18T00:00:00Z',
    ...overrides,
  }
}

function mountView() {
  return mount(P115AccountsView, {
    global: {
      directives: {
        loading: {
          mounted() {},
          updated() {},
        },
      },
      stubs: {
        P115QRBinding: qrStub,
        EmberPageHeaderCard: passthroughStub,
        EmberEmptyStateCard: passthroughStub,
        EmberFormDialog: formDialogStub,
        EmberSegmentTabs: segmentTabsStub,
        P115TransferTasksPanel: transferPanelStub,
        'el-icon': passthroughStub,
        'el-input': inputStub,
        'el-input-number': inputNumberStub,
        'el-select': selectStub,
        'el-option': optionStub,
      },
    },
  })
}

function findButton(wrapper: ReturnType<typeof mountView>, label: string) {
  const button = wrapper.findAll('button').find(item => item.text().includes(label))
  expect(button, `未找到按钮: ${label}`).toBeTruthy()
  return button!
}

describe('P115AccountsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    binding.withAccountChange.mockReset()
    routeState.query = {}
    vi.mocked(getP115Accounts).mockReset().mockResolvedValue({ data: [account()] })
    vi.mocked(createP115Account).mockResolvedValue(account({ id: 'created' }))
    vi.mocked(validateP115Account).mockResolvedValue({
      valid: true,
      account: account({ status: 'active', providerUserId: '100' }),
    })
    vi.mocked(setP115AccountEnabled).mockResolvedValue(account({ status: 'active', enabled: true }))
    vi.mocked(replaceP115AccountCookie).mockResolvedValue(account())
    vi.mocked(updateP115AccountPlaybackConfig).mockResolvedValue(account({ role: 'playback' }))
    vi.mocked(updateP115AccountSourceLocation).mockResolvedValue(account())
    vi.mocked(updateP115AccountCleanupCapacity).mockResolvedValue(account({ role: 'playback' }))
  })

  it('展示安全账号摘要，pending 账号不能直接启用', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('源账号')
    expect(wrapper.text()).toContain('待验证')
    expect(wrapper.text()).not.toContain('cookie')

    const enableButton = findButton(wrapper, '启用')
    expect(enableButton.attributes('disabled')).toBeDefined()
  })

  it('新建默认扫码，角色切换仅提交对应基础配置，手动切回后清空 Cookie', async () => {
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '添加账号').trigger('click')
    const dialog = wrapper.get('[data-test="form-dialog"]')
    const qr = wrapper.getComponent(qrStub)
    expect(qr.props('admin')).toBe(true)
    expect(qr.props('disabled')).toBe(true)
    expect(dialog.find('input[type=password]').exists()).toBe(false)
    await dialog.get('input[placeholder="例如：源账号"]').setValue(' 源账号 ')
    await dialog.get('input[placeholder="请输入固定的 User-Agent"]').setValue('Ember Test')
    expect(qr.props('disabled')).toBe(false)
    await dialog.get('input[placeholder="例如：0"]').setValue('0')
    expect(qr.props('disabled')).toBe(true)
    await dialog.get('input[placeholder="例如：/mnt/cloudNAS/115lifetime"]').setValue('/mnt')
    expect(qr.props('input')).toEqual({ role: 'source', alias: '源账号', userAgent: 'Ember Test', embyPathPrefix: '/mnt', sourceRootId: '0' })
    await dialog.get('select').setValue('playback')
    expect(qr.props('input')).toEqual({ role: 'playback', alias: '源账号', userAgent: 'Ember Test' })
    await findButton(wrapper, '手动绑定').trigger('click')
    expect(wrapper.findComponent(qrStub).exists()).toBe(false)
    await dialog.get('input[type=password]').setValue('temporary')
    await findButton(wrapper, '扫码绑定').trigger('click')
    await findButton(wrapper, '手动绑定').trigger('click')
    expect(dialog.get<HTMLInputElement>('input[type=password]').element.value).toBe('')
    expect(createP115Account).not.toHaveBeenCalled()
  })

  it('更新扫码绑定传账号 ID 与用途角色，沿用设备，完成后提示补齐换号清空的源目录', async () => {
    vi.mocked(getP115Accounts).mockResolvedValueOnce({ data: [account()] })
      .mockResolvedValueOnce({ data: [account({ sourceRootId: undefined, status: 'active', enableRequested: true })] })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '更新绑定').trigger('click')
    const qr = wrapper.getComponent(qrStub)
    expect(qr.props('input')).toEqual({ accountId: 'p115_source', role: 'source' })
    expect(qr.props('device')).toBe('web')
    qr.vm.$emit('completed', 'p115_source')
    await flushPromises()
    expect(wrapper.findComponent(qrStub).exists()).toBe(false)
    expect(getP115Accounts).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('已绑定，待配置')
    expect(wrapper.text()).toContain('请补齐源目录')
    expect(replaceP115AccountCookie).not.toHaveBeenCalled()
  })

  it('目录路径尚未重验时不能启用，可明确取消恢复意愿', async () => {
    vi.mocked(getP115Accounts).mockResolvedValue({ data: [account({
      role: 'playback', status: 'active', enableRequested: true, targetParentPath: '/Playback', maxConcurrentStreams: 2,
    })] })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.text()).toContain('目录待重新验证')
    expect(findButton(wrapper, '启用').attributes('disabled')).toBeDefined()
    await findButton(wrapper, '取消自动恢复').trigger('click')
    await flushPromises()
    expect(setP115AccountEnabled).toHaveBeenCalledWith('p115_source', false)
  })

  it('新建扫码完成后关闭弹窗并回查，不重复发起手动创建', async () => {
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '添加账号').trigger('click')
    const dialog = wrapper.get('[data-test="form-dialog"]')
    await dialog.get('input[placeholder="例如：源账号"]').setValue('源账号')
    await dialog.get('input[placeholder="请输入固定的 User-Agent"]').setValue('Ember Test')
    wrapper.getComponent(qrStub).vm.$emit('completed', 'created')
    await flushPromises()
    expect(wrapper.findComponent(qrStub).exists()).toBe(false)
    expect(createP115Account).not.toHaveBeenCalled()
    expect(getP115Accounts).toHaveBeenCalledTimes(2)
  })

  it('取消自动恢复前账号已启用时不直接停用', async () => {
    vi.mocked(getP115Accounts)
      .mockResolvedValueOnce({ data: [account({ enableRequested: true })] })
      .mockResolvedValueOnce({ data: [account({ enableRequested: true, status: 'active', enabled: true })] })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '取消自动恢复').trigger('click')
    await flushPromises()
    expect(setP115AccountEnabled).not.toHaveBeenCalled()
    expect(wrapper.text()).not.toContain('取消自动恢复')
  })

  it('手动换号取消后保留弹窗和原绑定，重开时仍默认扫码', async () => {
    binding.withAccountChange.mockRejectedValueOnce(new Error('cancel'))
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '更新绑定').trigger('click')
    await findButton(wrapper, '手动绑定').trigger('click')
    const dialog = wrapper.get('[data-test="form-dialog"]')
    expect(dialog.text()).toContain('源账号')
    await dialog.get('input[type=password]').setValue('UID=200_F1_1700000000')
    await findButton(wrapper, '确认替换').trigger('click')
    await flushPromises()
    expect(replaceP115AccountCookie).not.toHaveBeenCalled()
    expect(getP115Accounts).toHaveBeenCalledTimes(1)
    await findButton(wrapper, '取消').trigger('click')
    await findButton(wrapper, '更新绑定').trigger('click')
    expect(wrapper.findComponent(qrStub).exists()).toBe(true)
  })

  it('创建播放账号后清空敏感表单并刷新列表', async () => {
    vi.mocked(getP115Accounts)
      .mockResolvedValueOnce({ data: [] })
      .mockResolvedValueOnce({ data: [account({ id: 'created', role: 'playback', alias: '播放小号' })] })

    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '添加账号').trigger('click')
    await findButton(wrapper, '手动绑定').trigger('click')

    const dialog = wrapper.get('[data-test="form-dialog"]')
    expect(dialog.attributes('data-title')).toBe('添加 115 账号')
    await dialog.get('select').setValue('playback')
    await dialog.get('input[placeholder="例如：播放小号"]').setValue('播放小号')
    await dialog.get('input[placeholder="请输入固定的 User-Agent"]').setValue('Ember Test')
    await dialog.get('input[placeholder="粘贴完整 Cookie"]').setValue('UID=100_F1_1700000000')
    expect((dialog.get('[data-test="create-app-type"]').element as HTMLInputElement).value).toBe('android')
    await findButton(wrapper, '保存账号').trigger('click')
    await flushPromises()

    expect(createP115Account).toHaveBeenCalledWith({
      role: 'playback',
      alias: '播放小号',
      cookie: 'UID=100_F1_1700000000',
      appType: 'android',
      userAgent: 'Ember Test',
    })
    expect(dialog.text()).not.toContain('目标目录 ID')
    expect(getP115Accounts).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-test="form-dialog"]').exists()).toBe(false)
    expect(ElMessage.success).toHaveBeenCalledWith('115 账号已添加')
  })

  it('源目录使用开窗时的账号与配置版本，冲突后关闭旧弹窗，重新读取摘要', async () => {
    const original = account({ configVersion: 7 })
    vi.mocked(getP115Accounts).mockResolvedValueOnce({ data: [original] })
      .mockResolvedValueOnce({ data: [account({ configVersion: 9, sourceRootId: '28' })] })
    vi.mocked(updateP115AccountSourceLocation).mockRejectedValueOnce({ response: { status: 409 } })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '配置源目录').trigger('click')
    original.configVersion = 8
    await findButton(wrapper, '保存源目录').trigger('click')
    await flushPromises()
    expect(updateP115AccountSourceLocation).toHaveBeenCalledWith('p115_source', {
      accountId: 'p115_source', configVersion: 7, embyPathPrefix: original.embyPathPrefix, sourceRootId: '0',
    })
    expect(getP115Accounts).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-test="form-dialog"]').exists()).toBe(false)
    await findButton(wrapper, '配置源目录').trigger('click')
    expect(wrapper.get<HTMLInputElement>('input[placeholder="例如：0"]').element.value).toBe('28')
  })

  it('公共播放目录首存与确认创建后重试沿用同一版本，冲突后回查而不再次写入', async () => {
    const original = account({ id: 'playback', role: 'playback', status: 'active', configVersion: 11,
      targetParentPath: '/Playback', maxConcurrentStreams: 3 })
    vi.mocked(getP115Accounts).mockResolvedValue({ data: [original] })
    vi.mocked(updateP115AccountPlaybackConfig).mockRejectedValueOnce({ response: { status: 400, data: { code: 'directory_not_found' } } })
      .mockRejectedValueOnce({ response: { status: 409 } })
    binding.withDirectoryCreation.mockImplementationOnce(async (_admin, _account, _path, save) => {
      await save().catch(() => {})
      original.configVersion = 13
      return save()
    })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '配置播放账号').trigger('click')
    original.configVersion = 12
    await findButton(wrapper, '保存播放配置').trigger('click')
    await flushPromises()
    expect(binding.withDirectoryCreation).toHaveBeenCalledWith(true, expect.objectContaining({ id: 'playback', configVersion: 11 }), '/Playback', expect.any(Function))
    const write = ['playback', { accountId: 'playback', configVersion: 11, targetParentPath: '/Playback', maxConcurrentStreams: 3 }]
    expect(vi.mocked(updateP115AccountPlaybackConfig).mock.calls).toEqual([write, write])
    expect(getP115Accounts).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-test="form-dialog"]').exists()).toBe(false)
  })

  it('目录校验失败时保留当前输入，不清空弹窗', async () => {
    vi.mocked(updateP115AccountSourceLocation).mockRejectedValueOnce({ response: { status: 400 } })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '配置源目录').trigger('click')
    await wrapper.get('input[placeholder="例如：0"]').setValue('21')
    await findButton(wrapper, '保存源目录').trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[placeholder="例如：0"]').element.value).toBe('21')
    expect(getP115Accounts).toHaveBeenCalledTimes(1)
  })

  it('共享播放账号通过路径和并发整体配置，页面不要求内部目录 ID', async () => {
    vi.mocked(getP115Accounts)
      .mockResolvedValueOnce({ data: [account({ id: 'playback', role: 'playback', status: 'active', embyPathPrefix: undefined, sourceRootId: undefined })] })
      .mockResolvedValueOnce({ data: [account({ id: 'playback', role: 'playback', status: 'active', targetParentPath: '/Playback', maxConcurrentStreams: 3 })] })

    const wrapper = mountView()
    await flushPromises()
    expect(findButton(wrapper, '启用').attributes('disabled')).toBeDefined()

    await findButton(wrapper, '配置播放账号').trigger('click')
    const dialog = wrapper.get('[data-test="form-dialog"]')
    expect(dialog.text()).not.toContain('目标目录 ID')
    await dialog.get('input[placeholder="例如：/Ember/Playback"]').setValue('/Playback')
    await dialog.get('input[type="number"]').setValue('3')
    await findButton(wrapper, '保存播放配置').trigger('click')
    await flushPromises()

    expect(binding.withDirectoryCreation).toHaveBeenCalledWith(true, expect.objectContaining({ id: 'playback' }), '/Playback', expect.any(Function))
    expect(updateP115AccountPlaybackConfig).toHaveBeenCalledWith('playback', {
      targetParentPath: '/Playback',
      maxConcurrentStreams: 3,
    })
    expect(getP115Accounts).toHaveBeenCalledTimes(2)
  })

  it('共享播放用量区分 Redis 不可用和零占用', async () => {
    vi.mocked(getP115Accounts).mockResolvedValueOnce({
      data: [account({
        role: 'playback',
        usageAvailable: false,
        reservedStreams: null,
        activeStreams: null,
        occupiedStreams: null,
      })],
    })
    const unavailable = mountView()
    await flushPromises()
    expect(unavailable.text()).toContain('用量不可用')
    unavailable.unmount()

    vi.mocked(getP115Accounts).mockResolvedValueOnce({
      data: [account({
        role: 'playback',
        usageAvailable: true,
        reservedStreams: 0,
        activeStreams: 0,
        occupiedStreams: 0,
      })],
    })
    const zero = mountView()
    await flushPromises()
    expect(zero.text()).toContain('准备中 0')
    expect(zero.text()).toContain('播放中 0')
    expect(zero.text()).toContain('总占用 0')
    zero.unmount()
  })

  it('播放账号展示转存占用与上限，源账号不展示容量项', async () => {
    vi.mocked(getP115Accounts).mockResolvedValueOnce({
      data: [
        account(),
        account({
          id: 'limited',
          role: 'playback',
          alias: '有上限',
          cleanupCapacityGb: 500,
          transferUsageBytes: 150 * 1024 ** 3,
          lastCleanupAt: '2026-12-09T04:00:00+08:00',
          lastCleanupDeletedCount: 3,
        }),
        account({ id: 'unlimited', role: 'playback', alias: '无上限', transferUsageBytes: 0 }),
        account({ id: 'missing', role: 'playback', alias: '占用缺失', cleanupCapacityGb: 300 }),
      ],
    })
    const wrapper = mountView()
    await flushPromises()

    const cards = wrapper.findAll('article')
    expect(cards[0].find('[data-test="cleanup-capacity"]').exists()).toBe(false)
    expect(cards[0].text()).not.toContain('容量上限')
    expect(cards[1].get('[data-test="cleanup-capacity"]').text()).toContain('转存占用 150.00 GB / 上限 500 GB')
    expect(cards[1].text()).toContain('删除 3 个文件')
    expect(cards[2].get('[data-test="cleanup-capacity"]').text()).toContain('转存占用 0 B / 上限 不清理')
    expect(cards[2].text()).not.toContain('上次清理')
    expect(cards[3].get('[data-test="cleanup-capacity"]').text()).toContain('转存占用 - / 上限 300 GB')
  })

  it('容量上限保存时透传数值，留空提交 null', async () => {
    vi.mocked(getP115Accounts).mockResolvedValue({
      data: [account({ id: 'playback', role: 'playback', status: 'pending', cleanupCapacityGb: 500 })],
    })
    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, '容量上限').trigger('click')
    const dialog = wrapper.get('[data-test="form-dialog"]')
    expect(dialog.attributes('data-title')).toBe('容量上限')
    const input = dialog.get('input[placeholder="例如：500"]')
    expect((input.element as HTMLInputElement).value).toBe('500')
    await input.setValue(' 800 ')
    await findButton(wrapper, '保存容量上限').trigger('click')
    await flushPromises()

    expect(updateP115AccountCleanupCapacity).toHaveBeenLastCalledWith('playback', { cleanupCapacityGb: 800 })
    expect(wrapper.find('[data-test="form-dialog"]').exists()).toBe(false)
    expect(ElMessage.success).toHaveBeenCalledWith('容量上限已保存')
    expect(getP115Accounts).toHaveBeenCalledTimes(2)

    await findButton(wrapper, '容量上限').trigger('click')
    await wrapper.get('input[placeholder="例如：500"]').setValue('')
    await findButton(wrapper, '保存容量上限').trigger('click')
    await flushPromises()

    expect(updateP115AccountCleanupCapacity).toHaveBeenLastCalledWith('playback', { cleanupCapacityGb: null })
  })

  it.each(['199', '250.5'])('容量上限为 %s 时行内提示且不发请求', async (raw) => {
    vi.mocked(getP115Accounts).mockResolvedValue({ data: [account({ id: 'playback', role: 'playback' })] })
    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, '容量上限').trigger('click')
    await wrapper.get('input[placeholder="例如：500"]').setValue(raw)
    await findButton(wrapper, '保存容量上限').trigger('click')
    await flushPromises()

    expect(updateP115AccountCleanupCapacity).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="cleanup-capacity-error"]').text()).toBe('容量上限必须留空或不小于 200GB')
    expect(wrapper.find('[data-test="form-dialog"]').exists()).toBe(true)
  })

  it('创建源账号时提交 Emby 挂载目录和 115 源目录', async () => {
    vi.mocked(getP115Accounts).mockResolvedValueOnce({ data: [] }).mockResolvedValueOnce({ data: [account()] })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '添加账号').trigger('click')
    await findButton(wrapper, '手动绑定').trigger('click')

    const dialog = wrapper.get('[data-test="form-dialog"]')
    await dialog.get('input[placeholder="例如：源账号"]').setValue('源账号')
    await dialog.get('input[placeholder="请输入固定的 User-Agent"]').setValue('Ember Test')
    await dialog.get('input[placeholder="例如：/mnt/cloudNAS/115lifetime"]').setValue('/mnt/cloudNAS/115lifetime')
    await dialog.get('input[placeholder="例如：0"]').setValue('0')
    await dialog.get('input[placeholder="粘贴完整 Cookie"]').setValue('UID=100_D1_1700000000')
    await findButton(wrapper, '保存账号').trigger('click')
    await flushPromises()

    expect(createP115Account).toHaveBeenCalledWith({
      role: 'source',
      alias: '源账号',
      cookie: 'UID=100_D1_1700000000',
      appType: 'ios',
      userAgent: 'Ember Test',
      embyPathPrefix: '/mnt/cloudNAS/115lifetime',
      sourceRootId: '0',
    })
  })

  it('Cookie 客户端编码未知时才允许手工填写客户端类型', async () => {
    vi.mocked(getP115Accounts).mockResolvedValueOnce({ data: [] }).mockResolvedValueOnce({ data: [account()] })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '添加账号').trigger('click')
    await findButton(wrapper, '手动绑定').trigger('click')

    const dialog = wrapper.get('[data-test="form-dialog"]')
    await dialog.get('input[placeholder="例如：源账号"]').setValue('源账号')
    await dialog.get('input[placeholder="请输入固定的 User-Agent"]').setValue('Ember Test')
    await dialog.get('input[placeholder="例如：/mnt/cloudNAS/115lifetime"]').setValue('/mnt/cloudNAS/115lifetime')
    await dialog.get('input[placeholder="例如：0"]').setValue('0')
    await dialog.get('input[placeholder="粘贴完整 Cookie"]').setValue('UID=100_A2_1700000000')
    await dialog.get('[data-test="create-app-type"]').setValue('custom_client')
    await findButton(wrapper, '保存账号').trigger('click')
    await flushPromises()

    expect(createP115Account).toHaveBeenCalledWith({
      role: 'source',
      alias: '源账号',
      cookie: 'UID=100_A2_1700000000',
      appType: 'custom_client',
      userAgent: 'Ember Test',
      embyPathPrefix: '/mnt/cloudNAS/115lifetime',
      sourceRootId: '0',
    })
  })

  it('允许源账号更新运行路径，缺少路径时不能启用', async () => {
    vi.mocked(getP115Accounts)
      .mockResolvedValueOnce({ data: [account({ status: 'active', embyPathPrefix: undefined, sourceRootId: undefined })] })
      .mockResolvedValueOnce({ data: [account({ status: 'active' })] })
    const wrapper = mountView()
    await flushPromises()

    expect(findButton(wrapper, '启用').attributes('disabled')).toBeDefined()
    await findButton(wrapper, '配置源目录').trigger('click')
    const dialog = wrapper.get('[data-test="form-dialog"]')
    await dialog.get('input[placeholder="例如：/mnt/cloudNAS/115lifetime"]').setValue('/mnt/cloudNAS/115lifetime')
    await dialog.get('input[placeholder="例如：0"]').setValue('0')
    await findButton(wrapper, '保存源目录').trigger('click')
    await flushPromises()

    expect(updateP115AccountSourceLocation).toHaveBeenCalledWith('p115_source', {
      embyPathPrefix: '/mnt/cloudNAS/115lifetime',
      sourceRootId: '0',
    })
    expect(getP115Accounts).toHaveBeenCalledTimes(2)
  })

  it('验证成功后刷新状态并允许启用', async () => {
    vi.mocked(getP115Accounts)
      .mockResolvedValueOnce({ data: [account()] })
      .mockResolvedValueOnce({ data: [account({ status: 'active', providerUserId: '100' })] })
      .mockResolvedValueOnce({ data: [account({ status: 'active', providerUserId: '100', enabled: true })] })

    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '验证').trigger('click')
    await flushPromises()

    expect(validateP115Account).toHaveBeenCalledWith('p115_source')
    expect(findButton(wrapper, '启用').attributes('disabled')).toBeUndefined()

    await findButton(wrapper, '启用').trigger('click')
    await flushPromises()
    expect(setP115AccountEnabled).toHaveBeenCalledWith('p115_source', true)
  })

  it('播放账号展示绑定分组，停用被绑定的账号前确认并列出分组', async () => {
    vi.mocked(getP115Accounts).mockResolvedValue({
      data: [account({
        id: 'p115_playback',
        role: 'playback',
        alias: '播放小号',
        status: 'active',
        enabled: true,
        boundPlanGroups: [{ key: 'VIP', name: 'VIP 组' }, { key: 'SVIP', name: 'SVIP 组' }],
      })],
    })
    vi.mocked(ElMessageBox.confirm).mockRejectedValueOnce('cancel')

    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('[data-test="bound-plan-groups"]').text()).toContain('VIP 组、SVIP 组')

    await findButton(wrapper, '停用').trigger('click')
    await flushPromises()
    expect(vi.mocked(ElMessageBox.confirm).mock.calls[0][0]).toContain('VIP 组、SVIP 组')
    expect(setP115AccountEnabled).not.toHaveBeenCalled()

    vi.mocked(ElMessageBox.confirm).mockResolvedValueOnce('confirm' as never)
    await findButton(wrapper, '停用').trigger('click')
    await flushPromises()
    expect(setP115AccountEnabled).toHaveBeenCalledWith('p115_playback', false)
  })

  it('停用前重新读取分组，同名账号按标识区分并确认最新影响', async () => {
    const first = account({ id: 'playback_12345678', role: 'playback', alias: '共享', enabled: true, boundPlanGroups: [] })
    const second = { ...first, id: 'playback_87654321' }
    vi.mocked(getP115Accounts)
      .mockResolvedValueOnce({ data: [first, second] })
      .mockResolvedValueOnce({ data: [second, { ...first, boundPlanGroups: [{ key: 'VIP', name: '会员组' }] }] })
    vi.mocked(ElMessageBox.confirm).mockRejectedValueOnce('cancel')
    const wrapper = mountView()
    await flushPromises()
    const label = wrapper.get('h2').text()
    expect(label).toContain('345678')
    const button = findButton(wrapper, '停用')
    await Promise.all([button.trigger('click'), button.trigger('click')])
    await flushPromises()

    expect(getP115Accounts).toHaveBeenCalledTimes(2)
    expect(ElMessageBox.confirm).toHaveBeenCalledTimes(1)
    const message = vi.mocked(ElMessageBox.confirm).mock.calls[0][0]
    expect(message).toContain(label)
    expect(message).toContain('会员组')
    expect(message).toContain('回退至 Emby')
    expect(setP115AccountEnabled).not.toHaveBeenCalled()
  })

  it.each(['刷新失败', '账号消失', '绑定信息缺失'])('%s时不按旧列表停用播放账号', async reason => {
    const playback = account({ role: 'playback', enabled: true })
    vi.mocked(getP115Accounts).mockResolvedValueOnce({ data: [{ ...playback, boundPlanGroups: [] }] })
    if (reason === '刷新失败') vi.mocked(getP115Accounts).mockRejectedValueOnce(new Error('failed'))
    else vi.mocked(getP115Accounts).mockResolvedValueOnce({ data: reason === '账号消失' ? [] : [playback] })
    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '停用').trigger('click')
    await flushPromises()
    expect(setP115AccountEnabled).not.toHaveBeenCalled()
  })

  it('未被分组绑定的播放账号直接停用，多个播放账号可各自启用', async () => {
    vi.mocked(getP115Accounts).mockResolvedValue({
      data: [
        account({ id: 'p115_a', role: 'playback', alias: '播放小号 A', status: 'active', enabled: true, boundPlanGroups: [] }),
        account({ id: 'p115_b', role: 'playback', alias: '播放小号 B', status: 'active', enabled: false, targetParentPath: '/Ember/Playback', targetParentId: '12', maxConcurrentStreams: 2, boundPlanGroups: [] }),
      ],
    })

    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.get('[data-test="bound-plan-groups"]').text()).toContain('未绑定')

    const enableButton = findButton(wrapper, '启用')
    expect(enableButton.attributes('disabled')).toBeUndefined()
    await enableButton.trigger('click')
    await flushPromises()
    expect(setP115AccountEnabled).toHaveBeenCalledWith('p115_b', true)

    await findButton(wrapper, '停用').trigger('click')
    await flushPromises()
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    expect(setP115AccountEnabled).toHaveBeenCalledWith('p115_a', false)
  })

  it('验证请求失败后仍刷新后端已经落库的 error 状态', async () => {
    vi.mocked(validateP115Account).mockRejectedValueOnce(new Error('provider unavailable'))
    vi.mocked(getP115Accounts)
      .mockResolvedValueOnce({ data: [account({ status: 'active', enabled: true })] })
      .mockResolvedValueOnce({
        data: [account({
          status: 'error',
          enabled: true,
          lastErrorCode: 'provider_unavailable',
          lastErrorMessage: '115 服务暂不可用',
        })],
      })

    const wrapper = mountView()
    await flushPromises()
    await findButton(wrapper, '验证').trigger('click')
    await flushPromises()

    expect(getP115Accounts).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('验证异常')
    expect(wrapper.text()).toContain('115 服务暂不可用')
  })

  it('多个账号并发刷新时丢弃先发请求的迟到响应', async () => {
    let resolveSlowRequest!: (value: { data: P115Account[] }) => void
    const slowRequest = new Promise<{ data: P115Account[] }>((resolve) => {
      resolveSlowRequest = resolve
    })
    const accountA = account({ id: 'account_a', alias: '账号 A', status: 'active' })
    const accountB = account({ id: 'account_b', alias: '账号 B', status: 'active' })
    vi.mocked(getP115Accounts)
      .mockResolvedValueOnce({ data: [accountA, accountB] })
      .mockReturnValueOnce(slowRequest)
      .mockResolvedValueOnce({ data: [accountA, account({ ...accountB, alias: '账号 B 最新状态' })] })

    const wrapper = mountView()
    await flushPromises()
    const validateButtons = wrapper.findAll('button').filter(button => button.text() === '验证')
    expect(validateButtons).toHaveLength(2)

    await validateButtons[0].trigger('click')
    await flushPromises()
    await validateButtons[1].trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('账号 B 最新状态')

    resolveSlowRequest({ data: [account({ ...accountA, alias: '过期响应' }), accountB] })
    await flushPromises()
    expect(wrapper.text()).toContain('账号 B 最新状态')
    expect(wrapper.text()).not.toContain('过期响应')
  })

  it('手动替换不回填旧值，确认后关闭并刷新状态', async () => {
    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, '更新绑定').trigger('click')
    await findButton(wrapper, '手动绑定').trigger('click')
    const dialog = wrapper.get('[data-test="form-dialog"]')
    expect(dialog.attributes('data-title')).toBe('更新绑定')
    const cookieInput = dialog.get('input[placeholder="粘贴新的完整 Cookie"]')
    expect((cookieInput.element as HTMLInputElement).value).toBe('')
    await cookieInput.setValue('UID=200_F1_1700000000')
    expect((dialog.get('[data-test="replace-app-type"]').element as HTMLInputElement).value).toBe('android')
    await findButton(wrapper, '确认替换').trigger('click')
    await flushPromises()

    expect(replaceP115AccountCookie).toHaveBeenCalledWith('p115_source', {
      confirmation: 'test-confirmation',
      cookie: 'UID=200_F1_1700000000',
      appType: 'android',
    })
    expect(getP115Accounts).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-test="form-dialog"]').exists()).toBe(false)
    expect(ElMessage.success).toHaveBeenCalledWith('115 账号绑定已更新')
  })

  it('替换 Cookie 的客户端编码未知时提交人工兜底值', async () => {
    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, '更新绑定').trigger('click')
    await findButton(wrapper, '手动绑定').trigger('click')
    const dialog = wrapper.get('[data-test="form-dialog"]')
    await dialog.get('input[placeholder="粘贴新的完整 Cookie"]').setValue('UID=200_A2_1700000000')
    await dialog.get('[data-test="replace-app-type"]').setValue('custom_client')
    await findButton(wrapper, '确认替换').trigger('click')
    await flushPromises()

    expect(replaceP115AccountCookie).toHaveBeenCalledWith('p115_source', {
      confirmation: 'test-confirmation',
      cookie: 'UID=200_A2_1700000000',
      appType: 'custom_client',
    })
  })

  it('默认展示账号分段，切到转存任务时写回 tab 参数', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-test="segment-tabs"]').attributes('data-active')).toBe('accounts')
    expect(wrapper.find('[data-test="transfer-panel"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('添加账号')

    await wrapper.get('[data-tab="transfers"]').trigger('click')
    expect(routerReplace).toHaveBeenCalledWith({ query: { tab: 'transfers' } })
  })

  it('转存任务分段复用已加载账号列表，并隐藏账号操作', async () => {
    routeState.query = { tab: 'transfers' }
    vi.mocked(getP115Accounts).mockResolvedValue({
      data: [account(), account({ id: 'p115_playback', role: 'playback', alias: '播放账号' })],
    })
    const wrapper = mountView()
    await flushPromises()

    const panel = wrapper.get('[data-test="transfer-panel"]')
    expect(panel.attributes('data-count')).toBe('2')
    expect(getP115Accounts).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).not.toContain('添加账号')
    expect(wrapper.text()).not.toContain('更新绑定')
  })

  it('地址栏中的未知 tab 纠正为账号分段', async () => {
    routeState.query = { tab: 'unknown' }
    mountView()
    await flushPromises()

    expect(routerReplace).toHaveBeenCalledWith({ query: { tab: 'accounts' } })
  })
})
