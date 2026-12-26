import { defineComponent, h, reactive } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { request } from '@/api/request'
import { getUsers } from '@/api/admin'
import SubmissionCenterView from './SubmissionCenterView.vue'

const auth = reactive({
  currentUserId: 'me', isUser: true, isAdmin: false, token: 'op', permitted: true,
  can(action: string) { return this.isAdmin || (this.permitted && ['user.read', 'submission.review'].includes(action)) },
})
const route = reactive({ query: { tab: 'points', source: 'bookmark' } })
const replace = vi.fn(({ query }) => { route.query = query })
vi.mock('@/store/auth', () => ({ useAuthStore: () => auth }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace }) }))
vi.mock('@/api/request', () => ({ request: vi.fn() }))
vi.mock('@/api/admin', () => ({ getUsers: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessage: { success: vi.fn(), warning: vi.fn() } }))

const ledger = {
  userId: 'me', balance: 30, businessTimezone: 'Asia/Tokyo', page: 1, totalPages: 1, total: 1, pageSize: 20,
  data: [{ id: 'l1', delta: 30, balanceAfter: 30, reasonType: 'submission_approved', refId: 'r1', basePoints: 10, bonusPoints: 20, createdAt: '2026-12-20T01:00:00Z' }],
}
const api = vi.mocked(request)
let w: VueWrapper

function show(review = false, row: object = ledger.data[0]!) {
  const column = defineComponent({ setup(_, { slots }) { return () => h('div', slots.default?.({ row })) } })
  const input = { props: ['modelValue'], template: '<input :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />' }
  w = mount(SubmissionCenterView, {
    props: { review },
    global: {
      directives: { loading: () => {} },
      stubs: {
        'el-table-column': column, 'el-table': { template: '<div><slot /></div>' }, 'el-pagination': true,
        'el-form-item': { template: '<div><slot /></div>' }, 'el-form': { template: '<form><slot /></form>' },
        'el-select': { ...input, name: 'ElSelect', props: ['modelValue', 'remoteMethod'] }, 'el-option': true,
        'el-input': input, 'el-input-number': input, 'el-icon': true,
        EmberFormDialog: { template: '<section><slot /><slot name="footer" /></section>' },
        EmberSegmentTabs: { template: '<button @click="$emit(\'change\', \'submissions\')">投稿记录</button>' },
        HiddenLibraryShop: { template: '<div>个人兑换页</div>' },
        HiddenLibrarySettings: { template: '<div>配置页</div>' },
        HiddenLibraryGrants: { template: '<div>授权页</div>' },
        ResourceSubmissionsView: { template: '<button @click="$emit(\'points\', {userId:\'other\', username:\'member\', canReview:true})">查积分</button>' },
      },
    },
  })
  return flushPromises()
}

async function click(label: string) {
  const button = w.findAll('button').find(node => node.text().includes(label))
  expect(button, label).toBeDefined()
  await button!.trigger('click')
  await flushPromises()
}

