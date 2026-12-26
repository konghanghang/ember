import { defineComponent, h, inject, provide, type ComponentPublicInstance, type PropType } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ElMessage, ElMessageBox } from 'element-plus'

import { createPinia, setActivePinia } from 'pinia'
import { useUserStore } from '@/store/user'
import UsersView from './UsersView.vue'
import UserEntitlementsPanel from '@/components/billing/UserEntitlementsPanel.vue'
import {
  applyAdminUserCurrentPolicySync,
  applyPlanGroupMediaLibrarySync,
  getAdminMediaLibraries,
  getPlanGroups,
  getUsers,
  previewPlanGroupMediaLibrarySync,
  resetUserPassword,
  setUserOperator,
  toggleUserStatus,
  updateAdminUser
} from '@/api/admin'
import { getEntitlements } from '@/api/entitlements'
import type { UserInfo } from '@/types/api'

vi.mock('@/api/entitlements', () => ({ getEntitlements: vi.fn() }))

vi.mock('@/api/admin', () => ({
  applyAdminUserCurrentPolicySync: vi.fn(),
  applyPlanGroupMediaLibrarySync: vi.fn(),
  clearAdminUserMediaLibraryPreferences: vi.fn(),
  createAdminUser: vi.fn(),
  deleteUser: vi.fn(),
  extendUserExpiry: vi.fn(),
  getAdminMediaLibraries: vi.fn(),
  getPlanGroups: vi.fn(),
  getUsers: vi.fn(),
  previewPlanGroupMediaLibrarySync: vi.fn(),
  resetUserPassword: vi.fn(),
  syncAdminUserMediaLibraryPreferences: vi.fn(),
  setUserOperator: vi.fn(),
  toggleUserStatus: vi.fn(),
  updateAdminUser: vi.fn(),
  updateAdminUserEmbyAccess: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: {
    success: vi.fn(),
    warning: vi.fn(),
  },
  ElMessageBox: {
    alert: vi.fn(),
    confirm: vi.fn(),
    prompt: vi.fn(),
  },
}))

const routerPush = vi.hoisted(() => vi.fn())

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: routerPush,
  }),
}))

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', slots.default?.())
  },
})

const emptyStub = defineComponent({
  setup() {
    return () => null
  },
})

const userRowsKey = Symbol('user-rows')

/** 将接口加载的表格数据提供给行操作列。 */
const rowActionsTableStub = defineComponent({
  props: { data: { type: Array as PropType<UserInfo[]>, default: () => [] } },
  setup(props, { slots }) {
    provide(userRowsKey, () => props.data)
    return () => h('div', slots.default?.())
  },
})

/** 只渲染操作列的真实行插槽，覆盖角色相关入口。 */
const rowActionsColumnStub = defineComponent({
  props: { label: String },
  setup(props, { slots }) {
    const rows = inject<() => UserInfo[]>(userRowsKey, () => [])
    return () => props.label === '操作'
      ? h('div', rows().map(row => h('div', { 'data-user-id': row.id }, slots.default?.({ row }))))
      : null
  },
})

/** 仅展示已打开的弹窗，并保留表单和提交按钮。 */
const activeFormDialogStub = defineComponent({
  props: { modelValue: Boolean, title: String },
  setup(props, { slots }) {
    return () => props.modelValue
      ? h('section', { 'data-dialog': props.title }, [slots.default?.(), slots.footer?.()])
      : null
  },
})

/** 将输入操作传给表单模型，以验证邮箱清空后的提交校验。 */
const formInputStub = defineComponent({
  props: { modelValue: String },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () => h('input', {
      value: props.modelValue,
      onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
    })
  },
})

function createUser(overrides: Partial<UserInfo> = {}): UserInfo {
  return {
    id: 'user_1',
    username: 'alice',
    role: 'user',
    email: 'alice@example.com',
    embyId: 'emby_1',
    embyAccessDisabled: false,
    embyDisabled: true,
    isExpired: false,
    expiresAt: '2099-01-01T00:00:00Z',
    isActive: true,
    createdAt: '2026-05-30T00:00:00Z',
    ...overrides,
  }
}

