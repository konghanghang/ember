import { defineComponent, h, nextTick } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import type { VueWrapper } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ElTooltip from 'element-plus/es/components/tooltip/index'
import ElInputNumber from 'element-plus/es/components/input-number/index'
import ElInput from 'element-plus/es/components/input/index'

import PlanGroupsView from './PlanGroupsView.vue'
import type { EmbyPolicySyncBatchDetail, ManagedPlanGroup, P115Account } from '@/types/api'
import {
  createPlanGroup,
  deletePlanGroup,
  getAdminMediaLibraries,
  getDefaultMediaLibraryOrderApplyStatus,
  getEmbyPolicySyncBatch,
  getP115Accounts,
  getPlanGroupEmbyPolicyTemplate,
  getPlanGroupMediaLibraries,
  getPlanGroups,
  retryFailedEmbyPolicySyncBatch,
  updatePlanGroup,
  updatePlanGroupEmbyPolicyTemplate,
  updatePlanGroupMediaLibraries,
} from '@/api/admin'
import { ElMessage, ElMessageBox } from 'element-plus'

const routeState = vi.hoisted(() => ({
  route: {
    query: {} as Record<string, string | string[] | undefined>,
  },
}))

const viewer = vi.hoisted(() => ({ isAdmin: true }))
vi.mock('@/store/auth', () => ({ useAuthStore: () => viewer }))

vi.mock('@/api/admin', () => ({
  createPlanGroup: vi.fn(),
  deletePlanGroup: vi.fn(),
  getAdminMediaLibraries: vi.fn(),
  getEmbyPolicySyncBatch: vi.fn(),
  getDefaultMediaLibraryOrderApplyStatus: vi.fn(),
  getP115Accounts: vi.fn(),
  getPlanGroupEmbyPolicyTemplate: vi.fn(),
  getPlanGroupMediaLibraries: vi.fn(),
  getPlanGroups: vi.fn(),
  retryFailedEmbyPolicySyncBatch: vi.fn(),
  updatePlanGroup: vi.fn(),
  updatePlanGroupEmbyPolicyTemplate: vi.fn(),
  updatePlanGroupMediaLibraries: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: {
    info: vi.fn(),
    success: vi.fn(),
    warning: vi.fn(),
  },
  ElMessageBox: {
    confirm: vi.fn(),
  },
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState.route,
}))

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', slots.default?.())
  },
})

const tagStub = defineComponent({
  setup(_, { slots }) {
    return () => h('span', slots.default?.())
  },
})

const checkboxStub = defineComponent({
  props: {
    label: {
      type: String,
      default: undefined,
    },
    value: {
      type: String,
      default: undefined,
    },
  },
  setup(props, { slots }) {
    return () => h('span', { class: 'checkbox' }, slots.default?.() ?? props.label ?? '')
  },
})

const progressStub = defineComponent({
  props: {
    percentage: {
      type: Number,
      default: 0,
    },
  },
  setup(props) {
    return () => h('div', { class: 'progress' }, String(props.percentage))
  },
})

const emptyStub = defineComponent({
  setup() {
    return () => null
  },
})

const SYNC_BATCH_STORAGE_KEY = 'ember:plan-group-sync-batches'

function createBatch(overrides: Partial<EmbyPolicySyncBatchDetail> = {}): EmbyPolicySyncBatchDetail {
  return {
    id: 'batch_failed',
    planGroupKey: 'vip',
    reason: 'plan_group_policy_template',
    status: 'failed',
    totalCount: 2,
    pendingCount: 0,
    processingCount: 0,
    syncedCount: 0,
    failedCount: 2,
    failedUsers: [
      {
        userId: 'user_1',
        username: 'alice',
        embyId: 'emby_1',
        error: 'Emby 写入失败',
      },
      {
        userId: 'user_2',
        username: 'bob',
        embyId: 'emby_2',
        error: 'Policy 不一致',
      },
    ],
    createdAt: '2026-05-29T00:00:00Z',
    updatedAt: '2026-05-29T00:00:00Z',
    finishedAt: '2026-05-29T00:00:00Z',
    ...overrides,
  }
}

// 视图在测试中被直接驱动的 setup 内部成员（ref 已解包）。
type PlanGroupsSetupState = {
  dialogVisible: boolean
  defaultOrderDialogVisible: boolean
  selectedGroup: ManagedPlanGroup | null
  selectedLibraryIds: string[]
  createForm: {
    key: string
    name: string
    description: string
    isDefault: boolean
    sortOrder: number
    subscriptionAutoApproveDailyLimit: number
    watchRetentionEnabled: boolean
    watchRetentionDays: number
    watchRetentionMinMinutes: number | null | undefined
    p115SeatHostEnabled: boolean
    p115PlaybackMode: 'personal' | 'system'
    p115PlaybackAccountId: string
    p115TransferHourlyLimit: number
    p115TransferDailyLimit: number
  }
  editForm: {
    key: string
    name: string
    description: string
    isDefault: boolean
    sortOrder: number
    subscriptionAutoApproveDailyLimit: number
    watchRetentionEnabled: boolean
    watchRetentionDays: number
    watchRetentionMinMinutes: number | null | undefined
    p115SeatHostEnabled: boolean
    p115PlaybackMode: 'personal' | 'system'
    p115PlaybackAccountId: string
    p115TransferHourlyLimit: number
    p115TransferDailyLimit: number
  }
  openMediaDialog: (group: ManagedPlanGroup) => Promise<void>
  openEditDialog: (group: ManagedPlanGroup) => void
  canDeletePlanGroup: (group: ManagedPlanGroup) => boolean
  handleCreate: () => Promise<void>
  handleUpdate: () => Promise<void>
  handleDelete: (group: ManagedPlanGroup) => Promise<void>
  handleSaveMediaLibraries: (applyToExistingUsers?: boolean) => Promise<void>
}

