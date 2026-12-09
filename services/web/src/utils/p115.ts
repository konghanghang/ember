import { formatDateTime } from './date'
import { formatByteSize } from './format'

const appTypeBySSOEnt: Readonly<Record<string, string>> = {
  A1: 'web',
  D1: 'ios',
  D2: 'bios',
  D3: '115ios',
  F1: 'android',
  F2: 'bandroid',
  F3: '115android',
  H1: 'ipad',
  H2: 'bipad',
  H3: '115ipad',
  I1: 'tv',
  I2: 'apple_tv',
  M1: 'qandroid',
  N1: 'qios',
  O1: 'qipad',
  P1: 'os_windows',
  P2: 'os_mac',
  P3: 'os_linux',
  R1: 'wechatmini',
  R2: 'alipaymini',
  S1: 'harmony',
}

/** 从 Cookie UID 的 ssoent 本地识别客户端类型，未知编码不做猜测。 */
export function detectP115CookieAppType(cookieHeader: string): string | null {
  const uidValues = cookieHeader
    .split(';')
    .map(part => part.trim())
    .filter(Boolean)
    .flatMap((part) => {
      const separator = part.indexOf('=')
      if (separator < 0 || part.slice(0, separator).trim() !== 'UID') return []
      return [part.slice(separator + 1).trim()]
    })

  if (uidValues.length !== 1 || !uidValues[0]) return null
  const ssoent = uidValues[0].split('_')[1]?.trim().toUpperCase()
  if (!ssoent) return null
  return appTypeBySSOEnt[ssoent] ?? null
}

/** 容量上限下限（GB），与后端校验一致。 */
export const MIN_CLEANUP_CAPACITY_GB = 200
/** 容量上限上限（GB），与后端校验一致。 */
export const MAX_CLEANUP_CAPACITY_GB = 1_000_000
export const CLEANUP_CAPACITY_INVALID_MESSAGE = '容量上限必须留空或不小于 200GB'

export type CleanupCapacityParseResult =
  | { ok: true; value: number | null }
  | { ok: false; message: string }

/** 解析容量上限输入：留空返回 null（不清理），否则必须是 200 到 1000000 之间的整数。 */
export function parseCleanupCapacityInput(raw: string): CleanupCapacityParseResult {
  const text = raw.trim()
  if (!text) return { ok: true, value: null }
  // 只接受纯数字，避免 Number() 把 "1e3"、"0x10" 之类当成合法整数。
  if (!/^\d+$/.test(text)) return { ok: false, message: CLEANUP_CAPACITY_INVALID_MESSAGE }
  const value = Number(text)
  if (value < MIN_CLEANUP_CAPACITY_GB) return { ok: false, message: CLEANUP_CAPACITY_INVALID_MESSAGE }
  if (value > MAX_CLEANUP_CAPACITY_GB) return { ok: false, message: `容量上限不能超过 ${MAX_CLEANUP_CAPACITY_GB}GB` }
  return { ok: true, value }
}

/** 把已保存的容量上限回填为输入框文本；未设置时为空串。 */
export function cleanupCapacityInputValue(capacityGb?: number | null): string {
  return typeof capacityGb === 'number' ? String(capacityGb) : ''
}

/** 生成「转存占用 X / 上限 Y」；占用缺失显示 -，未设置上限显示不清理。 */
export function formatCleanupCapacityUsage(transferUsageBytes?: number | null, capacityGb?: number | null): string {
  const limit = typeof capacityGb === 'number' ? `${capacityGb} GB` : '不清理'
  return `转存占用 ${formatByteSize(transferUsageBytes)} / 上限 ${limit}`
}

/** 生成上次清理摘要；从未清理时返回空串，由调用方隐藏。 */
export function formatLastCleanup(lastCleanupAt?: string | null, deletedCount?: number | null): string {
  if (!lastCleanupAt) return ''
  return `上次清理 ${formatDateTime(lastCleanupAt)} · 删除 ${deletedCount ?? 0} 个文件`
}