describe('积分账户', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    auth.currentUserId = 'me'
    auth.permitted = true
    auth.isAdmin = false
    auth.isUser = true
    route.query = { tab: 'points', source: 'bookmark' }
    api.mockResolvedValue(ledger)
  })
  afterEach(() => w.unmount())

  it('个人可从 Mini App 深链进入兑换，运营在后台回落到投稿审核', async () => {
    route.query.tab = 'libraries'
    await show()
    expect(w.text()).toContain('个人兑换页')
    await w.setProps({ review: true })
    await flushPromises()
    expect(w.text()).toContain('查积分')
    expect(w.text()).not.toContain('配置页')
    expect(route.query.tab).toBe('submissions')
    auth.isAdmin = true
    auth.isUser = false
    route.query.tab = 'libraries'
    await flushPromises()
    expect(w.text()).toContain('配置页')
    route.query.tab = 'grants'
    await flushPromises()
    expect(w.text()).toContain('授权页')
    auth.isAdmin = false
    await flushPromises()
    expect(w.text()).not.toContain('授权页')
    expect(api).not.toHaveBeenCalled()
  })

  it.each([true, false])('展示成交当时的兑换包与期限，有成员快照 %s', async hasMembers => {
    await show(false, { ...ledger.data[0], delta: -10, reasonType: 'hidden_library_redeem', redemption: {
      libraryName: '历史名称', durationDays: 30, expiresAt: '2031-02-01T01:00:00Z',
      members: hasMembers ? [{ libraryName: '电影' }, { libraryName: '剧集' }] : undefined,
    } })
    expect(w.text()).toContain('历史名称')
    expect(w.text()).toContain('2031/02/01 10:00')
    expect(w.text().includes('电影、剧集')).toBe(hasMembers)
  })

  it('个人直达明细只请求本人积分，展示实际到账、非零奖励和业务时间', async () => {
    await show()
    expect(api).toHaveBeenCalledOnce()
    expect(api).toHaveBeenCalledWith({ url: '/user/points', method: 'get', params: { page: 1, pageSize: 20 } })
    expect(w.text()).toContain('可用积分')
    expect(w.text()).toContain('+30')
    expect(w.text()).toContain('其中额外奖励 20')
    expect(w.text()).toContain('10:00')
    expect(w.text()).not.toContain('调整积分')
    await click('投稿记录')
    expect(replace).toHaveBeenCalledWith({ query: { tab: 'submissions', source: 'bookmark' } })
  })

  it('运营只读投稿人的积分，撤权后立即清空', async () => {
    route.query.tab = 'submissions'
    api.mockResolvedValue({ ...ledger, userId: 'other' })
    await show(true)
    await click('查积分')
    expect(api).toHaveBeenCalledWith(expect.objectContaining({ url: '/admin/users/other/points' }))
    expect(w.text()).toContain('member')
    expect(w.text()).not.toContain('调整积分')
    auth.permitted = false
    await flushPromises()
    expect(w.text()).not.toContain('member')
    expect(w.text()).not.toContain('可用积分')
  })

  it('会员搜索过滤管理员和自己，未选会员前不发管理流水请求', async () => {
    await show(true)
    expect(api).not.toHaveBeenCalled()
    vi.mocked(getUsers).mockResolvedValue({
      data: [{ id: 'me', role: 'user' }, { id: 'other', role: 'user', username: 'member' }, { id: 'admin', role: 'admin' }],
    } as never)
    const select = w.getComponent({ name: 'ElSelect' })
    await select.props('remoteMethod')('mem')
    expect(getUsers).toHaveBeenCalledWith(expect.objectContaining({ search: 'mem' }))
    await select.vm.$emit('update:modelValue', 'me')
    await flushPromises()
    expect(api).not.toHaveBeenCalled()
    api.mockResolvedValue({ ...ledger, userId: 'other' })
    await select.vm.$emit('update:modelValue', 'other')
    await flushPromises()
    expect(api).toHaveBeenCalledOnce()
  })

  /** 以一次无响应的扣减请求进入待核对状态。 */
  async function timeoutAdjustment() {
    auth.isAdmin = true
    auth.isUser = false
    route.query.tab = 'submissions'
    api.mockResolvedValue({ ...ledger, userId: 'other' })
    await show(true)
    await click('查积分')
    await click('调整积分')
    await w.get('[data-test="delta"]').setValue('-30')
    await w.get('[data-test="reason"]').setValue('调整')
    api.mockRejectedValueOnce(new Error('timeout'))
    await click('确认调整')
  }

  it.each([
    [400, 'invalid_adjustment'],
    [409, 'point_balance_out_of_range'],
  ])('未知结果重试获明确拒绝 %i 后保留输入、刷新余额并为修正生成新键', async (status, code) => {
    await timeoutAdjustment()
    api.mockRejectedValueOnce({ response: { status, data: { code } } })
      .mockResolvedValueOnce({ ...ledger, userId: 'other', balance: 5 })
    await click('重试调账')
    expect(w.text()).not.toContain('核对上次调账')
    expect(w.text()).toContain('当前余额 5 积分')
    const input = w.get<HTMLInputElement>('[data-test="delta"]')
    expect(input.element.value).toBe('-30')
    expect(w.get<HTMLInputElement>('[data-test="reason"]').element.value).toBe('调整')
    expect(w.get<HTMLButtonElement>('[data-test="save-points"]').element.disabled).toBe(true)
    await input.setValue('-5')
    await click('确认调整')
    const writes = api.mock.calls.filter(([config]) => config.method === 'post')
    expect(writes).toHaveLength(3)
    expect(writes[0]).toEqual(writes[1])
    expect(writes[2]?.[0].data.idempotencyKey).not.toBe(writes[0]?.[0].data.idempotencyKey)
  })

  it('拒绝后刷新失败保留输入，重新获取余额前不允许提交', async () => {
    await timeoutAdjustment()
    api.mockRejectedValueOnce({ response: { status: 409, data: { code: 'point_balance_out_of_range' } } })
      .mockRejectedValueOnce(new Error('timeout'))
    await click('重试调账')
    expect(w.get<HTMLInputElement>('[data-test="delta"]').element.value).toBe('-30')
    expect(w.get<HTMLButtonElement>('[data-test="save-points"]').element.disabled).toBe(true)
    await click('刷新余额')
    expect(w.get<HTMLButtonElement>('[data-test="save-points"]').element.disabled).toBe(false)
  })

  it('鉴权、非余额冲突和未知错误不释放待核对的交易', async () => {
    await timeoutAdjustment()
    for (const status of [401, 403, 409, 400, 502]) {
      api.mockRejectedValueOnce({ response: { status, data: { error: '重复请求的参数不一致' } } })
      await click('重试调账')
      expect(w.text()).toContain('核对上次调账')
      expect(api.mock.calls.at(-1)).toEqual(api.mock.calls[1])
    }
  })

  it('调账超时关闭后重新核对余额，重新打开只允许重放原键', async () => {
    await timeoutAdjustment()
    api.mockResolvedValue({ ...ledger, userId: 'other', balance: 0 })
    await click('取消')
    expect(api).toHaveBeenLastCalledWith({ method: 'get', url: '/admin/users/other/points', params: { page: 1, pageSize: 20 } })
    await click('核对上次调账')
    expect(w.get<HTMLInputElement>('[data-test="delta"]').element.value).toBe('-30')
    api.mockResolvedValueOnce({ ...ledger.data[0], delta: -30, balanceAfter: 0 })
    await click('重试调账')
    const writes = api.mock.calls.filter(([config]) => config.method === 'post')
    expect(writes).toHaveLength(2)
    expect(writes[1]).toEqual(writes[0])
    expect(w.text()).not.toContain('核对上次调账')
  })

  it('超级管理员调账要求非零有效变动和原因，网络重试复用原键', async () => {
    auth.isAdmin = true
    auth.isUser = false
    route.query.tab = 'submissions'
    api.mockResolvedValue({ ...ledger, userId: 'other' })
    await show(true)
    await click('查积分')
    await click('调整积分')
    const submit = () => w.get<HTMLButtonElement>('[data-test="save-points"]')
    await w.get('[data-test="delta"]').setValue('-31')
    expect(submit().element.disabled).toBe(true)
    await w.get('[data-test="reason"]').setValue('测试调整')
    expect(submit().element.disabled).toBe(true)
    await w.get('[data-test="delta"]').setValue('-3')
    expect(submit().element.disabled).toBe(false)
    api.mockRejectedValueOnce(new Error('timeout'))
    await submit().trigger('click')
    await flushPromises()
    api.mockResolvedValueOnce({ ...ledger.data[0], delta: -3, balanceAfter: 27 })
    await submit().trigger('click')
    await flushPromises()
    const writes = api.mock.calls.filter(([config]) => config.method === 'post')
    expect(writes).toHaveLength(2)
    expect(writes[0]).toEqual(writes[1])
    expect(writes[0]?.[0]).toEqual({
      method: 'post', url: '/admin/users/other/points/adjust',
      data: { delta: -3, reason: '测试调整', idempotencyKey: expect.stringMatching(/^[a-f0-9]{32}$/) },
    })
    expect(w.find('[data-test="save-points"]').exists()).toBe(false)
  })
})