function playbackAccount(overrides: Partial<P115Account> = {}): P115Account {
  return {
    id: 'p115_playback',
    role: 'playback',
    alias: '播放小号',
    authMode: 'legacy_cookie',
    appType: 'web',
    userAgent: 'Ember Test',
    status: 'active',
    enabled: true,
    createdAt: '2026-08-18T00:00:00Z',
    updatedAt: '2026-08-18T00:00:00Z',
    ...overrides,
  }
}

/**
 * 读取组件 setup 内部状态。
 * Vue 3.5 起 setupState 不再出现在公开的 ComponentInternalInstance 类型上（运行时仍存在），
 * 测试需要直接驱动组件内部方法与状态，这里以结构化类型收窄出实际用到的成员。
 */
function setupStateOf(wrapper: VueWrapper): PlanGroupsSetupState {
  return (wrapper.vm.$ as unknown as { setupState: PlanGroupsSetupState }).setupState
}

/** 保留真实数字控件时，同时验证其挂载限值处理不会替用户填写保号门槛。 */
const headerStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', [slots.actions?.(), slots.default?.()])
  },
})

function mountView(actionRows?: ManagedPlanGroup[], realNumericInputs = false, columnLabel = '操作') {
  const actionColumnStub = defineComponent({
    props: ['label'],
    setup(props, { slots }) {
      return () => props.label === columnLabel
        ? h('div', actionRows?.map(row => h('div', { 'data-group': row.key }, slots.default?.({ row }))))
        : null
    },
  })
  return mount(PlanGroupsView, {
    global: {
      directives: {
        loading: {
          mounted() {},
          updated() {},
        },
      },
      stubs: {
        DefaultLibraryOrderCard: true,
        EmberEmptyStateCard: passthroughStub,
        EmberFormDialog: passthroughStub,
        EmberPageHeaderCard: headerStub,
        EmberTableCard: passthroughStub,
        'el-checkbox': checkboxStub,
        'el-form': passthroughStub,
        'el-form-item': passthroughStub,
        'el-icon': passthroughStub,
        'el-input': realNumericInputs ? ElInput : passthroughStub,
        'el-input-number': realNumericInputs ? ElInputNumber : passthroughStub,
        'el-option': passthroughStub,
        'el-select': passthroughStub,
        'el-progress': progressStub,
        'el-switch': passthroughStub,
        'el-table-column': actionRows ? actionColumnStub : emptyStub,
        'el-tag': tagStub,
        'el-tooltip': actionRows ? ElTooltip : passthroughStub,
      },
    },
  })
}

