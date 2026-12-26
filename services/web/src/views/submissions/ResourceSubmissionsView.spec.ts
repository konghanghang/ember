import { defineComponent, h, reactive } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ElMessage } from 'element-plus'
import { request } from '@/api/request'
import type { Submission } from '@/types/api'
import ResourceSubmissionsView from './ResourceSubmissionsView.vue'

const viewer = reactive({
  currentUserId: 'op', token: 'session', isAdmin: false, isUser: true, review: true,
  can(key: string) { return key === 'submission.review' && this.review },
})
vi.mock('@/store/auth', () => ({ useAuthStore: () => viewer }))
vi.mock('@/api/request', () => ({ request: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessage: { success: vi.fn(), warning: vi.fn(), error: vi.fn() } }))
const api = vi.mocked(request)
const item: Submission = {
  id: 'r/1', userId: 'author', username: 'member', source: 'web', mediaType: 'movie',
  title: '示例资源', status: 'pending', basePoints: 10, canReview: true,
  createdAt: '2026-12-26T12:00:00+08:00', updatedAt: '2026-12-26T12:00:00+08:00',
}
const detail: Submission = {
  ...item, password: 'example', items: [
    { id: 'folder', name: '目录', isDir: true, size: 0 },
    { id: 'file', name: '影片', isDir: false, size: 4096 },
  ],
}
const page = { businessTimezone: 'Asia/Tokyo', data: [item], total: 1, page: 1, pageSize: 20, totalPages: 1, enabled: true, dailyLimit: 5, remaining: 2, basePoints: 10 }
const admin = '/admin/resource-submissions'
const personal = '/user/resource-submissions'
let wrapper: VueWrapper

function render(review = false, row = item) {
  const column = defineComponent({ setup(_, { slots }) { return () => h('div', slots.default?.({ row })) } })
  const input = { props: ['modelValue'], template: '<input :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />' }
  wrapper = mount(ResourceSubmissionsView, {
    props: { review },
    global: {
      directives: { loading: () => {} },
      stubs: {
        'el-table-column': column, 'el-table': { template: '<div><slot /></div>' }, 'el-pagination': true,
        'el-input-number': { props: ['modelValue'], template: '<input :value="modelValue" @input="$emit(\'update:modelValue\', Number($event.target.value))" />' }, 'el-tag': { template: '<span><slot /></span>' }, 'el-input': { ...input, template: '<textarea :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />' }, 'el-select': input, 'el-option': true,
        'el-icon': true, 'el-form': { template: '<form><slot /></form>' },
        'el-form-item': { template: '<div><slot /></div>' }, EmberSearchInput: input, EmberSelectField: input,
        EmberFormDialog: { template: '<section><slot /><slot name="footer" /></section>' },
      },
    },
  })
  return flushPromises()
}

async function click(label: string) {
  const button = wrapper.findAll('button').find(node => node.text().includes(label))
  expect(button, label).toBeDefined()
  await button!.trigger('click')
  await flushPromises()
}

