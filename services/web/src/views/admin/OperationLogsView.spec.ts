import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { getOperationLogs } from '@/api/admin'
import OperationLogsView from './OperationLogsView.vue'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import type { OperationLog, OperationLogQuery } from '@/types/api'

vi.mock('@/api/admin', () => ({ getOperationLogs: vi.fn() }))

describe('操作审计', () => {
  it('筛选后回到首页，旧响应不覆盖结果，按服务端业务时间展示', async () => {
    let finish = (_: { data: OperationLog[]; total: number }) => {}
    const row = { createdAt: '2026-07-21T01:23:45.000+08:00', result: 'denied', action: 'user.toggle' } as OperationLog
    vi.mocked(getOperationLogs).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
      .mockResolvedValue({ data: [row], total: 1 })
    const wrapper = shallowMount(OperationLogsView, {
      global: { stubs: { 'el-table-column': true, 'el-option': true, 'el-tag': true, 'el-pagination': true } }
    })
    const vm = wrapper.vm as unknown as {
      query: OperationLogQuery
      search: () => Promise<void>
      formatTime: (value: string) => string
      formatState: (action: string, data?: Record<string, unknown>) => string
    }
    vm.query.page = 4
    vm.query.operator = 'alice'
    vm.query.result = 'denied'
    await vm.search()
    expect(getOperationLogs).toHaveBeenLastCalledWith(expect.objectContaining({ operator: 'alice', result: 'denied', page: 1 }))
    finish({ data: [], total: 0 })
    await flushPromises()
    expect(wrapper.getComponent(EmberTableCard).props('data')).toEqual([row])
    expect(vm.formatTime(row.createdAt)).toBe('2026-07-21 01:23:45')
    expect(vm.formatState('SetOperator', { value: true })).toBe('运营管理员')
    expect(vm.formatState('ToggleUserStatus', { value: false })).toBe('已停用')
    expect(vm.formatState('UpdateAdminUserEmbyAccess', { value: false })).toBe('已解除人工限制')
    expect(vm.formatState('SetOperator')).toBe('—')
    wrapper.unmount()
  })
})
