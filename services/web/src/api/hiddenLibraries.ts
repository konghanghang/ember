import { request } from './request'
import type {
  GrantReceipt, HiddenLibraryConfig, LibraryCatalog, LibraryGrantPage, LibraryGrantStatus,
  LibraryRedemption, ManagedHiddenLibrary, PaginationQuery,
} from '@/types/api'

const mine = '/user/hidden-libraries'
const admin = '/admin/hidden-libraries'
const grants = '/admin/hidden-library-grants'

/** 查询个人可兑换包与存量授权。 */
export const getLibraryCatalog = () => request<LibraryCatalog>({ method: 'get', url: mine })

/** 仅按用户确认的价格、周期和授权版本兑换。 */
export const redeemLibrary = (id: string, data: LibraryRedemption) =>
  request<GrantReceipt & { balanceAfter: number }>({ method: 'post', url: mine + '/' + encodeURIComponent(id) + '/redeem', data })

/** 管理配置只读已配置的兑换包。 */
export const getHiddenLibraries = () =>
  request<{ data: ManagedHiddenLibrary[]; durationDays: number }>({ method: 'get', url: admin })

/** 新建由服务端分配包 ID，编辑按原包 ID 更新。 */
export const saveHiddenLibrary = (id: string | undefined, data: HiddenLibraryConfig) =>
  request<ManagedHiddenLibrary>(id
    ? { method: 'put', url: admin + '/' + encodeURIComponent(id), data }
    : { method: 'post', url: admin, data })

/** 按当前过滤条件读取用户授权。 */
export const getLibraryGrants = (params: PaginationQuery & { username?: string; libraryId?: string; status?: LibraryGrantStatus }) =>
  request<LibraryGrantPage>({ method: 'get', url: grants, params })

/** 撤销必须匹配打开对话框时的授权版本。 */
export const revokeLibraryGrant = (id: string, version: number, reason: string) =>
  request<GrantReceipt>({ method: 'post', url: grants + '/' + encodeURIComponent(id) + '/revoke', data: { version, reason } })