describe('资源投稿', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    viewer.review = true
    viewer.currentUserId = 'op'
    api.mockResolvedValue(page)
  })
  afterEach(() => wrapper.unmount())

  it('仅提交时验证分享，保留可编辑标题、提取码和确认的基础分', async () => {
    await render()
    expect(wrapper.text()).not.toContain('额外')
    await click('新建投稿')
    const text = '分享：测试电影\nhttps://115cdn.com/s/example?password=abcd'
    await wrapper.get('[data-test="share"]').setValue(text)
    expect(wrapper.get<HTMLInputElement>('[data-test="title"]').element.value).toBe('测试电影')
    expect(wrapper.get<HTMLInputElement>('[data-test="password"]').element.value).toBe('abcd')
    await wrapper.get('[data-test="title"]').setValue('修改标题')
    await wrapper.get('[data-test="type"]').setValue('movie')
    expect(api).toHaveBeenCalledTimes(1)
    api.mockResolvedValueOnce(item)
    await click('提交投稿')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({
      method: 'post', url: personal,
      data: expect.objectContaining({ shareText: text, title: '修改标题', password: 'abcd', mediaType: 'movie', basePoints: 10 }),
    }))
    expect(wrapper.find('[data-test="share"]').exists()).toBe(false)
  })

  it('省略协议的分享可识别，基础分变化后保留草稿并使用新分值重新确认', async () => {
    await render()
    expect(wrapper.text()).toContain('13:00')
    await click('新建投稿')
    await wrapper.get('[data-test="share"]').setValue('示例剧集 115.com/s/example 接收码：example')
    expect(wrapper.get<HTMLTextAreaElement>('[data-test="password"]').element.value).toBe('example')
    await wrapper.get('[data-test="type"]').setValue('tv')
    api.mockRejectedValueOnce({ response: { status: 409 } }).mockResolvedValueOnce({ ...page, basePoints: 20 })
    await click('提交投稿')
    expect(wrapper.text()).toContain('审核通过后获得 20 积分')
    expect(wrapper.get<HTMLTextAreaElement>('[data-test="title"]').element.value).toBe('示例剧集')
    await click('提交投稿')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({
      method: 'post', data: expect.objectContaining({ title: '示例剧集', basePoints: 20 }),
    }))
  })

  it('个人记录不显示内部错误，额度用尽禁止提交', async () => {
    api.mockResolvedValueOnce({ ...page, remaining: 0 })
    await render(false, { ...detail, status: 'transfer_failed', transferError: 'internal-error' })
    expect(wrapper.text()).toContain('审核中')
    expect(wrapper.text()).not.toMatch(/internal-error|example|额外/)
    expect(wrapper.findAll('button').some(b => b.text().includes('新建投稿') && !b.element.disabled)).toBe(false)
  })

  it('撤权后丢弃详情响应，重新授权也不会复用旧分享信息', async () => {
    viewer.review = false
    await render(true)
    expect(api).not.toHaveBeenCalled()
    viewer.review = true
    await flushPromises()
    let resolve!: (value: unknown) => void
    api.mockReturnValueOnce(new Promise(r => { resolve = r }))
    await click('查看详情')
    viewer.review = false
    await flushPromises()
    resolve(detail)
    await flushPromises()
    expect(wrapper.text()).not.toContain('example')
    viewer.review = true
    await flushPromises()
    expect(wrapper.text()).not.toContain('example')
  })

  it('本人投稿不允许审核，不查询受限详情', async () => {
    viewer.currentUserId = 'author'
    await render(true)
    expect(wrapper.text()).not.toContain('查看详情')
    expect(api).toHaveBeenCalledTimes(1)
  })

  it('顶层默认全选，空选择禁用，仅提交勾选 ID，HTTP 成功仍检查实际结果', async () => {
    await render(true)
    api.mockResolvedValueOnce(detail)
    await click('查看详情')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({ url: admin + '/r%2F1' }))
    const boxes = wrapper.findAll<HTMLInputElement>('input[type=checkbox]')
    expect(boxes).toHaveLength(3)
    expect(boxes.every(b => b.element.checked)).toBe(true)
    await boxes[0]!.setValue(false)
    expect(wrapper.get<HTMLButtonElement>('[data-test="transfer"]').element.disabled).toBe(true)
    await boxes[2]!.setValue(true)
    api.mockResolvedValueOnce({ ...item, status: 'needs_review' })
    await click('确认转存')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({
      url: admin + '/r%2F1/transfer', method: 'post', data: { itemIds: ['file'], expectedStatus: 'pending', expectedAttemptId: '' },
    }))
    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(ElMessage.warning).toHaveBeenCalled()
  })

  it('重试只提交已确认失败的文件', async () => {
    await render(true)
    api.mockResolvedValueOnce({ ...detail, status: 'transfer_failed', attemptId: 'a2', selectedIds: ['file', 'folder'], failedIds: ['file'], receivedIds: ['folder'] })
    await click('查看详情')
    api.mockResolvedValueOnce({ ...item, status: 'awaiting_import' })
    await click('重试转存')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({ data: { itemIds: ['file'], expectedStatus: 'transfer_failed', expectedAttemptId: 'a2' } }))
  })

  it('核对仅处理未知条目，要求逐项选择和提交依据', async () => {
    await render(true)
    api.mockResolvedValueOnce({ ...detail, status: 'needs_review', attemptId: 'a1', selectedIds: ['file', 'folder'], receivedIds: ['file'] })
    await click('查看详情')
    expect(wrapper.findAll('input[type=radio]')).toHaveLength(2)
    expect(wrapper.get<HTMLButtonElement>('[data-test="reconcile"]').element.disabled).toBe(true)
    await wrapper.get('input[type=radio][value=received]').setValue()
    await wrapper.get('[data-test="evidence"]').setValue('整理记录匹配')
    api.mockResolvedValueOnce({ ...item, status: 'awaiting_import' })
    await click('确认核对')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({
      url: admin + '/r%2F1/reconcile', method: 'post', data: { attemptId: 'a1', receivedIds: ['folder'], failedIds: [], evidence: '整理记录匹配' },
    }))
  })

  it('个人和管理路由复用组件时，隐藏正文并重置管理筛选', async () => {
    await render(true)
    await wrapper.get('[data-test="keyword"]').setValue(' example ')
    await wrapper.get('[data-test="status"]').setValue('needs_review')
    await click('查询')
    expect(api).toHaveBeenLastCalledWith(expect.objectContaining({
      url: admin, params: { page: 1, pageSize: 20, keyword: 'example', status: 'needs_review' },
    }))
    api.mockResolvedValueOnce(detail)
    await click('查看详情')
    expect(wrapper.text()).toContain('example')
    await wrapper.setProps({ review: false })
    await flushPromises()
    expect(wrapper.text()).not.toContain('example')
    expect(api).toHaveBeenLastCalledWith(expect.objectContaining({ url: personal, params: { page: 1, pageSize: 20 } }))
  })

  it('旧窗口写入冲突不自动重试，清理详情并刷新列表', async () => {
    await render(true)
    api.mockResolvedValueOnce({ ...detail, status: 'awaiting_import', attemptId: 'a3' })
    await click('查看详情')
    await click('驳回投稿')
    await wrapper.get('[data-test="reason"]').setValue('重复资源')
    api.mockRejectedValueOnce({ response: { status: 409 } })
    await click('确认驳回')
    expect(api.mock.calls.filter(([config]) => config.method === 'post')).toEqual([[
      expect.objectContaining({ data: { reviewNote: '重复资源', expectedStatus: 'awaiting_import', expectedAttemptId: 'a3' } }),
    ]])
    expect(wrapper.find('[data-test="reason"]').exists()).toBe(false)
    expect(api).toHaveBeenLastCalledWith(expect.objectContaining({ method: 'get', url: admin }))
  })

  it('确认实际入库后按快照和奖励发分，不上传基础分或总额', async () => {
    await render(true)
    api.mockResolvedValueOnce({ ...detail, status: 'awaiting_import', attemptId: 'done', bonusLimit: 20 })
    await click('查看详情')
    expect(wrapper.text()).toContain('基础积分 10')
    const bonus = wrapper.get('[data-test="bonus"]')
    await bonus.setValue('21')
    expect(wrapper.get<HTMLButtonElement>('[data-test="approve"]').element.disabled).toBe(true)
    await bonus.setValue('20')
    expect(wrapper.text()).toContain('合计发放 30 积分')
    await wrapper.get('[data-test="review-note"]').setValue(' 完整收录 ')
    api.mockResolvedValueOnce({ id: item.id, status: 'approved', awardedPoints: 30 })
    await click('确认入库并发分')
    expect(api).toHaveBeenCalledWith({
      method: 'post', url: admin + '/r%2F1/approve',
      data: { expectedStatus: 'awaiting_import', expectedAttemptId: 'done', bonusPoints: 20, reviewNote: '完整收录' },
    })
    expect(ElMessage.success).toHaveBeenCalledWith('入库已确认，已发放 30 积分')
  })

  it('额外奖励上限为零仍可发放基础分', async () => {
    await render(true)
    api.mockResolvedValueOnce({ ...detail, status: 'awaiting_import', attemptId: 'done', bonusLimit: 0 })
    await click('查看详情')
    api.mockResolvedValueOnce({ id: item.id, status: 'approved', awardedPoints: 10 })
    await click('确认入库并发分')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({
      data: expect.objectContaining({ bonusPoints: 0 }),
    }))
  })

  it.each([[10, 0], [30, 20]])('已通过记录显示到账总额 %i，零奖励不展示', async (awardedPoints, bonusPoints) => {
    await render(false, { ...item, status: 'approved', awardedPoints, bonusPoints })
    expect(wrapper.text()).toContain(`获得 ${awardedPoints} 积分`)
    expect(wrapper.text().includes('额外奖励')).toBe(bonusPoints > 0)
  })

  it('驳回必填原因，提交附带当前状态及尝试标识', async () => {
    await render(true)
    api.mockResolvedValueOnce(detail)
    await click('查看详情')
    await click('驳回投稿')
    expect(wrapper.get<HTMLButtonElement>('[data-test="reject"]').element.disabled).toBe(true)
    await wrapper.get('[data-test="reason"]').setValue('已有版本')
    api.mockResolvedValueOnce({ ...item, status: 'rejected' })
    await click('确认驳回')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({
      url: admin + '/r%2F1/reject', method: 'post', data: { reviewNote: '已有版本', expectedStatus: 'pending', expectedAttemptId: '' },
    }))
  })
})
