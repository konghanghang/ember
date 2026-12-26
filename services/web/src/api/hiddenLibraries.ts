import { request } from './request'
import type {
  GrantReceipt, HiddenLibraryConfig, LibraryCatalog, LibraryGrantPage, LibraryGrantStatus,
  LibraryRedemption, ManagedHiddenLibrary, PaginationQuery,
} from '@/types/api'

const mine = '/user/hidden-libraries'
const admin = '/admin/hidden-libraries'
const grants = '/admin/hidden-library-grants'

/** 查询个人可兑换库与存量授权。 */
export const getLibraryCatalog = () => request<LibraryCatalog>({ method: 'get', url: mine })

/** 仅按用户确认的价格、周期和授权版本兑换。 */
export const redeemLibrary = (id: string, data: LibraryRedemption) =>
  request<GrantReceipt & { balanceAfter: number }>({ method: 'post', url: mine + '/' + encodeURIComponent(id) + '/redeem', data })

/** 管理配置只读已设置的媒体库。 */
export const getHiddenLibraries = () =>
  request<{ data: ManagedHiddenLibrary[]; durationDays: number }>({ method: 'get', url: admin })

/** 目标库 ID 由路径传入，不提交只读统计字段。 */
export const saveHiddenLibrary = (id: string, data: HiddenLibraryConfig) =>
  request<ManagedHiddenLibrary>({ method: 'put', url: admin + '/' + encodeURIComponent(id), data })

/** 按当前过滤条件读取用户授权。 */
export const getLibraryGrants = (params: PaginationQuery & { username?: string; libraryId?: string; status?: LibraryGrantStatus }) =>
  request<LibraryGrantPage>({ method: 'get', url: grants, params })

/** 撤销必须匹配打开对话框时的授权版本。 */
export const revokeLibraryGrant = (id: string, version: number, reason: string) =>
  request<GrantReceipt>({ method: 'post', url: grants + '/' + encodeURIComponent(id) + '/revoke', data: { version, reason } })
