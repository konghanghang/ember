import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { getOperationLogs } from '@/api/admin'
import OperationLogsView from './OperationLogsView.vue'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import type { OperationLog, OperationLogQuery } from '@/types/api'

vi.mock('@/api/admin', () => ({ getOperationLogs: vi.fn() }))

describe('操作审计', () => {
  it('展开签发记录仅展示必要字段和全部内部 ID，兼容历史记录及失败摘要', async () => {
    const details = {
      count: 2, registrationPlanGroup: 'VIP', validityType: 'duration', defaultDays: 30,
      maxUses: 3, expiresAt: '2026-08-01T01:02:03+08:00', codeIds: ['id-first', 'id-last'],
      code: 'private-value', note: 'private-note'
    }
    const rows = [
      { action: 'CreateRedemptionCodesBatch', issueDetails: details },
      { action: 'CreateRedemptionCode', issueDetails: {
        ...details, count: 1, validityType: 'permanent', defaultDays: 0, expiresAt: null, codeIds: ['id-one']
      } },
      { action: 'CreateRedemptionCode', result: 'denied', errorMessage: '权限不足' },
      { action: 'CreateRedemptionCode', result: 'failed', errorMessage: '生成失败' },
      { action: 'SetOperator', afterData: { value: true } },
      { action: 'ApproveResourceSubmission', pointDetails: { userId: 'author', ledgerId: 'ledger-1', delta: 10, basePoints: 10, bonusPoints: 0, balanceAfter: 20 } },
      { action: 'AdjustUserPoints', pointDetails: { userId: 'author', ledgerId: 'ledger-2', delta: -3, balanceAfter: 17 } }
    ]
    vi.mocked(getOperationLogs).mockResolvedValueOnce({ data: [], total: 0 })
    const wrapper = shallowMount(OperationLogsView, {
      global: { stubs: {
        EmberTableCard: { template: '<div><slot /></div>' },
        'el-table-column': {
          props: ['type'],
          setup: () => ({ rows }),
          template: '<template v-if="type === \'expand\'"><slot v-for="row in rows" :row="row" /></template>'
        },
        'el-option': true, 'el-tag': true, 'el-pagination': true
      } }
    })
    await flushPromises()
    const [batch, single, denied, failed, legacy, approved, adjusted] = wrapper.findAll('dl')
    expect(batch!.findAll('dd').map(item => item.text())).toEqual(expect.arrayContaining([
      '2 个', 'VIP', '按天 · 30 天', '3 次', '2026-08-01 01:02:03'
    ]))
    expect(batch!.findAll('li').map(item => item.text())).toEqual(details.codeIds)
    expect(single!.text()).toContain('永久')
    expect(single!.text()).toContain('不限制')
    expect(single!.text()).toContain('id-one')
    expect(denied!.text()).toContain('权限不足')
    expect(failed!.text()).toContain('生成失败')
    expect(legacy!.text()).toContain('运营管理员')
    expect(approved!.text()).toContain('ledger-1')
    expect(approved!.text()).toContain('额外奖励0')
    expect(adjusted!.text()).toContain('变动积分-3')
    expect(adjusted!.text()).toContain('变动后余额17')
    expect(adjusted!.text()).not.toContain('额外奖励')
    expect(wrapper.text()).not.toContain('private-')
    wrapper.unmount()
  })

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
    vm.query.target = 'id-last'
    vm.query.result = 'denied'
    await vm.search()
    expect(getOperationLogs).toHaveBeenLastCalledWith(expect.objectContaining({ operator: 'alice', target: 'id-last', result: 'denied', page: 1 }))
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