/** 按需渲染表格行和弹窗，验证实际点击与表单提交。 */
async function mountView(renderRowActions = false) {
  const wrapper = shallowMount(UsersView, {
    global: {
      directives: {
        loading: {
          mounted() {},
          updated() {},
        },
      },
      stubs: {
        DefaultAvatar: emptyStub,
        EmberDateField: passthroughStub,
        EmberFilterPanel: passthroughStub,
        EmberFormDialog: renderRowActions ? activeFormDialogStub : passthroughStub,
        EmberPageHeaderCard: passthroughStub,
        EmberSearchInput: passthroughStub,
        EmberSelectField: passthroughStub,
        EmberTableCard: renderRowActions ? rowActionsTableStub : passthroughStub,
        'el-date-picker': emptyStub,
        'el-dropdown': defineComponent({ setup: (_, { slots }) => () => h('div', [slots.default?.(), slots.dropdown?.()]) }),
        'el-dropdown-item': passthroughStub,
        'el-dropdown-menu': passthroughStub,
        'el-form': passthroughStub,
        'el-form-item': passthroughStub,
        'el-icon': passthroughStub,
        'el-checkbox': emptyStub,
        'el-input': renderRowActions ? formInputStub : emptyStub,
        'el-input-number': emptyStub,
        'el-option': emptyStub,
        'el-pagination': emptyStub,
        'el-select': passthroughStub,
        'el-switch': emptyStub,
        'el-table-column': renderRowActions ? rowActionsColumnStub : emptyStub,
        'el-tag': passthroughStub,
        'el-tooltip': passthroughStub,
      },
    },
  })
  await flushPromises()
  return wrapper
}

