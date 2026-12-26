import { request } from './request'
import type { P115QRDevices, P115QRInput, P115QRResult } from '@/types/api'

const root = (admin: boolean) => admin ? '/admin/p115-accounts' : '/user/p115-account'

/** 设备选项按当前身份读取，失败时由扫码面板提供重试。 */
export function getP115QRDevices(admin: boolean) {
  return request<P115QRDevices>({ method: 'get', url: root(admin) + '/qr/devices', silent: true })
}

export function startP115QR(admin: boolean, input: P115QRInput, device: string) {
  return request<P115QRResult>({
    method: 'post', url: root(admin) + '/qr/start', data: { ...input, device }, silent: true,
  })
}

export function stepP115QR(admin: boolean, sessionId: string, action: 'poll' | 'confirm' | 'cancel') {
  return request<P115QRResult>({
    method: 'post', url: root(admin) + '/qr/step', data: { sessionId, action }, silent: true,
  })
}

export function createP115Directory(admin: boolean, accountId: string, configVersion: number, targetParentPath: string) {
  const path = admin ? root(true) + '/' + encodeURIComponent(accountId) : root(false)
  return request<{ created: boolean }>({
    method: 'post', url: path + '/directory/create',
    data: { accountId, configVersion, targetParentPath, confirmed: true },
  })
}
