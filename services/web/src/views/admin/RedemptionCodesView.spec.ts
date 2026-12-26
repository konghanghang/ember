import { defineComponent, h, reactive } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import RedemptionCodesView from './RedemptionCodesView.vue'
import { deleteRedemptionCode, createRedemptionCode, createRedemptionCodesBatch, getPlanGroups, getRedemptionCodes, updateRedemptionCode } from '@/api/admin'
import type { RedemptionCode } from '@/types/api'

const viewer = reactive({
 isAdmin: true,
 permissions: [] as string[],
 can(permission: string): boolean { return this.isAdmin || this.permissions.includes(permission) },
})
vi.mock('@/store/auth', () => ({ useAuthStore: () => viewer }))
vi.mock('@/api/admin', () => ({ createRedemptionCode: vi.fn(), createRedemptionCodesBatch: vi.fn(), updateRedemptionCode: vi.fn(), deleteRedemptionCode: vi.fn(), getPlanGroups: vi.fn(), getRedemptionCodes: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessage: { success: vi.fn(), warning: vi.fn() }, ElMessageBox: { confirm: vi.fn() } }))
const passthrough = defineComponent({ setup(_, { slots }) { return () => h('div', [slots.default?.(), slots.actions?.()]) } })
type Form = { count: number; validityType: 'duration' | 'permanent'; defaultDays: number; registrationPlanGroup: string }
type Page = { form: Form; editForm: Form; openCreateDialog: () => void; openEditDialog: (row: RedemptionCode) => void; handleCreate: () => Promise<void>; handleUpdate: () => Promise<void> }

/** Exercise the real page submission with API fakes and lightweight form containers. */
async function mountView() {
 const wrapper = shallowMount(RedemptionCodesView, { global: { directives: { loading: () => {} }, stubs: {
 EmberFormDialog: passthrough, EmberTableCard: passthrough, EmberPageHeaderCard: passthrough,
 'el-form': passthrough, 'el-form-item': passthrough,
 'el-table-column': defineComponent({
  inheritAttrs: false,
  props: { label: String },
  setup(props, { slots }) {
   return () => props.label === '兑换码' ? slots.default?.({ row: { id: 'internal-id', code: 'example' } }) : null
  }
 }),
 ...Object.fromEntries(['icon','option','switch','tag','pagination','input','input-number','select','date-picker','progress'].map(name => [`el-${name}`, true]))
 } } })
 await flushPromises()
 return wrapper
}

describe('兑换码权益类型', () => {
 beforeEach(() => {
  vi.clearAllMocks()
  viewer.isAdmin = true
  viewer.permissions = ['billing.code.read', 'billing.code.create', 'billing.group.read']
  vi.mocked(getPlanGroups).mockResolvedValue({ data: [{ key: 'BASE', name: '基础组', isDefault: true }] } as never)
  vi.mocked(getRedemptionCodes).mockResolvedValue({ data: [], total: 0, page: 1, pageSize: 10, totalPages: 0 })
  vi.mocked(createRedemptionCodesBatch).mockResolvedValue({ data: [], count: 2 })
 })
 it('超级管理员可从列表取得审计所需的内部 ID', async () => {
  const w = await mountView()
  expect(w.text()).toContain('internal-id')
  w.unmount()
 })
 it('运营可单个或批量生成永久码，不能编辑删除，撤权后禁止继续生成', async () => {
  viewer.isAdmin = false
  const w = await mountView()
  const vm = w.vm as unknown as Page & { handleDelete(id: string): Promise<void> }
  expect(w.text()).toContain('生成兑换码')
  expect(w.text()).toContain('example')
  expect(w.text()).not.toContain('internal-id')
  expect(w.find('[label="操作"]').exists()).toBe(false)
  vm.openCreateDialog()
  vm.form.validityType = 'permanent'
  await vm.handleCreate()
  expect(createRedemptionCode).toHaveBeenCalledWith(expect.objectContaining({ validityType: 'permanent' }))
  vm.form.count = 2
  vm.form.validityType = 'permanent'
  await vm.handleCreate()
  expect(createRedemptionCodesBatch).toHaveBeenCalledWith(expect.objectContaining({ count: 2, validityType: 'permanent' }))
  vm.openEditDialog({ id: 'code1', maxUses: 1, usedCount: 0, validityType: 'permanent' } as RedemptionCode)
  await vm.handleUpdate()
  await vm.handleDelete('code1')
  expect(updateRedemptionCode).not.toHaveBeenCalled()
  expect(deleteRedemptionCode).not.toHaveBeenCalled()
  viewer.permissions = ['billing.code.read', 'billing.group.read']
  await flushPromises()
  expect(w.text()).not.toContain('生成兑换码')
  await vm.handleCreate()
  expect(createRedemptionCode).toHaveBeenCalledTimes(1)
  w.unmount()
 })
 it('默认按天并保留30天，永久类型清除请求中的残留天数', async () => {
  const w = await mountView(); const vm = w.vm as unknown as Page
  vm.openCreateDialog()
  await vm.handleCreate()
  expect(createRedemptionCode).toHaveBeenCalledWith(expect.objectContaining({ validityType: 'duration', defaultDays: 30 }))
  vm.form.validityType = 'permanent'; vm.form.defaultDays = 90
  await vm.handleCreate()
  expect(createRedemptionCode).toHaveBeenLastCalledWith(expect.objectContaining({ validityType: 'permanent', defaultDays: 0, registrationPlanGroup: 'BASE' }))
  w.unmount()
 })
 it('批量永久码同样提交永久权益，按天不接受0天', async () => {
  const w = await mountView(); const vm = w.vm as unknown as Page
  vm.openCreateDialog(); vm.form.defaultDays = 0
  await vm.handleCreate()
  expect(createRedemptionCode).not.toHaveBeenCalled()
  vm.form.count = 2; vm.form.validityType = 'permanent'
  await vm.handleCreate()
  expect(createRedemptionCodesBatch).toHaveBeenCalledWith(expect.objectContaining({ count: 2, validityType: 'permanent', defaultDays: 0 }))
  w.unmount()
 })
 it('编辑读取永久类型并支持改为按天，不混淆兑换截止时间', async () => {
  const w = await mountView(); const vm = w.vm as unknown as Page
  vm.openEditDialog({ id: 'code1', maxUses: 2, usedCount: 0, validityType: 'permanent', defaultDays: 0, registrationPlanGroup: 'BASE', expiresAt: null } as RedemptionCode)
  expect(vm.editForm.validityType).toBe('permanent')
  await vm.handleUpdate()
  expect(updateRedemptionCode).toHaveBeenCalledWith('code1', expect.objectContaining({ validityType: 'permanent', defaultDays: 0, expiresAt: null }))
  vm.editForm.validityType = 'duration'; vm.editForm.defaultDays = 60
  await vm.handleUpdate()
  expect(updateRedemptionCode).toHaveBeenLastCalledWith('code1', expect.objectContaining({ validityType: 'duration', defaultDays: 60 }))
  w.unmount()
 })

 it('较早发出的列表请求后返回时不覆盖最新结果', async () => {
   const w = await mountView()
   const vm = w.vm as unknown as { fetchData: () => Promise<void>; tableData: Array<{ id: string }>; loading: boolean }
   let finishSlow: (value: never) => void = () => {}
   vi.mocked(getRedemptionCodes)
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
