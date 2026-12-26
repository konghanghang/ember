import { expect, it, vi } from 'vitest'
import { request } from './request'
import * as seats from './p115Seats'

vi.mock('./request', () => ({ request: vi.fn() }))

it('车队邀请仅在正文提交，乘客和管理员写入隔离且路径参数编码', async () => {
  await seats.setSeatSharing(true)
  await seats.joinSeat('example')
  await seats.leaveSeat('seat/1')
  await seats.removePassenger('a/b')
  await seats.endSeat('a/b', '处理原因')
  await seats.closeSeatHost('h/1', 'v1')
  expect(vi.mocked(request).mock.calls).toEqual([
    [{ method: 'put', url: '/user/p115-seats/host', data: { sharingEnabled: true, riskAcknowledged: true } }],
    [{ method: 'post', url: '/user/p115-seat/join', data: { inviteCode: 'example' } }],
    [{ method: 'delete', url: '/user/p115-seat', params: { seatId: 'seat/1' } }],
    [{ method: 'delete', url: '/user/p115-seats/host/passengers/a%2Fb' }],
    [{ method: 'post', url: '/admin/p115-seats/a%2Fb/end', data: { reason: '处理原因' } }],
    [{ method: 'post', url: '/admin/p115-seats/hosts/h%2F1/close', data: { sharingVersion: 'v1' } }],
  ])
})
