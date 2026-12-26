import { request } from './request'
import type { AdminP115SeatHost, P115Seat, P115SeatHost, CreatedP115SeatInvite } from '@/types/api'

const host = '/user/p115-seats/host'
const seat = '/user/p115-seat'
const admin = '/admin/p115-seats'

export const getSeatHost = () => request<P115SeatHost>({ url: host, method: 'get', silent: true })
export const getSeat = () => request<P115Seat>({ url: seat, method: 'get', silent: true })
export const setSeatSharing = (sharingEnabled: boolean, sharingVersion?: string) => request<{ message: string }>({
  url: host, method: 'put', data: { sharingEnabled, riskAcknowledged: sharingEnabled, sharingVersion },
})
export const createSeatInvite = () => request<CreatedP115SeatInvite>({
  url: host + '/invites', method: 'post',
})
export const revokeSeatInvite = (id: string) => request<{ message: string }>({
  url: host + '/invites/' + encodeURIComponent(id), method: 'delete',
})
export const removePassenger = (seatId: string) => request<{ message: string }>({
  url: host + '/passengers/' + encodeURIComponent(seatId), method: 'delete',
})
export const joinSeat = (inviteCode: string) => request<{ message: string }>({
  url: seat + '/join', method: 'post', data: { inviteCode },
})
export const leaveSeat = (seatId: string) => request<{ message: string }>({ url: seat, method: 'delete', params: { seatId } })

export const getSeatHosts = (params: { keyword: string; page: number; pageSize: number }) =>
  request<{ data: AdminP115SeatHost[]; total: number; page: number; pageSize: number }>({
    url: admin, method: 'get', params,
  })
export const endSeat = (seatId: string, reason: string) => request<{ message: string }>({
  url: admin + '/' + encodeURIComponent(seatId) + '/end', method: 'post', data: { reason },
})
export const closeSeatHost = (hostUserId: string, sharingVersion: string) => request<{ message: string }>({
  url: admin + '/hosts/' + encodeURIComponent(hostUserId) + '/close', method: 'post', data: { sharingVersion },
})