describe('PlanGroupsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    window.localStorage.clear()
    routeState.route.query = {}
    vi.mocked(getPlanGroups).mockResolvedValue({ data: [] })
    vi.mocked(getAdminMediaLibraries).mockResolvedValue({ data: [] })
    vi.mocked(getP115Accounts).mockResolvedValue({ data: [] })
    vi.mocked(getPlanGroupMediaLibraries).mockResolvedValue({ data: null } as never)
    vi.mocked(getPlanGroupEmbyPolicyTemplate).mockResolvedValue({ data: null } as never)
    vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mockResolvedValue({
      data: { status: 'idle', total: 0, completed: 0, failed: 0, failures: [] },
    } as never)
    vi.mocked(createPlanGroup).mockResolvedValue({} as never)
    vi.mocked(deletePlanGroup).mockResolvedValue({} as never)
    vi.mocked(updatePlanGroup).mockResolvedValue({} as never)
    vi.mocked(updatePlanGroupMediaLibraries).mockResolvedValue({
      data: { mode: 'batch', batchId: 'batch_empty', affectedUserCount: 0, status: 'synced' },
    })
    vi.mocked(updatePlanGroupEmbyPolicyTemplate).mockResolvedValue({
      data: { batchId: 'batch_empty', affectedUserCount: 0, status: 'synced' },
    })
  })

  it.each(['create', 'edit'] as const)('%s 表单开启保号后保持空门槛，明确填写后才能保存', async (mode) => {
    const wrapper = mountView(undefined, true)
    try {
      await flushPromises()
      const state = setupStateOf(wrapper)
      if (mode === 'create') {
        state.createForm.key = 'RETENTION_TEST'
        state.createForm.name = '保号测试'
      } else {
        state.openEditDialog({ key: 'RETENTION_TEST', name: '保号测试', isDefault: false, sortOrder: 0, watchRetentionMinMinutes: 0, p115PlaybackMode: 'personal', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 })
      }
      const form = mode === 'create' ? state.createForm : state.editForm
      form.watchRetentionEnabled = true
      await flushPromises()

      const minutes = wrapper.find<HTMLInputElement>('[label="最低观看分钟数"] input')
      expect(minutes.element.value).toBe('')
      const save = mode === 'create' ? state.handleCreate : state.handleUpdate
      await save()
      expect(createPlanGroup).not.toHaveBeenCalled()
      expect(updatePlanGroup).not.toHaveBeenCalled()
      expect(ElMessage.warning).toHaveBeenCalledWith('开启观看保号时，请填写 1 至 5256000 的最低观看分钟数')

      await minutes.setValue('90')
      await minutes.trigger('change')
      await flushPromises()
      await save()
      if (mode === 'create') {
        expect(createPlanGroup).toHaveBeenCalledWith(expect.objectContaining({ watchRetentionEnabled: true, watchRetentionMinMinutes: 90 }))
        expect(state.createForm.watchRetentionMinMinutes).toBeUndefined()
      } else {
        expect(updatePlanGroup).toHaveBeenCalledWith('RETENTION_TEST', expect.objectContaining({ watchRetentionEnabled: true, watchRetentionMinMinutes: 90 }))
      }
    } finally {
      wrapper.unmount()
    }
  })

  it('只读分组不恢复同步批次、不预取 115 账号或媒体库排序', async () => {
    viewer.isAdmin = false
    routeState.route.query = { syncBatchId: 'batch_1' }
    const wrapper = mountView([{
      key: 'HOST', name: '车主分组', isDefault: false, sortOrder: 1,
      p115PlaybackMode: 'personal', p115SeatHostEnabled: true, p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10,
    }], false, '115 播放')
    await flushPromises()
    viewer.isAdmin = true
    expect(wrapper.get('[data-group="HOST"]').text()).toContain('允许成为车主')
    expect(wrapper.text()).not.toContain('新建分组')
    expect(wrapper.find('[aria-label="允许成为 115 车主"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="default-order-entry"]').exists()).toBe(false)
    expect(getPlanGroups).toHaveBeenCalled()
    expect(getEmbyPolicySyncBatch).not.toHaveBeenCalled()
    expect(getP115Accounts).not.toHaveBeenCalled()
    expect(getDefaultMediaLibraryOrderApplyStatus).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('未启用保号时空门槛按接口约定提交为零', async () => {
    const wrapper = mountView()
    try {
      await flushPromises()
      const state = setupStateOf(wrapper)
      state.createForm.key = 'RETENTION_OFF'
      state.createForm.name = '关闭保号'
      state.createForm.watchRetentionMinMinutes = undefined
      await state.handleCreate()
      expect(createPlanGroup).toHaveBeenCalledWith(expect.objectContaining({ watchRetentionEnabled: false, watchRetentionMinMinutes: 0 }))
    } finally {
      wrapper.unmount()
    }
  })

  it('编辑已有正数门槛时切换开关仍保留原配置', async () => {
    const wrapper = mountView(undefined, true)
    try {
      await flushPromises()
      const state = setupStateOf(wrapper)
      state.openEditDialog({ key: 'RETENTION_SET', name: '已配置', isDefault: false, sortOrder: 0, watchRetentionEnabled: true, watchRetentionMinMinutes: 90, p115PlaybackMode: 'personal', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 })
      await flushPromises()
      state.editForm.watchRetentionEnabled = false
      await nextTick()
      state.editForm.watchRetentionEnabled = true
      await flushPromises()
      expect(wrapper.find<HTMLInputElement>('[label="最低观看分钟数"] input').element.value).toBe('90')
      await state.handleUpdate()
      expect(updatePlanGroup).toHaveBeenCalledWith('RETENTION_SET', expect.objectContaining({ watchRetentionEnabled: true, watchRetentionMinMinutes: 90 }))
    } finally {
      wrapper.unmount()
    }
  })

  it('刷新后从 localStorage 恢复失败批次，展示失败用户并可重试同一批次', async () => {
    window.localStorage.setItem(SYNC_BATCH_STORAGE_KEY, JSON.stringify(['batch_failed']))
    vi.mocked(retryFailedEmbyPolicySyncBatch).mockResolvedValue({
      data: { batchId: 'batch_failed', affectedUserCount: 2, status: 'pending' },
    })
    vi.mocked(getEmbyPolicySyncBatch)
      .mockResolvedValueOnce({ data: createBatch() })
      .mockResolvedValueOnce({
        data: createBatch({ status: 'pending', pendingCount: 2, failedCount: 0, failedUsers: [], finishedAt: null }),
      })

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('失败用户')
    expect(wrapper.text()).toContain('alice')
    expect(wrapper.text()).toContain('Emby 写入失败')

    await wrapper.find('[data-test="sync-batch-retry"]').trigger('click')
    await flushPromises()

    expect(retryFailedEmbyPolicySyncBatch).toHaveBeenCalledWith('batch_failed')
    expect(getEmbyPolicySyncBatch).toHaveBeenCalledTimes(2)
    expect(ElMessage.success).toHaveBeenCalledWith('已提交 2 个失败项重试')
    expect(wrapper.find('[data-test="sync-batch-retry"]').exists()).toBe(false)

    wrapper.unmount()
  })

  it('多个同步批次并排展示，关闭失败批次后从 localStorage 移除', async () => {
    window.localStorage.setItem(SYNC_BATCH_STORAGE_KEY, JSON.stringify(['batch_a', 'batch_b']))
    vi.mocked(getEmbyPolicySyncBatch).mockImplementation(async (id: string) => ({
      data: createBatch({ id, planGroupKey: id === 'batch_a' ? 'vip' : 'svip' }),
    }))

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.findAll('[data-test="sync-batch-card"]')).toHaveLength(2)

    await wrapper.findAll('[data-test="sync-batch-dismiss"]')[0].trigger('click')

    expect(wrapper.findAll('[data-test="sync-batch-card"]')).toHaveLength(1)
    expect(JSON.parse(window.localStorage.getItem(SYNC_BATCH_STORAGE_KEY) ?? '[]')).toEqual(['batch_b'])

    wrapper.unmount()
  })

  it('保存模板并同步现有用户后记录批次，成功后移除并刷新分组', async () => {
    vi.mocked(updatePlanGroupMediaLibraries).mockResolvedValueOnce({
      data: { mode: 'batch', batchId: 'batch_new', affectedUserCount: 2, status: 'pending' },
    } as never)
    vi.mocked(getEmbyPolicySyncBatch).mockResolvedValueOnce({
      data: createBatch({ id: 'batch_new', status: 'synced', syncedCount: 2, failedCount: 0, failedUsers: [] }),
    })

    const wrapper = mountView()
    await flushPromises()
    vi.mocked(getPlanGroups).mockClear()

    setupStateOf(wrapper).selectedGroup = {
      key: 'vip',
      name: 'VIP',
      description: '',
      isDefault: false,
      sortOrder: 0,
      p115PlaybackMode: 'personal',
      p115TransferHourlyLimit: 5,
      p115TransferDailyLimit: 10,
    }
    setupStateOf(wrapper).selectedLibraryIds = ['lib_movie']
    await setupStateOf(wrapper).handleSaveMediaLibraries(true)
    await flushPromises()

    expect(getEmbyPolicySyncBatch).toHaveBeenCalledWith('batch_new', { silent: true })
    expect(ElMessage.success).toHaveBeenCalledWith('用户同步已完成')
    expect(wrapper.find('[data-test="sync-batch-card"]').exists()).toBe(false)
    expect(window.localStorage.getItem(SYNC_BATCH_STORAGE_KEY)).toBeNull()
    expect(getPlanGroups).toHaveBeenCalled()

    wrapper.unmount()
  })

  it('从同步批次链接进入时直接展示对应批次详情', async () => {
    routeState.route.query = { syncBatchId: 'batch_failed' }
    vi.mocked(getEmbyPolicySyncBatch).mockResolvedValue({
      data: createBatch(),
    })

    const wrapper = mountView()
    await flushPromises()

    expect(getEmbyPolicySyncBatch).toHaveBeenCalledWith('batch_failed', { silent: true })
    expect(JSON.parse(window.localStorage.getItem(SYNC_BATCH_STORAGE_KEY) ?? '[]')).toEqual(['batch_failed'])
    expect(wrapper.text()).toContain('Emby Policy 同步')
    expect(wrapper.text()).toContain('失败用户')
    expect(wrapper.text()).toContain('alice')

    wrapper.unmount()
  })

  it('媒体库模板只展示媒体库名称，不暴露媒体库 ID', async () => {
    vi.mocked(getAdminMediaLibraries).mockResolvedValue({
      data: [
        { id: 'lib_movie_internal_id', name: '电影', type: 'Movie' },
        { id: 'lib_series_internal_id', name: '剧集', type: 'Series' },
      ],
    })
    vi.mocked(getPlanGroupMediaLibraries).mockResolvedValue({
      data: {
        planGroupKey: 'vip',
        planGroupName: 'VIP',
        libraries: [{ id: 'lib_movie_internal_id', name: '电影', type: 'Movie' }],
        libraryCount: 1,
        affectedUserCount: 0,
      },
    })

    const wrapper = mountView()
    await flushPromises()

    await setupStateOf(wrapper).openMediaDialog({
      key: 'vip',
      name: 'VIP',
      description: '',
      isDefault: false,
      sortOrder: 0,
      p115PlaybackMode: 'personal',
      p115TransferHourlyLimit: 5,
      p115TransferDailyLimit: 10,
    })
    await flushPromises()

    expect(wrapper.text()).toContain('电影')
    expect(wrapper.text()).toContain('剧集')
    expect(wrapper.text()).toContain('Movie')
    expect(wrapper.text()).not.toContain('0 项')
    expect(wrapper.text()).not.toContain('lib_movie_internal_id')
    expect(wrapper.text()).not.toContain('lib_series_internal_id')

    wrapper.unmount()
  })

  it('默认顺序从页头入口打开弹窗，页面不再平铺默认顺序卡片', async () => {
    const wrapper = mountView()
    await flushPromises()

    const entry = wrapper.find('[data-test="default-order-entry"]')
    expect(entry.text()).toContain('默认顺序')
    expect(entry.text()).not.toContain('应用中')
    expect(setupStateOf(wrapper).defaultOrderDialogVisible).toBe(false)

    await entry.trigger('click')

    expect(setupStateOf(wrapper).defaultOrderDialogVisible).toBe(true)
    wrapper.unmount()
  })

  it('批量应用运行中时入口按钮显示进度，弹窗未打开也会轮询到完成并提示', async () => {
    vi.useFakeTimers()
    try {
      vi.mocked(getDefaultMediaLibraryOrderApplyStatus)
        .mockResolvedValueOnce({ data: { status: 'running', total: 15, completed: 3, failed: 0, failures: [] } } as never)
        .mockResolvedValueOnce({ data: { status: 'completed', total: 15, completed: 15, failed: 0, failures: [] } } as never)

      const wrapper = mountView()
      await flushPromises()

      expect(wrapper.find('[data-test="default-order-entry"]').text()).toContain('应用中 3/15')
      expect(setupStateOf(wrapper).defaultOrderDialogVisible).toBe(false)

      await vi.advanceTimersByTimeAsync(2000)
      await flushPromises()

      expect(wrapper.find('[data-test="default-order-entry"]').text()).not.toContain('应用中')
      expect(ElMessage.success).toHaveBeenCalledWith('默认顺序已应用到现有用户')
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('默认分组不允许触发删除', async () => {
    const wrapper = mountView()
    await flushPromises()

    const defaultGroup = {
      key: 'DEFAULT',
      name: '默认分组',
      description: '系统默认套餐分组',
      isDefault: true,
      sortOrder: 0,
      p115PlaybackMode: 'personal' as const,
      p115TransferHourlyLimit: 5,
      p115TransferDailyLimit: 10,
    }

    expect(setupStateOf(wrapper).canDeletePlanGroup(defaultGroup)).toBe(false)

    await setupStateOf(wrapper).handleDelete(defaultGroup)
    await flushPromises()

    expect(ElMessage.warning).toHaveBeenCalledWith('默认分组不能删除')
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    expect(deletePlanGroup).not.toHaveBeenCalled()

    wrapper.unmount()
  })

  it('默认分组不渲染删除 Tooltip，普通分组可删除且没有空子节点警告', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const groups: ManagedPlanGroup[] = [
      { key: 'DEFAULT', name: '默认分组', isDefault: true, sortOrder: 0,
        p115PlaybackMode: 'personal', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 },
      { key: 'VIP', name: 'VIP', isDefault: false, sortOrder: 1,
        p115PlaybackMode: 'personal', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 },
    ]
    const wrapper = mountView(groups)
    try {
      await flushPromises()
      expect(wrapper.find('[data-group="DEFAULT"] button[aria-label="删除用户分组"]').exists()).toBe(false)
      expect(wrapper.findAllComponents(ElTooltip).filter(tooltip => tooltip.props('content') === '删除')).toHaveLength(1)

      vi.mocked(ElMessageBox.confirm).mockResolvedValue('confirm' as never)
      await wrapper.get('[data-group="VIP"] button[aria-label="删除用户分组"]').trigger('click')
      await flushPromises()
      expect(deletePlanGroup).toHaveBeenCalledExactlyOnceWith('VIP')
      expect(warn.mock.calls.flat().map(String).join('\n')).not.toContain('no valid child node found')
    } finally {
      wrapper.unmount()
      warn.mockRestore()
    }
  })

  it('创建分组时提交自动通过额度字段', async () => {
    const wrapper = mountView()
    await flushPromises()

    setupStateOf(wrapper).createForm = {
      key: 'VIP_A',
      name: 'VIP A',
      description: '高级分组',
      isDefault: false,
      sortOrder: 10,
      subscriptionAutoApproveDailyLimit: 2,
      watchRetentionEnabled: false,
      watchRetentionDays: 30,
      watchRetentionMinMinutes: 0,
      p115PlaybackMode: 'personal',
      p115PlaybackAccountId: '',
      p115SeatHostEnabled: false,
      p115TransferHourlyLimit: 7,
      p115TransferDailyLimit: 3,
    }

    await setupStateOf(wrapper).handleCreate()
    await flushPromises()

    expect(createPlanGroup).toHaveBeenCalledWith({
      key: 'VIP_A',
      name: 'VIP A',
      description: '高级分组',
      isDefault: false,
      sortOrder: 10,
      subscriptionAutoApproveDailyLimit: 2,
      watchRetentionEnabled: false,
      watchRetentionDays: 30,
      watchRetentionMinMinutes: 0,
      p115PlaybackMode: 'personal',
      p115SeatHostEnabled: false,
      p115TransferHourlyLimit: 7,
      p115TransferDailyLimit: 3,
    })

    wrapper.unmount()
  })

  it('转存日额度可以小于滚动小时额度，更新不回写未修改的播放来源和绑定', async () => {
    const wrapper = mountView()
    await flushPromises()

    const group: ManagedPlanGroup = {
      key: 'VIP',
      name: 'VIP',
      description: '',
      isDefault: false,
      sortOrder: 0,
      p115PlaybackMode: 'system',
      p115PlaybackAccountId: 'p115_a',
      p115PlaybackAccountAlias: '播放小号 A',
      p115TransferHourlyLimit: 12,
      p115TransferDailyLimit: 4,
    }
    setupStateOf(wrapper).openEditDialog(group)
    await setupStateOf(wrapper).handleUpdate()
    await flushPromises()

    expect(updatePlanGroup).toHaveBeenCalledWith('VIP', {
      name: 'VIP',
      description: '',
      isDefault: false,
      sortOrder: 0,
      subscriptionAutoApproveDailyLimit: 0,
      watchRetentionEnabled: false,
      watchRetentionDays: 30,
      watchRetentionMinMinutes: 0,
      p115TransferHourlyLimit: 12,
      p115TransferDailyLimit: 4,
    })

    wrapper.unmount()
  })

  it('转存额度越界时阻止提交且不静默截断', async () => {
    const wrapper = mountView()
    await flushPromises()

    setupStateOf(wrapper).createForm = {
      key: 'VIP_A',
      name: 'VIP A',
      description: '',
      isDefault: false,
      sortOrder: 0,
      subscriptionAutoApproveDailyLimit: 0,
      watchRetentionEnabled: false,
      watchRetentionDays: 30,
      watchRetentionMinMinutes: 0,
      p115PlaybackMode: 'personal',
      p115PlaybackAccountId: '',
      p115SeatHostEnabled: false,
      p115TransferHourlyLimit: 101,
      p115TransferDailyLimit: 10,
    }
    await setupStateOf(wrapper).handleCreate()

    expect(createPlanGroup).not.toHaveBeenCalled()
    expect(ElMessage.warning).toHaveBeenCalledWith('115 转存额度超出允许范围')

    wrapper.unmount()
  })

  it('选择管理员账号后才显示播放账号下拉，只列已启用的播放账号并标注非有效状态', async () => {
    vi.mocked(getP115Accounts).mockResolvedValue({
      data: [
        playbackAccount({ id: 'p115_a', alias: '播放小号 A' }),
        playbackAccount({ id: 'p115_b', alias: '播放小号 B', status: 'cooling_down' }),
        playbackAccount({ id: 'p115_off', alias: '停用小号', enabled: false }),
        playbackAccount({ id: 'p115_source', alias: '源账号', role: 'source' }),
      ],
    })
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-test="create-p115-playback-account"]').exists()).toBe(false)

    setupStateOf(wrapper).createForm.p115PlaybackMode = 'system'
    await nextTick()

    const field = wrapper.find('[data-test="create-p115-playback-account"]')
    expect(field.exists()).toBe(true)
    expect(field.findAll('[value]').map(option => option.attributes('label'))).toEqual(['播放小号 A', '播放小号 B（冷却中）'])

    setupStateOf(wrapper).createForm.p115PlaybackMode = 'personal'
    await nextTick()
    expect(wrapper.find('[data-test="create-p115-playback-account"]').exists()).toBe(false)

    wrapper.unmount()
  })

  it('管理员账号模式未选播放账号时阻止提交，选定后随分组提交绑定', async () => {
    const wrapper = mountView()
    await flushPromises()
    const state = setupStateOf(wrapper)
    state.createForm.key = 'VIP_A'
    state.createForm.name = 'VIP A'
    state.createForm.p115PlaybackMode = 'system'

    await state.handleCreate()
    expect(createPlanGroup).not.toHaveBeenCalled()
    expect(ElMessage.warning).toHaveBeenCalledWith('请选择播放账号')

    state.createForm.p115PlaybackAccountId = 'p115_a'
    await state.handleCreate()
    expect(createPlanGroup).toHaveBeenCalledWith(expect.objectContaining({
      p115PlaybackMode: 'system',
      p115PlaybackAccountId: 'p115_a',
    }))

    wrapper.unmount()
  })

  it('新建和编辑时各自刷新账号选项，主动改绑才提交新账号', async () => {
    const wrapper = mountView()
    await flushPromises()
    const state = setupStateOf(wrapper)
    vi.mocked(getP115Accounts).mockResolvedValue({ data: [playbackAccount({ id: 'first' })] })
    await wrapper.findAll('button').find(button => button.text() === '新建分组')!.trigger('click')
    state.createForm.p115PlaybackMode = 'system'
    await flushPromises()
    expect(wrapper.find('[data-test="create-p115-playback-account"] [value="first"]').exists()).toBe(true)

    vi.mocked(getP115Accounts).mockResolvedValue({ data: [playbackAccount({ id: 'second' })] })
    state.openEditDialog({
      key: 'VIP', name: 'VIP', isDefault: false, sortOrder: 0,
      p115PlaybackMode: 'system', p115PlaybackAccountId: 'first',
      p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10,
    })
    await flushPromises()
    expect(wrapper.find('[data-test="edit-p115-playback-account"] [value="second"]').exists()).toBe(true)
    state.editForm.p115PlaybackAccountId = 'second'
    await state.handleUpdate()
    expect(updatePlanGroup).toHaveBeenCalledWith('VIP', expect.objectContaining({
      p115PlaybackMode: 'system', p115PlaybackAccountId: 'second',
    }))
    wrapper.unmount()
  })

  it('原本未绑定的管理员账号分组不选播放账号也能保存其他字段', async () => {
    const wrapper = mountView()
    await flushPromises()
    const state = setupStateOf(wrapper)
    state.openEditDialog({
      key: 'VIP',
      name: 'VIP',
      isDefault: false,
      sortOrder: 0,
      p115PlaybackMode: 'system',
      p115TransferHourlyLimit: 5,
      p115TransferDailyLimit: 10,
    })
    state.editForm.name = 'VIP 改名'

    await state.handleUpdate()

    expect(ElMessage.warning).not.toHaveBeenCalledWith('请选择播放账号')
    const payload = vi.mocked(updatePlanGroup).mock.calls[0][1]
    expect(payload.name).toBe('VIP 改名')
    expect(payload).not.toHaveProperty('p115PlaybackMode')
    expect(payload).not.toHaveProperty('p115PlaybackAccountId')

    wrapper.unmount()
  })

  it('已绑定分组切回用户个人账号后提交不带绑定', async () => {
    const wrapper = mountView()
    await flushPromises()
    const state = setupStateOf(wrapper)
    state.openEditDialog({
      key: 'VIP',
      name: 'VIP',
      isDefault: false,
      sortOrder: 0,
      p115PlaybackMode: 'system',
      p115PlaybackAccountId: 'p115_a',
      p115PlaybackAccountAlias: '播放小号 A',
      p115TransferHourlyLimit: 5,
      p115TransferDailyLimit: 10,
    })
    state.editForm.p115PlaybackMode = 'personal'

    await state.handleUpdate()

    const payload = vi.mocked(updatePlanGroup).mock.calls[0][1]
    expect(payload.p115PlaybackMode).toBe('personal')
    expect(payload).not.toHaveProperty('p115PlaybackAccountId')

    wrapper.unmount()
  })

  it('编辑绑定账号已停用的分组时保留当前绑定选项，改其他字段仍可保存', async () => {
    vi.mocked(getP115Accounts).mockResolvedValue({
      data: [
        playbackAccount({ id: 'p115_a', alias: '播放小号 A', enabled: false }),
        playbackAccount({ id: 'p115_b', alias: '播放小号 B' }),
      ],
    })
    const wrapper = mountView()
    await flushPromises()
    const state = setupStateOf(wrapper)
    state.openEditDialog({
      key: 'VIP',
      name: 'VIP',
      isDefault: false,
      sortOrder: 0,
      p115PlaybackMode: 'system',
      p115PlaybackAccountId: 'p115_a',
      p115PlaybackAccountAlias: '播放小号 A',
      p115TransferHourlyLimit: 5,
      p115TransferDailyLimit: 10,
    })
    await flushPromises()

    const labels = wrapper.find('[data-test="edit-p115-playback-account"]')
      .findAll('[value]').map(option => option.attributes('label'))
    expect(labels).toEqual(['播放小号 B', '播放小号 A（已停用）'])

    state.editForm.name = 'VIP 改名'
    await state.handleUpdate()
    const payload = vi.mocked(updatePlanGroup).mock.calls[0][1]
    expect(payload.name).toBe('VIP 改名')
    expect(payload).not.toHaveProperty('p115PlaybackAccountId')

    wrapper.unmount()
  })

  it('车主资格默认关闭，可在创建时开启，在编辑时显式关闭，不随无关编辑覆盖', async () => {
    const wrapper = mountView()
    await flushPromises()
    const state = setupStateOf(wrapper)
    expect(state.createForm.p115SeatHostEnabled).toBe(false)
    expect(wrapper.findAll('[aria-label="允许成为 115 车主"]')).toHaveLength(2)
    Object.assign(state.createForm, { key: 'HOST', name: '车主', p115SeatHostEnabled: true })
    await state.handleCreate()
    expect(createPlanGroup).toHaveBeenCalledWith(expect.objectContaining({ p115SeatHostEnabled: true }))
    expect(state.createForm.p115SeatHostEnabled).toBe(false)

    const group: ManagedPlanGroup = {
      key: 'HOST', name: '车主', isDefault: false, sortOrder: 1, p115PlaybackMode: 'system',
      p115PlaybackAccountId: 'p115_a', p115SeatHostEnabled: true, p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10,
    }
    state.openEditDialog(group)
    expect(state.editForm.p115SeatHostEnabled).toBe(true)
    state.editForm.name = '车主分组'
    await state.handleUpdate()
    expect(vi.mocked(updatePlanGroup).mock.calls[0][1]).not.toHaveProperty('p115SeatHostEnabled')
    state.openEditDialog(group)
    state.editForm.p115SeatHostEnabled = false
    await state.handleUpdate()
    expect(updatePlanGroup).toHaveBeenLastCalledWith('HOST', expect.objectContaining({ p115SeatHostEnabled: false }))
    wrapper.unmount()
  })

  it('取消新建后再次打开不会沿用未保存的车主授权', async () => {
    const wrapper = mountView()
    await flushPromises()
    const state = setupStateOf(wrapper)
    state.dialogVisible = true
    await nextTick()
    state.createForm.p115SeatHostEnabled = true
    state.dialogVisible = false
    await nextTick()
    state.dialogVisible = true
    await nextTick()
    expect(state.createForm.p115SeatHostEnabled).toBe(false)
    wrapper.unmount()
  })

  it('列表 115 播放列显示绑定账号别名，未绑定与个人账号分别标出', async () => {
    const rows: ManagedPlanGroup[] = [
      { key: 'BOUND', name: '已绑定', isDefault: false, sortOrder: 0, p115PlaybackMode: 'system', p115PlaybackAccountId: 'p115_a', p115PlaybackAccountAlias: '播放小号 A', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 },
      { key: 'UNBOUND', name: '未绑定', isDefault: false, sortOrder: 1, p115PlaybackMode: 'system', p115PlaybackAccountId: '', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 },
      { key: 'PERSONAL', name: '个人', isDefault: true, sortOrder: 2, p115PlaybackMode: 'personal', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 },
    ]
    vi.mocked(getP115Accounts).mockResolvedValue({ data: [
      playbackAccount({ id: 'p115_a', alias: '播放小号 A' }),
      playbackAccount({ id: 'p115_b', alias: '播放小号 A' }),
    ] })
    const wrapper = mountView(rows, false, '115 播放')
    await flushPromises()

    expect(wrapper.find('[data-group="BOUND"]').text()).toContain('播放小号 A · p115_a')
    expect(wrapper.find('[data-group="UNBOUND"]').text()).toContain('未绑定')
    expect(wrapper.find('[data-group="PERSONAL"]').text()).toContain('用户个人账号')

    wrapper.unmount()
  })

  it('模板中已在 Emby 删除的媒体库不计入勾选，提示将移除，保存只提交仍存在的库', async () => {
    vi.mocked(getAdminMediaLibraries).mockResolvedValue({
      data: [
        { id: 'lib_movie', name: '电影', type: 'Movie' },
        { id: 'lib_series', name: '剧集', type: 'Series' },
      ],
    } as never)
    vi.mocked(getPlanGroupMediaLibraries).mockResolvedValue({
      data: {
        planGroupKey: 'vip',
        planGroupName: 'VIP',
        libraries: [
          { id: 'lib_movie', name: '电影', type: 'Movie' },
          { id: 'lib_deleted', name: '纪录片', type: 'Movie' },
        ],
        libraryCount: 2,
        affectedUserCount: 0,
      },
    } as never)
    vi.mocked(updatePlanGroupMediaLibraries).mockResolvedValueOnce({
      data: { mode: 'deferred', affectedUserCount: 0, outOfSyncUserCount: 0, status: 'synced' },
    } as never)

    const wrapper = mountView()
    await flushPromises()

    await setupStateOf(wrapper).openMediaDialog({
      key: 'vip',
      name: 'VIP',
      description: '',
      isDefault: false,
      sortOrder: 0,
      p115PlaybackMode: 'personal',
      p115TransferHourlyLimit: 5,
      p115TransferDailyLimit: 10,
    })
    await flushPromises()

    expect(setupStateOf(wrapper).selectedLibraryIds).toEqual(['lib_movie'])
    expect(wrapper.text()).toContain('1 个媒体库')
    expect(wrapper.text()).toContain('纪录片 已不在 Emby 中，保存后从模板移除')

    await setupStateOf(wrapper).handleSaveMediaLibraries(false)
    await flushPromises()

    expect(updatePlanGroupMediaLibraries).toHaveBeenCalledWith('vip', ['lib_movie'], false)

    wrapper.unmount()
  })

  it('仅保存媒体库模板时不启动批次轮询并提示待同步用户数', async () => {
    vi.mocked(updatePlanGroupMediaLibraries).mockResolvedValueOnce({
      data: {
        mode: 'deferred',
        affectedUserCount: 3,
        outOfSyncUserCount: 3,
        status: 'out_of_sync',
      },
    })

    const wrapper = mountView()
    await flushPromises()

    setupStateOf(wrapper).selectedGroup = {
      key: 'vip',
      name: 'VIP',
      description: '',
      isDefault: false,
      sortOrder: 0,
      p115PlaybackMode: 'personal',
      p115TransferHourlyLimit: 5,
      p115TransferDailyLimit: 10,
    }
    setupStateOf(wrapper).selectedLibraryIds = ['lib_movie']

    await setupStateOf(wrapper).handleSaveMediaLibraries(false)
    await flushPromises()

    expect(updatePlanGroupMediaLibraries).toHaveBeenCalledWith('vip', ['lib_movie'], false)
    expect(ElMessage.success).toHaveBeenCalledWith('模板已保存，3 个用户待同步')
    expect(wrapper.find('[data-test="sync-batch-card"]').exists()).toBe(false)
    expect(window.localStorage.getItem(SYNC_BATCH_STORAGE_KEY)).toBeNull()

    wrapper.unmount()
  })
})

it('分组保号三项配置随编辑提交', async () => {
 const wrapper=mountView();await flushPromises()
 setupStateOf(wrapper).openEditDialog({key:'VIP',name:'VIP',isDefault:false,sortOrder:0,p115PlaybackMode:'system',p115PlaybackAccountId:'p115_a',p115TransferHourlyLimit:5,p115TransferDailyLimit:10,watchRetentionEnabled:true,watchRetentionDays:14,watchRetentionMinMinutes:90})
 await setupStateOf(wrapper).handleUpdate();await flushPromises()
 expect(updatePlanGroup).toHaveBeenCalledWith('VIP',expect.objectContaining({watchRetentionEnabled:true,watchRetentionDays:14,watchRetentionMinMinutes:90}))
 wrapper.unmount()
})
