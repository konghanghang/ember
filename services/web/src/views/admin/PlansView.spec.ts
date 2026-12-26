import { defineComponent, h } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import PlansView from './PlansView.vue'
import PlanBenefitsEditor from '@/components/billing/PlanBenefitsEditor.vue'
import { createPlan, getPlanGroups, getPlans, updatePlan } from '@/api/admin'
import type { Plan } from '@/types/api'

const viewer = vi.hoisted(() => ({ isAdmin: true }))
vi.mock('@/store/auth', () => ({ useAuthStore: () => viewer }))

vi.mock('@/api/admin', () => ({ createPlan: vi.fn(), deletePlan: vi.fn(), getPlanGroups: vi.fn(), getPlans: vi.fn(), updatePlan: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessage: { success: vi.fn(), warning: vi.fn() }, ElMessageBox: { confirm: vi.fn() } }))
const passthrough = defineComponent({ setup(_, { slots }) { return () => h('div', slots.default?.()) } })
const headerStub = defineComponent({ setup(_, { slots }) { return () => h('div', [h('header', { 'data-test': 'title-suffix' }, slots.titleSuffix?.()), slots.actions?.(), slots.default?.()]) } })

/** Mount the real page with fake API and form containers, without backend or payment traffic. */
async function mountView() {
 const wrapper = shallowMount(PlansView, { global: { directives: { loading: () => {} }, stubs: {
 EmberFilterPanel: headerStub, EmberFormDialog: passthrough, EmberTableCard: passthrough, EmberPageHeaderCard: headerStub,
 'el-form': passthrough, 'el-form-item': passthrough,
 ...Object.fromEntries(['icon','option','switch','table-column','tag','pagination','input','input-number','select'].map(name => [`el-${name}`, true]))
 } } })
 await flushPromises()
 return wrapper
}

type Form = { name: string; planGroup: string; validityType: 'duration' | 'permanent'; days: number }
type Page = { form: Form; editForm: Form; handleCreate: () => Promise<void>; handleUpdate: () => Promise<void>; openEditDialog: (plan: Plan) => void }

describe('单分组套餐管理', () => {
 beforeEach(() => {
  viewer.isAdmin = true
  vi.clearAllMocks()
  vi.mocked(getPlanGroups).mockResolvedValue({ data: [{ key: 'BASE', name: '基础组', isDefault: true, sortOrder: 0, p115PlaybackMode: 'system', p115TransferHourlyLimit: 5, p115TransferDailyLimit: 10 }] })
  vi.mocked(getPlans).mockResolvedValue({ data: [], total: 0, page: 1, pageSize: 10, totalPages: 0 })
 })
 it('运营可筛选方案，不能新建或编辑', async () => {
  viewer.isAdmin = false
  const w = await mountView()
  expect(w.text()).toContain('查询')
  expect(w.text()).not.toContain('新建方案')
  expect(w.text()).not.toContain('创建方案')
  w.unmount()
 })
 it('默认选组并只提交一组限时字段，不展示组合编辑器', async () => {
  const w = await mountView(); const vm = w.vm as unknown as Page
  vm.form.name = '增强月卡'
  await vm.handleCreate()
  expect(createPlan).toHaveBeenCalledWith(expect.objectContaining({ planGroup: 'BASE', validityType: 'duration', days: 30 }))
  expect(vi.mocked(createPlan).mock.calls[0]?.[0]).not.toHaveProperty('benefits')
  expect(w.findComponent(PlanBenefitsEditor).exists()).toBe(false)
  w.unmount()
 })
 it('永久商品归一化天数为0，不提交残留限时天数', async () => {
  const w = await mountView(); const vm = w.vm as unknown as Page
  vm.form.name='基础永久'; vm.form.validityType='permanent'; vm.form.days=180
  await vm.handleCreate()
  expect(createPlan).toHaveBeenCalledWith(expect.objectContaining({ validityType:'permanent', days:0 }))
  w.unmount()
 })
 it('编辑时读取单组字段，永久转限时后提交明确天数', async () => {
  const w = await mountView(); const vm = w.vm as unknown as Page
  vm.openEditDialog({ id:'p1', name:'基础永久', description:'', planGroup:'BASE', validityType:'permanent', days:0, price:999, currency:'usd', isActive:true, sortOrder:0, createdAt:'', updatedAt:'' } as Plan)
  expect(vm.editForm.validityType).toBe('permanent')
  vm.editForm.validityType='duration'; vm.editForm.days=60
  await vm.handleUpdate()
  expect(updatePlan).toHaveBeenCalledWith('p1',expect.objectContaining({ planGroup:'BASE', validityType:'duration', days:60 }))
  expect(vi.mocked(updatePlan).mock.calls[0]?.[1]).not.toHaveProperty('benefits')
  w.unmount()
 })
 it('页头只展示服务端总数，不用本页数据拼启用比例', async () => {
  const plan = { id:'p1', name:'月卡', description:'', planGroup:'BASE', validityType:'duration', days:30, price:999, currency:'usd', isActive:true, sortOrder:0, createdAt:'', updatedAt:'' } as Plan
  vi.mocked(getPlans).mockResolvedValue({ data: [plan], total: 25, page: 1, pageSize: 10, totalPages: 3 })
  const w = await mountView()
  expect(w.get('[data-test="title-suffix"]').text()).toBe('共 25 个方案')
  w.unmount()
 })
 it('拒绝未选分组和0天限时商品', async () => {
  const w = await mountView(); const vm = w.vm as unknown as Page
  vm.form.name='无效'; vm.form.days=0
  await vm.handleCreate()
  expect(createPlan).not.toHaveBeenCalled()
  vm.form.days=30; vm.form.planGroup=''
  await vm.handleCreate()
  expect(createPlan).not.toHaveBeenCalled()
  w.unmount()
 })

 it('较早发出的列表请求后返回时不覆盖最新结果', async () => {
   const w = await mountView()
   const vm = w.vm as unknown as { fetchData: () => Promise<void>; tableData: Array<{ id: string }>; loading: boolean }
   let finishSlow: (value: never) => void = () => {}
   vi.mocked(getPlans)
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
