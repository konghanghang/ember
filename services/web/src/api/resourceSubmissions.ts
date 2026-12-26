import { request } from './request'
import type {
  PaginationQuery, PersonalSubmissionPage, PointAdjustment, PointEntry, PointPage, ReconcileSubmissionRequest,
  Submission, SubmissionActionResult, SubmissionPage, SubmissionStatus, SubmitResourceRequest,
} from '@/types/api'

const personal = '/user/resource-submissions'
const admin = '/admin/resource-submissions'

/** 获取本人的投稿记录和当前可确认分值。 */
export const getMySubmissions = (params: PaginationQuery) =>
  request<PersonalSubmissionPage>({ method: 'get', url: personal, params })

/** 分享和提取码只通过正文提交。 */
export const submitResource = (data: SubmitResourceRequest) =>
  request<Submission>({ method: 'post', url: personal, data })

/** 管理列表只请求摘要。 */
export const getSubmissions = (params: PaginationQuery & { keyword?: string; status?: SubmissionStatus }) =>
  request<SubmissionPage>({ method: 'get', url: admin, params })

/** 审核人主动打开详情才读取受限字段。 */
export const getSubmission = (id: string) =>
  request<Submission>({ method: 'get', url: admin + '/' + encodeURIComponent(id) })

/** 仅提交当前快照的状态与尝试标识，避免过期窗口覆盖最新处理结果。 */
function expected(row: Submission) {
  return { expectedStatus: row.status, expectedAttemptId: row.attemptId ?? '' }
}

/** 转存目的地由后端决定，重试使用同一接口。 */
export const transferSubmission = (row: Submission, itemIds: string[]) =>
  request<SubmissionActionResult>({
    method: 'post', url: admin + '/' + encodeURIComponent(row.id) + '/transfer', data: { itemIds, ...expected(row) },
  })

/** 核对给定尝试的未决条目，不发起新转存。 */
export const reconcileSubmission = (id: string, data: ReconcileSubmissionRequest) =>
  request<SubmissionActionResult>({ method: 'post', url: admin + '/' + encodeURIComponent(id) + '/reconcile', data })

/** 驳回原因随投稿结果向本人展示。 */
export const rejectSubmission = (row: Submission, reviewNote: string) =>
  request<SubmissionActionResult>({
    method: 'post', url: admin + '/' + encodeURIComponent(row.id) + '/reject', data: { reviewNote, ...expected(row) },
  })

/** 只提交当前待入库快照和酌情追加的分值，基础分与合计由服务端核定。 */
export const approveSubmission = (row: Submission, bonusPoints: number, reviewNote?: string) =>
  request<SubmissionActionResult>({
    method: 'post', url: admin + '/' + encodeURIComponent(row.id) + '/approve',
    data: { ...expected(row), bonusPoints, reviewNote },
  })

/** 个人流水不接受外部指定账号。 */
export const getMyPoints = (params: PaginationQuery) =>
  request<PointPage>({ method: 'get', url: '/user/points', params })

/** 使用审核人的登录凭证查询指定会员的账户。 */
export const getMemberPoints = (id: string, params: PaginationQuery) =>
  request<PointPage>({ method: 'get', url: '/admin/users/' + encodeURIComponent(id) + '/points', params })

/** 人工调账重试沿用该次操作的幂等键。 */
export const adjustMemberPoints = (id: string, data: PointAdjustment) =>
  request<PointEntry>({ method: 'post', url: '/admin/users/' + encodeURIComponent(id) + '/points/adjust', data })
