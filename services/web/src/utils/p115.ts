import type { P115Account, P115AccountStatus } from '@/types/api'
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

/** 115 账号验证状态的展示文案。 */
export const P115_ACCOUNT_STATUS_LABELS: Readonly<Record<P115AccountStatus, string>> = {
  pending: '待验证',
  active: '有效',
  expired: '已失效',
  error: '验证异常',
  cooling_down: '冷却中',
  revoked: '已撤销',
}

export interface P115PlaybackAccountOption {
  id: string
  label: string
}

/** 同名播放账号用 ID 末六位区分，尾号重复时展示完整 ID。 */
export function p115PlaybackLabel(accounts: P115Account[], id: string, alias: string): string {
  const peers = accounts.filter(account => account.role === 'playback' && account.alias === alias && account.id !== id)
  if (!peers.length) return alias
  const suffix = id.slice(-6)
  return `${alias} · ${peers.some(account => account.id.endsWith(suffix)) ? id : suffix}`
}

/**
 * 生成套餐分组可绑定的播放账号选项：只列已启用的管理员播放账号，状态不是有效的在别名后标注状态。
 * 当前绑定的账号已停用或不在列表中时，用绑定别名补一项，分组改其他字段时不必改绑。
 */
export function buildP115PlaybackAccountOptions(
  accounts: P115Account[],
  bound?: { id?: string; alias?: string },
): P115PlaybackAccountOption[] {
  const options = accounts
    .filter(account => account.role === 'playback' && account.enabled)
    .map(account => {
      const label = p115PlaybackLabel(accounts, account.id, account.alias)
      const status = account.status === 'active' ? '' : `（${P115_ACCOUNT_STATUS_LABELS[account.status]}）`
      return { id: account.id, label: label + status }
    })
  const boundId = bound?.id?.trim()
  if (!boundId || options.some(option => option.id === boundId)) return options

  const alias = p115PlaybackLabel(accounts, boundId, bound?.alias?.trim() || boundId)
  const disabled = accounts.some(account => account.id === boundId && !account.enabled)
  return [...options, { id: boundId, label: disabled ? `${alias}（已停用）` : alias }]
}