describe('UsersView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
    useUserStore().setProfile(createUser({ role: 'admin', id: 'admin' }))
    vi.mocked(getEntitlements).mockResolvedValue({ data: [], businessTimezone: 'Asia/Shanghai' })
    vi.mocked(getPlanGroups).mockResolvedValue({ data: [] })
    vi.mocked(getAdminMediaLibraries).mockResolvedValue({ data: [] })
    vi.mocked(getUsers).mockResolvedValue({
      data: [],
      total: 0,
      page: 1,
      pageSize: 10,
    })
  })

  it.each(['alice@example.com', ''])('管理员从编辑入口换组只提交所属分组，不修改权益期限，原邮箱：%s', async (email) => {
    const admin = createUser({ id: 'admin_1', role: 'admin', email, planGroup: 'DEFAULT', effectivePlanGroup: 'DEFAULT' })
    vi.mocked(getUsers).mockResolvedValue({ data: [admin], total: 1, page: 1, pageSize: 10 })
    vi.mocked(getPlanGroups).mockResolvedValue({ data: [
      { key: 'DEFAULT', name: '默认分组', isDefault: true, sortOrder: 0, p115PlaybackMode: 'personal', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 },
      { key: 'SYSTEM', name: '共享播放组', isDefault: false, sortOrder: 1, p115PlaybackMode: 'system', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 },
    ] })
    vi.mocked(updateAdminUser).mockResolvedValue({ ...admin, planGroup: 'SYSTEM', effectivePlanGroup: 'SYSTEM' })
    const wrapper = await mountView(true)

    await wrapper.get('[data-user-id="admin_1"] button[aria-label="编辑信息"]').trigger('click')
    const dialog = wrapper.get('[data-dialog="编辑用户"]')
    const groupField = dialog.find('[label="分组"]')
    expect(groupField.exists()).toBe(true)
    expect(dialog.find('[label="当前分组有效期"]').exists()).toBe(false)
    expect(getEntitlements).not.toHaveBeenCalled()

    groupField.findComponent<ComponentPublicInstance>('.form-select').vm.$emit('update:modelValue', 'SYSTEM')
    await flushPromises()
    const saveButton = dialog.findAll('button').find(button => button.text() === '保存更改')
    expect(saveButton).toBeDefined()
    await saveButton!.trigger('click')
    await flushPromises()

    expect(updateAdminUser).toHaveBeenCalledExactlyOnceWith('admin_1', { planGroup: 'SYSTEM' })
    expect(wrapper.find('[data-dialog="编辑用户"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it.each([
    { role: 'admin' as const, originalEmail: 'alice@example.com' },
    { role: 'user' as const, originalEmail: 'alice@example.com' },
    { role: 'user' as const, originalEmail: '' },
  ])('空邮箱仍拒绝提交：$role 原邮箱 $originalEmail', async ({ role, originalEmail }) => {
    const user = createUser({ role, email: originalEmail, planGroup: 'DEFAULT', effectivePlanGroup: 'DEFAULT' })
    vi.mocked(getUsers).mockResolvedValue({ data: [user], total: 1, page: 1, pageSize: 10 })
    const wrapper = await mountView(true)

    await wrapper.get('[data-user-id="user_1"] button[aria-label="编辑信息"]').trigger('click')
    await flushPromises()
    const dialog = wrapper.get('[data-dialog="编辑用户"]')
    dialog.find('[label="分组"]').findComponent<ComponentPublicInstance>('.form-select').vm.$emit('update:modelValue', 'SYSTEM')
    await dialog.get('[label="电子邮箱"] input').setValue('')
    await dialog.findAll('button').find(button => button.text() === '保存更改')!.trigger('click')
    await flushPromises()

    expect(updateAdminUser).not.toHaveBeenCalled()
    expect(ElMessage.warning).toHaveBeenCalledWith('邮箱不能为空')
    expect(wrapper.find('[data-dialog="编辑用户"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('管理员隐藏权益入口，普通用户仍可从行操作打开权益弹窗', async () => {
    const admin = createUser({ id: 'admin_1', role: 'admin' })
    const user = createUser({ id: 'user_1', role: 'user', planGroup: 'DEFAULT' })
    vi.mocked(getUsers).mockResolvedValue({ data: [admin, user], total: 2, page: 1, pageSize: 10 })
    const wrapper = await mountView(true)

    const adminActions = wrapper.get('[data-user-id="admin_1"]')
    expect(adminActions.findAll('button').some(button => button.text() === '权益')).toBe(false)
    const entitlementButton = wrapper.get('[data-user-id="user_1"]').findAll('button').find(button => button.text() === '权益')
    expect(entitlementButton).toBeDefined()
    await entitlementButton!.trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-dialog="管理用户权益"]').exists()).toBe(true)
    expect(wrapper.findComponent(UserEntitlementsPanel).props('userId')).toBe('user_1')
    wrapper.unmount()
  })

  it('权益保存后刷新打开的弹窗当前分组，无需关闭重开', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { entitlementUser: UserInfo | null }
    vm.entitlementUser = createUser({ planGroup: 'BASE' })
    await flushPromises()
    const panel = wrapper.findComponent(UserEntitlementsPanel)
    expect(panel.props('currentGroup')).toBe('BASE')
    vi.mocked(getUsers).mockResolvedValueOnce({ data: [createUser({ planGroup: 'PLUS' })], total: 1, page: 1, pageSize: 10 })

    panel.vm.$emit('changed')
    await flushPromises()

    expect(wrapper.findComponent(UserEntitlementsPanel).props('currentGroup')).toBe('PLUS')
    wrapper.unmount()
  })

  it('权益变更后用户不再匹配当前筛选时关闭旧弹窗', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { entitlementUser: UserInfo | null }
    vm.entitlementUser = createUser({ planGroup: 'BASE' })
    await flushPromises()

    wrapper.findComponent(UserEntitlementsPanel).vm.$emit('changed')
    await flushPromises()

    expect(vm.entitlementUser).toBeNull()
    expect(wrapper.findComponent(UserEntitlementsPanel).exists()).toBe(false)
    wrapper.unmount()
  })

  it('不会把 Ember 本地账号禁用解释成 Emby 禁用来源', async () => {
    const wrapper = await mountView()

    const status = (wrapper.vm as unknown as {
      getEmbyStatus: (row: UserInfo) => { reason: string; text: string }
    }).getEmbyStatus(createUser({ isActive: false }))

    expect(status.text).toBe('禁用')
    expect(status.reason).toBe('手动/异常禁用')
  })

  it('Emby 禁用原因优先按管理员禁用和过期解释', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as {
      getEmbyStatus: (row: UserInfo) => { reason: string; text: string }
    }

    expect(vm.getEmbyStatus(createUser({
      embyAccessDisabled: true,
      isActive: false,
    })).reason).toBe('管理员禁用')

    expect(vm.getEmbyStatus(createUser({
      isActive: false,
      isExpired: true,
    })).reason).toBe('过期封禁')
  })

  it('切换每页条数时重置到第 1 页再请求', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as {
      queryParams: { page: number; pageSize: number }
      handlePageSizeChange: (size: number) => void
    }

    vm.queryParams.page = 5
    vm.handlePageSizeChange(50)
    await flushPromises()

    expect(vm.queryParams.page).toBe(1)
    expect(vm.queryParams.pageSize).toBe(50)
    expect(getUsers).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, pageSize: 50 }))
  })

  it('持有权益组独立筛选并重置页码，重置清空两个分组条件', async () => {
    const wrapper = await mountView()
    const field = wrapper.find('[label="持有权益组"]')
    expect(field.exists()).toBe(true)
    expect(wrapper.find('[label="当前分组"]').exists()).toBe(true)
    const vm = wrapper.vm as unknown as {
      queryParams: { page: number; planGroup: string; entitlementGroup: string }
      handleFilterChange: () => void
      handleResetFilters: () => void
      selectedFilterPlanGroup: unknown
    }
    vm.queryParams.page = 3
    vm.queryParams.entitlementGroup = 'SECOND'
    vm.handleFilterChange()
    await flushPromises()
    expect(getUsers).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, planGroup: '', entitlementGroup: 'SECOND' }))
    expect(vm.selectedFilterPlanGroup).toBeNull()
    vm.queryParams.planGroup = 'DEFAULT'
    vm.handleFilterChange()
    await flushPromises()
    expect(getUsers).toHaveBeenLastCalledWith(expect.objectContaining({ planGroup: 'DEFAULT', entitlementGroup: 'SECOND' }))
    vm.handleResetFilters()
    await flushPromises()
    expect(getUsers).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, planGroup: '', entitlementGroup: '' }))
    wrapper.unmount()
  })

  it('同步批次入口跳到计费中心的套餐分组并保留批次 ID', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as {
      handleViewPolicySyncBatch: (row: UserInfo) => void
    }

    vm.handleViewPolicySyncBatch(createUser({ policySyncBatchId: 'batch_1' }))

    expect(routerPush).toHaveBeenCalledWith({
      name: 'console-billing',
      query: {
        tab: 'groups',
        syncBatchId: 'batch_1',
      },
    })
  })

  it('编辑用户时非法到期时间按无到期时间处理，不抛 RangeError', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as {
      editExpiryAction: string; editForm: { expiresAt: string | null }
      handleOpenEdit: (row: UserInfo) => void
    }

    expect(() => vm.handleOpenEdit(createUser({ expiresAt: 'not-a-date' }))).not.toThrow()
    expect(vm.editForm.expiresAt).toBeNull()
    expect(vm.editExpiryAction).toBe('keep')
  })

  it('编辑账号状态时在编辑弹窗中填写并提交原因', async () => {
    vi.mocked(updateAdminUser).mockResolvedValue(createUser({ isActive: false }))
    const wrapper = await mountView(true)
    const vm = wrapper.vm as unknown as {
      editForm: { isActive: boolean }
      handleOpenEdit: (row: UserInfo) => Promise<void>
      handleUpdateUser: () => Promise<void>
    }
    await vm.handleOpenEdit(createUser({ isActive: true }))
    vm.editForm.isActive = false
    await flushPromises()
    await vm.handleUpdateUser()
    expect(updateAdminUser).not.toHaveBeenCalled()
    await wrapper.get('[data-dialog="编辑用户"] input[placeholder="填写账号状态变更原因"]').setValue('违规共享')
    await vm.handleUpdateUser()
    expect(updateAdminUser).toHaveBeenCalledWith('user_1', { isActive: false, reason: '违规共享' })
  })

  it('编辑用户时只提交实际变更字段', async () => {
    vi.mocked(updateAdminUser).mockResolvedValue(createUser())
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as {
      editForm: { email: string }
      handleOpenEdit: (row: UserInfo) => void
      handleUpdateUser: () => Promise<void>
    }

    vm.handleOpenEdit(createUser({
      email: 'alice@example.com',
      planGroup: 'VIP',
      effectivePlanGroup: 'VIP',
      expiresAt: '2099-01-01T00:00:00Z',
      isActive: false,
    }))
    vm.editForm.email = 'alice.new@example.com'

    await vm.handleUpdateUser()
    await flushPromises()

    expect(updateAdminUser).toHaveBeenCalledWith('user_1', {
      email: 'alice.new@example.com',
    })
  })

  it('换组冲突保留编辑内容，不向 Vue 事件处理器抛出已提示的错误', async () => {
    vi.mocked(updateAdminUser).mockRejectedValueOnce(new Error('target group already owned'))
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { editForm: { planGroup: string }; editDialogVisible: boolean; savingUser: boolean; handleOpenEdit: (row: UserInfo) => void; handleUpdateUser: () => Promise<void> }
    vm.handleOpenEdit(createUser({ planGroup: 'FIRST', effectivePlanGroup: 'FIRST' }))
    vm.editForm.planGroup = 'DEFAULT'
    await expect(vm.handleUpdateUser()).resolves.toBeUndefined()
    expect(vm.editDialogVisible).toBe(true)
    expect(vm.editForm.planGroup).toBe('DEFAULT')
    expect(vm.savingUser).toBe(false)
    wrapper.unmount()
  })

  it.each(['2099-01-01T00:00:00Z', '2020-01-01T00:00:00Z', undefined])('编辑分组不发送或重算期限：%s', async (expiresAt) => {
    vi.mocked(updateAdminUser).mockResolvedValue(createUser())
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { editForm: { planGroup: string }; handleOpenEdit: (row: UserInfo) => void; handleUpdateUser: () => Promise<void> }
    vm.handleOpenEdit(createUser({ planGroup: 'FIRST', effectivePlanGroup: 'FIRST', expiresAt }))
    vm.editForm.planGroup = 'DEFAULT'
    await vm.handleUpdateUser()
    expect(updateAdminUser).toHaveBeenCalledWith('user_1', { planGroup: 'DEFAULT' })
    wrapper.unmount()
  })

  it('编辑当前分组可设永久和业务时区的指定到期时间', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { editExpiryAction: string; editForm: { expiresAt: string | null }; handleOpenEdit: (row: UserInfo) => Promise<void>; handleUpdateUser: () => Promise<void> }
    await vm.handleOpenEdit(createUser({ planGroup: 'VIP', expiresAt: '2099-01-01T00:00:00Z' }))
    expect(vm.editForm.expiresAt).toBe('2099-01-01 08:00:00')
    vm.editExpiryAction = 'permanent'
    await vm.handleUpdateUser()
    expect(updateAdminUser).toHaveBeenLastCalledWith('user_1', { clearExpiresAt: true })
    await vm.handleOpenEdit(createUser({ planGroup: 'VIP', expiresAt: undefined }))
    vm.editExpiryAction = 'set'; vm.editForm.expiresAt = '2099-02-01 12:00:00'
    await vm.handleUpdateUser()
    expect(updateAdminUser).toHaveBeenLastCalledWith('user_1', { expiresAt: '2099-02-01 12:00:00' })
    wrapper.unmount()
  })

  it('日期未填写或同时换组改期限时不提交，避免误覆盖其他组', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { editExpiryAction: string; editForm: { expiresAt: string | null; planGroup: string }; handleOpenEdit: (row: UserInfo) => Promise<void>; handleUpdateUser: () => Promise<void> }
    await vm.handleOpenEdit(createUser({ planGroup: 'VIP' }))
    vm.editExpiryAction = 'set'; vm.editForm.expiresAt = null
    await vm.handleUpdateUser()
    expect(updateAdminUser).not.toHaveBeenCalled()
    vm.editExpiryAction = 'permanent'; vm.editForm.planGroup = 'BASE'
    await vm.handleUpdateUser()
    expect(updateAdminUser).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('编辑默认保持期限不变，延期与资料一次提交，失败重试不更换操作号', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { editExpiryAction: string; editExtendDays: number; editForm: { email: string }; handleOpenEdit: (row: UserInfo) => Promise<void>; handleUpdateUser: () => Promise<void> }
    await vm.handleOpenEdit(createUser({ planGroup: 'VIP' }))
    expect(vm.editExpiryAction).toBe('keep')
    expect(wrapper.find('[aria-label="延长有效期"]').exists()).toBe(false)
    vm.editForm.email = 'changed@example.com'
    vm.editExpiryAction = 'extend'; vm.editExtendDays = 45
    vi.mocked(updateAdminUser).mockRejectedValueOnce(new Error('response lost'))
    await vm.handleUpdateUser()
    const first = vi.mocked(updateAdminUser).mock.calls[0]![1]
    expect(first).toEqual({ email: 'changed@example.com', extendDays: 45, operationId: expect.any(String) })
    await vm.handleUpdateUser()
    expect(updateAdminUser).toHaveBeenLastCalledWith('user_1', first)
    wrapper.unmount()
  })

  it('延期天数无效不提交，重新打开恢复保持不变', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { editExpiryAction: string; editExtendDays: number; handleOpenEdit: (row: UserInfo) => Promise<void>; handleUpdateUser: () => Promise<void> }
    await vm.handleOpenEdit(createUser({ planGroup: 'VIP' }))
    vm.editExpiryAction = 'extend'; vm.editExtendDays = 0
    await vm.handleUpdateUser()
    expect(updateAdminUser).not.toHaveBeenCalled()
    await vm.handleOpenEdit(createUser({ planGroup: 'VIP' }))
    expect(vm.editExpiryAction).toBe('keep')
    wrapper.unmount()
  })

  it('历史同步不一致时提交模板集合和偏好用户', async () => {
    vi.mocked(getPlanGroups).mockResolvedValue({
      data: [{
        key: 'VIP',
        name: 'VIP',
        isDefault: false,
        sortOrder: 1,
        p115PlaybackMode: 'personal',
        p115TransferHourlyLimit: 5,
        p115TransferDailyLimit: 10,
      }],
    })
    vi.mocked(getAdminMediaLibraries).mockResolvedValue({
      data: [
        { id: 'lib_a', name: '电影', type: 'Movie' },
        { id: 'lib_b', name: '剧集', type: 'Series' },
        { id: 'personal', name: '个人限定', type: 'Movies' },
      ],
    })
    vi.mocked(previewPlanGroupMediaLibrarySync).mockResolvedValue({
      data: {
        planGroupKey: 'VIP',
        totalUsers: 2,
        scannedUsers: 2,
        consistent: false,
        candidates: [
          {
            libraryIds: ['lib_a'],
            libraries: [{ id: 'lib_a', name: '电影', type: 'Movie' }],
            userCount: 1,
            sourceUserIds: ['user_1'],
          },
          {
            libraryIds: ['lib_b'],
            libraries: [{ id: 'lib_b', name: '剧集', type: 'Series' }],
            userCount: 1,
            sourceUserIds: ['user_2'],
          },
        ],
        differenceUsers: [
          {
            userId: 'user_1',
            username: 'alice',
            embyId: 'emby_1',
            libraryIds: ['lib_a'],
            libraries: [{ id: 'lib_a', name: '电影', type: 'Movie' }],
          },
          {
            userId: 'user_2',
            username: 'bob',
            embyId: 'emby_2',
            libraryIds: ['lib_b'],
            libraries: [{ id: 'lib_b', name: '剧集', type: 'Series' }],
          },
        ],
        failedItems: [],
        excludedLibraryIds: ['personal'],
      },
    })
    vi.mocked(applyPlanGroupMediaLibrarySync).mockResolvedValue({
      data: {
        batchId: 'batch_1',
        affectedUserCount: 2,
        status: 'pending',
      },
    })

    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as {
      queryParams: { planGroup: string }
      syncLibraryOptions: { id: string }[]
      selectedSyncLibraryIds: string[]
      selectedPreferenceUserIds: string[]
      handleSyncHistoryLibraries: () => Promise<void>
      handleApplyHistoryLibraries: () => Promise<void>
    }

    vm.queryParams.planGroup = 'VIP'
    await vm.handleSyncHistoryLibraries()

    expect(wrapper.text()).toContain('已排除 1 个仅个人解锁的媒体库')
    expect(vm.syncLibraryOptions.map(option => option.id)).not.toContain('personal')
    expect(vm.selectedSyncLibraryIds).toEqual(['lib_a'])
    expect(vm.selectedPreferenceUserIds).toEqual(['user_2'])

    await vm.handleApplyHistoryLibraries()

    expect(applyPlanGroupMediaLibrarySync).toHaveBeenCalledWith('VIP', {
      libraryIds: ['lib_a'],
      preferenceUserIds: ['user_2'],
    })
  })

  it('管理员可以对单个用户触发同步到 Emby', async () => {
    vi.mocked(applyAdminUserCurrentPolicySync).mockResolvedValue({ data: createUser() })

    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as {
      handleApplyCurrentPolicySync: (row: UserInfo) => Promise<void>
    }

    await vm.handleApplyCurrentPolicySync(createUser({
      policySyncStatus: 'out_of_sync',
    }))
    await flushPromises()

    expect(applyAdminUserCurrentPolicySync).toHaveBeenCalledWith('user_1')
  })

  it('重置为随机密码时请求成功后才展示密码', async () => {
    vi.mocked(ElMessageBox.prompt).mockResolvedValue({ value: '', action: 'confirm' } as never)
    vi.mocked(ElMessageBox.alert).mockClear()
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { handleResetPassword: (row: UserInfo) => Promise<void> }

    vi.mocked(resetUserPassword).mockReset().mockRejectedValueOnce(new Error('failed'))
    await vm.handleResetPassword(createUser())
    expect(resetUserPassword).toHaveBeenCalledTimes(1)
    expect(ElMessageBox.alert).not.toHaveBeenCalled()

    vi.mocked(resetUserPassword).mockResolvedValueOnce(undefined as never)
    await vm.handleResetPassword(createUser())
    const password = vi.mocked(resetUserPassword).mock.calls[1][1]
    expect(password).toHaveLength(16)
    expect(ElMessageBox.alert).toHaveBeenCalledWith(`已生成随机密码: ${password}`, '提示')
  })

  it('运营仅可对普通用户执行已授权操作，其他身份操作受保护', async () => {
    useUserStore().setProfile(createUser({ id: 'op', isOperator: true, permissions: ['user.toggle', 'billing.payment.lookup'] }))
    const data = [createUser(), createUser({ id: 'admin', role: 'admin' }), createUser({ id: 'op2', isOperator: true })]
    vi.mocked(getUsers).mockResolvedValue({ data, total: 3, page: 1, pageSize: 10 })
    const wrapper = await mountView(true)
    expect(wrapper.get('[data-user-id="user_1"]').text()).toContain('禁用账号')
    for (const id of ['admin', 'op2']) {
      const row = wrapper.get('[data-user-id="' + id + '"]')
      expect(row.text()).not.toContain('支付记录')
      expect(row.find('[aria-label="更多操作"]').exists()).toBe(false)
      expect(row.text()).not.toContain('禁用账号')
    }
    await wrapper.get('[data-user-id="user_1"] button').trigger('click')
    expect(wrapper.getComponent(UserEntitlementsPanel).props('readonly')).toBe(true)
    expect(wrapper.text()).not.toContain('重置密码')
    expect(wrapper.find('[aria-label="编辑信息"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('运营可以查看管理人员脱敏详情，Emby 已绑定时无需原始标识', async () => {
    useUserStore().setProfile(createUser({ id: 'op', isOperator: true, permissions: ['user.read'] }))
    const admin = createUser({ id: 'owner', role: 'admin', email: 'a***@example.com', telegramIdMasked: '123***456', embyId: undefined, embyBound: true })
    vi.mocked(getUsers).mockResolvedValue({ data: [admin], total: 1, page: 1, pageSize: 10 })
    const wrapper = await mountView(true)
    const button = wrapper.findAll('button').find(item => item.text() === '详情')
    await button!.trigger('click')
    const details = wrapper.get('[data-dialog="用户详情"]')
    expect(details.text()).toContain('123***456')
    expect(details.text()).toContain('a***@example.com')
    expect(details.text()).not.toContain('未关联')
    wrapper.unmount()
  })

  it('超级管理员撤销运营需确认独立审批资格，提交明确的目标状态', async () => {
    vi.mocked(getUsers).mockResolvedValue({ data: [createUser({ isOperator: true, hasIndependentApproval: true, telegramId: 12 })], total: 1, page: 1, pageSize: 10 })
    vi.mocked(ElMessageBox.confirm).mockResolvedValue('confirm' as never)
    const wrapper = await mountView(true)
    const action = wrapper.findAll('[data-user-id] div').find(el => el.text() === '撤销运营管理员')
    await action!.trigger('click')
    await flushPromises()
    expect(ElMessageBox.confirm).toHaveBeenCalledWith(expect.stringContaining('独立审批'), expect.any(String), expect.anything())
    expect(setUserOperator).toHaveBeenCalledWith('user_1', false)
    wrapper.unmount()
  })

  it('账号状态切换进行中时忽略同一用户的再次点击', async () => {
    let finish: () => void = () => {}
    vi.mocked(ElMessageBox.prompt).mockResolvedValue({ value: '  用户申诉  ', action: 'confirm' } as never)
    vi.mocked(toggleUserStatus).mockReset()
      .mockImplementationOnce(() => new Promise<never>((resolve) => { finish = () => resolve(undefined as never) }))
      .mockResolvedValue(undefined as never)
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { handleToggle: (row: UserInfo) => Promise<void> }

    const first = vm.handleToggle(createUser())
    await vm.handleToggle(createUser())
    await flushPromises()
    expect(toggleUserStatus).toHaveBeenCalledWith('user_1', '用户申诉')
    expect(toggleUserStatus).toHaveBeenCalledTimes(1)

    finish()
    await first
    await vm.handleToggle(createUser())
    expect(toggleUserStatus).toHaveBeenCalledTimes(2)
  })

  it('较早发出的列表请求后返回时不覆盖最新结果', async () => {
    const wrapper = await mountView()
    const vm = wrapper.vm as unknown as { fetchData: () => Promise<void>; tableData: Array<{ id: string }>; loading: boolean }
    let finishSlow: (value: never) => void = () => {}
    vi.mocked(getUsers)
      .mockImplementationOnce(() => new Promise<never>((resolve) => { finishSlow = resolve }))
      .mockResolvedValueOnce({ data: [{ id: 'fresh' }], total: 1, page: 1, pageSize: 10, totalPages: 1 } as never)

    const slow = vm.fetchData()
    await vm.fetchData()
    expect(vm.tableData.map(item => item.id)).toEqual(['fresh'])
    expect(vm.loading).toBe(false)

    finishSlow({ data: [{ id: 'stale' }], total: 1, page: 1, pageSize: 10, totalPages: 1 } as never)
    await slow
    expect(vm.tableData.map(item => item.id)).toEqual(['fresh'])
    expect(vm.loading).toBe(false)
  })
})
