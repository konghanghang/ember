import { defineComponent, h, reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ElMessageBox } from 'element-plus'
import { closeSeatHost, endSeat, getSeatHosts } from '@/api/p115Seats'
import type { AdminP115SeatHost } from '@/types/api'
import P115SeatsView from './P115SeatsView.vue'

const auth = reactive({
  isAdmin: false, currentUserId: 'operator', permissions: ['p115Seat.read', 'p115Seat.end'],
  can(permission: string) { return this.isAdmin || this.permissions.includes(permission) },
})
vi.mock('@/store/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/api/p115Seats', () => ({ closeSeatHost: vi.fn(), endSeat: vi.fn(), getSeatHosts: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessageBox: { confirm: vi.fn(), prompt: vi.fn() }, ElMessage: { success: vi.fn() } }))

const row: AdminP115SeatHost = {
  businessTimezone: 'Asia/Tokyo', hostUserId: 'user-h12345', hostName: 'ho***t', canEnable: false, canJoin: false,
  hostEnabled: true, sharingEnabled: true, sharingVersion: 'v1', serviceable: true, unavailableReason: '',
  capacity: 2, maxConcurrentStreams: 3, availableSeats: 1, passengerCount: 1, ownerStreamLimit: 2,
  passengers: [{ seatId: 'seat-s12345', username: 'm***r', joinedAt: '2026-12-26T02:30:00Z', canEnd: true, serviceable: true, unavailableReason: '' }],
  occupiedStreams: null, invites: [],
}

function render() {
  const column = defineComponent({
    setup(_, { slots }) { return () => h('div', slots.default?.({ row })) },
  })
  return mount(P115SeatsView, {
    global: {
      directives: { loading: () => {} },
      stubs: { 'el-icon': true, 'el-table-column': column, 'el-table': { template: '<div><slot /></div>' }, 'el-pagination': true },
    },
  })
}

describe('115 车位管理', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    auth.isAdmin = false
    auth.permissions = ['p115Seat.read', 'p115Seat.end']
    row.passengers[0].canEnd = true
    vi.mocked(getSeatHosts).mockResolvedValue({ data: [row], total: 1, page: 1, pageSize: 20 })
    vi.mocked(ElMessageBox.confirm).mockResolvedValue('confirm' as never)
  })

  it('无权限不预取，撤权时清空视图', async () => {
    auth.permissions = []
    const view = render()
    await flushPromises()
    expect(getSeatHosts).not.toHaveBeenCalled()
    auth.permissions = ['p115Seat.read']
    await flushPromises()
    expect(getSeatHosts).toHaveBeenCalledOnce()
    expect(view.text()).toContain('m***r')
    expect(view.text()).not.toContain('强制下车')
    auth.permissions = []
    await flushPromises()
    expect(view.text()).not.toContain('m***r')
    view.unmount()
  })

  it('运营按服务端目标范围操作，必须提交原因，不能关闭车队', async () => {
    const view = render()
    await flushPromises()
    expect(view.text()).not.toContain('关闭车队')
    vi.mocked(ElMessageBox.prompt).mockResolvedValueOnce({ value: '   ' } as never).mockResolvedValueOnce({ value: ' 原因 ' } as never)
    await view.get('[data-test="end-seat"]').trigger('click')
    await flushPromises()
    expect(endSeat).not.toHaveBeenCalled()
    await view.get('[data-test="end-seat"]').trigger('click')
    await flushPromises()
    expect(view.text()).toContain('s12345')
    expect(view.text()).toContain('11:30')
    expect(vi.mocked(ElMessageBox.prompt).mock.calls[0][0]).toContain('s12345')
    expect(endSeat).toHaveBeenCalledWith('seat-s12345', '原因')
    view.unmount()

    row.passengers[0].canEnd = false
    const protectedView = render()
    await flushPromises()
    expect(protectedView.find('[data-test="end-seat"]').exists()).toBe(false)
    protectedView.unmount()
  })

  it('关闭时发现车队已重建则刷新；卸载后取消未完成的确认', async () => {
    auth.isAdmin = true
    const view = render()
    await flushPromises()
    vi.mocked(closeSeatHost).mockRejectedValueOnce({ response: { status: 409 } })
    await view.get('[data-test="close-host"]').trigger('click')
    await flushPromises()
    expect(getSeatHosts).toHaveBeenCalledTimes(2)
    vi.mocked(ElMessageBox.confirm).mockImplementationOnce(async () => {
      view.unmount()
      return 'confirm' as never
    })
    await view.get('[data-test="close-host"]').trigger('click')
    await flushPromises()
    expect(closeSeatHost).toHaveBeenCalledOnce()
  })

  it('确认后撤权不能提交，超级管理员可关闭车队', async () => {
    auth.isAdmin = true
    const view = render()
    await flushPromises()
    await view.get('[data-test="close-host"]').trigger('click')
    await flushPromises()
    expect(view.text()).toContain('h12345')
    expect(vi.mocked(ElMessageBox.confirm).mock.calls[0][0]).toContain('h12345')
    expect(closeSeatHost).toHaveBeenCalledWith('user-h12345', 'v1')
    vi.mocked(ElMessageBox.confirm).mockImplementationOnce(async () => {
      auth.isAdmin = false
      return 'confirm' as never
    })
    await view.get('[data-test="close-host"]').trigger('click')
    await flushPromises()
    expect(closeSeatHost).toHaveBeenCalledOnce()
    view.unmount()
  })
})
