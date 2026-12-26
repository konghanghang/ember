import { defineComponent, h, reactive } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ElMessage } from 'element-plus'
import { request } from '@/api/request'
import { getAdminMediaLibraries } from '@/api/admin'
import HiddenLibraryShop from './HiddenLibraryShop.vue'
import HiddenLibrarySettings from './HiddenLibrarySettings.vue'
import HiddenLibraryGrants from './HiddenLibraryGrants.vue'

const auth = reactive({ currentUserId: 'u1', token: 'session', isUser: true, isAdmin: false })
const profile = reactive({ profile: { telegramId: 1, username: 'member', id: 'u1' } })
const mini = reactive({ active: false, user: 1 })
vi.mock('@/store/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/store/user', () => ({ useUserStore: () => profile }))
vi.mock('@/utils/telegram-webapp', () => ({ isTelegramMiniApp: () => mini.active, getTelegramWebAppUserId: () => mini.user }))
vi.mock('@/api/request', () => ({ request: vi.fn() }))
vi.mock('@/api/admin', () => ({ getAdminMediaLibraries: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessage: { warning: vi.fn(), success: vi.fn(), error: vi.fn() } }))

const api = vi.mocked(request)
const movie = { libraryId: 'film', libraryName: '电影', libraryType: 'movies' }
const tv = { libraryId: 'tv', libraryName: '剧集', libraryType: 'tvshows' }
const library = {
  configVersion: 7, members: [movie, tv], ownedLibraryIds: ['film'], projectedExpiresAt: '2031-02-01T01:00:00Z', activeCount: 5,
  libraryId: 'test/a', libraryName: '影音包', libraryType: 'movies', pointsPerMonth: 30, sortOrder: 0,
  enabled: true, unavailable: false, included: false, version: 0, status: 'none', description: '介绍',
}
const shop = { data: [library], balance: 60, durationDays: 30, eligible: true, enabled: true, businessTimezone: 'Asia/Tokyo', syncStatus: 'synced' }
const grant = { ...library, id: 'grant/1', version: 2, status: 'active', syncStatus: 'failed', username: 'member', expiresAt: '2030-01-01T01:00:00Z' }
let wrapper: VueWrapper

/** 使用同一套表格、表单替身驱动页面与真实 API 适配层。 */
function render(view: typeof HiddenLibraryShop, row = {}) {
  const column = defineComponent({ setup(_, { slots }) { return () => h('div', slots.default?.({ row })) } })
  const input = { props: ['modelValue'], template: '<input :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />' }
  wrapper = mount(view, {
    global: {
      directives: { loading: () => {} },
      stubs: {
        'el-table-column': column, 'el-table': { template: '<div><slot /></div>' }, 'el-pagination': true,
        'el-form-item': { template: '<div><slot /></div>' }, 'el-form': { template: '<form><slot /></form>' },
        'el-select': { props: ['modelValue'], template: `<select :value="modelValue" @change="$emit('update:modelValue', Array.from($event.target.selectedOptions, option => option.value))"><slot /></select>` },
        'el-option': { props: ['label', 'value'], template: '<option :value="value">{{ label }}</option>' },
        'el-input': input, 'el-input-number': input, 'el-switch': true, 'el-icon': true,
        EmberSearchInput: input, EmberSelectField: input,
        EmberFormDialog: { template: '<section role="dialog"><slot /><slot name="footer" /></section>' },
      },
    },
  })
  return flushPromises()
}

/** 按可见按钮文案操作并等待请求完成。 */
async function click(text: string) {
  const b = wrapper.findAll('button').find(node => node.text().includes(text))
  expect(b, text).toBeDefined()
  await b!.trigger('click')
  await flushPromises()
}

describe('兑换包与授权', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    auth.isAdmin = false
    auth.isUser = true
    mini.active = false
    mini.user = 1
    api.mockResolvedValue(shop)
    vi.mocked(getAdminMediaLibraries).mockResolvedValue({ data: [
      { id: 'film', name: '电影', type: 'movies' }, { id: 'tv', name: '剧集', type: 'tvshows' },
      { id: 'doc', name: '纪录片', type: 'movies' }, { id: 'skip', name: '系统合集', type: 'boxsets' },
    ] })
  })
  afterEach(() => wrapper.unmount())

  it('套餐已包含、停售、不可用、余额不足或无兑换资格不扣分，已有授权仍显示期限', async () => {
    api.mockResolvedValue({
      ...shop, balance: 0, syncStatus: 'awaiting_expiry', data: [
        { ...library, libraryId: 'a', included: true },
        { ...grant, libraryId: 'b', enabled: false },
        { ...library, libraryId: 'c', unavailable: true },
        library,
      ],
    })
    await render(HiddenLibraryShop)
    expect(wrapper.text()).toContain('待回收')
    expect(wrapper.text()).toContain('套餐已包含')
    expect(wrapper.text()).toContain('暂停兑换')
    expect(wrapper.text()).toContain('暂不可用')
    expect(wrapper.text()).toContain('积分不足')
    expect(wrapper.text()).toContain('10:00')
    expect(wrapper.findAll('button').filter(b => !b.element.disabled && /兑换|续期/.test(b.text()))).toHaveLength(0)
    api.mockResolvedValue({ ...shop, eligible: false })
    await click('刷新')
    expect(wrapper.findAll('button').filter(b => !b.element.disabled && /兑换|续期/.test(b.text()))).toHaveLength(0)
    expect(api.mock.calls.every(([c]) => c.method === 'get')).toBe(true)
  })

  it('重试超时的兑换使用原报价、版本和幂等键，Emby 同步失败时不误报已同步', async () => {
    await render(HiddenLibraryShop)
    await click('兑换 30 天')
    api.mockRejectedValueOnce(new Error('timeout'))
    await click('确认兑换')
    api.mockResolvedValueOnce({ id: 'g', version: 1, libraryId: library.libraryId, syncStatus: 'failed', balanceAfter: 30, expiresAt: grant.expiresAt })
    await click('重试原请求')
    const writes = api.mock.calls.filter(([c]) => c.method === 'post')
    expect(writes).toHaveLength(2)
    expect(writes[0]).toEqual(writes[1])
    expect(writes[0]?.[0]).toEqual({
      url: '/user/hidden-libraries/test%2Fa/redeem', method: 'post',
      data: { durationDays: 30, pointsPerMonth: 30, version: 0, configVersion: 7, idempotencyKey: expect.stringMatching(/^[a-z0-9_-]{8,100}$/i) },
    })
    expect(ElMessage.warning).toHaveBeenCalledWith(expect.stringContaining('同步失败'))
  })

  it('续期报价过期时关闭旧确认并读取新周期，不自动续期', async () => {
    api.mockResolvedValue({ ...shop, data: [grant] })
    await render(HiddenLibraryShop)
    await click('续期 30 天')
    api.mockRejectedValueOnce({ response: { status: 409 } }).mockResolvedValueOnce({ ...shop, data: [grant], durationDays: 45 })
    await click('确认续期')
    expect(wrapper.text()).toContain('续期 45 天')
    expect(wrapper.text()).not.toContain('确认续期')
    expect(api.mock.calls.filter(([c]) => c.method === 'post')).toHaveLength(1)
  })

  it('Mini App 与绑定账号不一致时不读取旧会员的可兑换资料', async () => {
    mini.active = true
    mini.user = 2
    await render(HiddenLibraryShop)
    expect(api).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Telegram')
  })

  it.each([HiddenLibrarySettings, HiddenLibraryGrants])('运营直达管理分段不预取数据', async view => {
    await render(view)
    expect(api).not.toHaveBeenCalled()
    expect(getAdminMediaLibraries).not.toHaveBeenCalled()
  })

  it('可选择其他包已有的库，排除系统合集，新建多库包按包提交', async () => {
    auth.isAdmin = true
    await render(HiddenLibrarySettings, library)
    await click('新增兑换包')
    expect(wrapper.text()).not.toContain('系统合集')
    await wrapper.get('[data-test="package-name"]').setValue('  新包 ')
    await wrapper.get('[data-test="price"]').setValue('15')
    await click('保存配置')
    expect(api).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-test="library-id"]').setValue(['film', 'doc'])
    await click('保存配置')
    expect(api).toHaveBeenCalledWith({
      method: 'post', url: '/admin/hidden-libraries',
      data: { libraryName: '新包', libraryIds: ['film', 'doc'], configVersion: 0, pointsPerMonth: 15, sortOrder: 0, description: '', enabled: true },
    })
  })

  it('单库包创建超时只刷新目录核对，不直接重发创建请求', async () => {
    auth.isAdmin = true
    await render(HiddenLibrarySettings, library)
    await click('新增兑换包')
    await wrapper.get('[data-test="package-name"]').setValue('电影包')
    await wrapper.get('[data-test="price"]').setValue('15')
    await wrapper.get('[data-test="library-id"]').setValue(['film'])
    api.mockRejectedValueOnce(new Error('timeout'))
    await click('保存配置')
    expect(api.mock.calls.map(([c]) => c.method)).toEqual(['get', 'post', 'get'])
    expect(api.mock.calls[1]?.[0].data.libraryIds).toEqual(['film'])
    expect(wrapper.find('[role=dialog]').exists()).toBe(false)
  })

  it('零持有人也是明确的影响人数，仍需管理员确认', async () => {
    auth.isAdmin = true
    await render(HiddenLibrarySettings, { ...library, activeCount: 0 })
    await click('编辑')
    await wrapper.get('[data-test="library-id"]').setValue(['film'])
    expect(wrapper.get('[role=dialog]').text()).toContain('0 人')
    await wrapper.get('[data-test="confirm-change"]').setValue(true)
    await click('保存配置')
    expect(api.mock.calls[1]?.[0].data.confirmedActiveCount).toBe(0)
  })

  it('成员变更必须按最新增删项与人数确认，冲突后重新加载', async () => {
    auth.isAdmin = true
    await render(HiddenLibrarySettings, library)
    await click('编辑')
    const select = wrapper.get('[data-test="library-id"]')
    await select.setValue(['film', 'doc'])
    const dialog = wrapper.get('[role=dialog]')
    expect(dialog.text()).toContain('新增 纪录片')
    expect(dialog.text()).toContain('移除 剧集')
    expect(dialog.text()).toContain('5 人')
    await click('保存配置')
    expect(api).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-test="confirm-change"]').setValue(true)
    await select.setValue(['doc'])
    expect(wrapper.get<HTMLInputElement>('[data-test="confirm-change"]').element.checked).toBe(false)
    await wrapper.get('[data-test="confirm-change"]').setValue(true)
    api.mockRejectedValueOnce({ response: { status: 409 } })
    await click('保存配置')
    expect(api.mock.calls[1]?.[0]).toMatchObject({
      method: 'put', url: '/admin/hidden-libraries/test%2Fa',
      data: { libraryIds: ['doc'], configVersion: 7, confirmedActiveCount: 5 },
    })
    expect(api.mock.calls[2]?.[0].method).toBe('get')
    expect(wrapper.find('[data-test="confirm-change"]').exists()).toBe(false)
  })

  it('其他包完全重叠时原价兑换，配置版本变更后需要重新确认并换键', async () => {
    const overlap = { ...library, ownedLibraryIds: ['film', 'tv'] }
    api.mockResolvedValue({ ...shop, data: [overlap] })
    await render(HiddenLibraryShop)
    await click('兑换 30 天')
    const dialog = wrapper.get('[role=dialog]')
    expect(dialog.text()).toContain('已拥有 电影、剧集')
    expect(dialog.text()).toContain('扣除 30 积分')
    expect(dialog.text()).toContain('2031/02/01 10:00')
    api.mockRejectedValueOnce({ response: { status: 409 } })
      .mockResolvedValueOnce({ ...shop, data: [{ ...library, configVersion: 8 }] })
    await click('确认兑换')
    expect(wrapper.text()).not.toContain('确认兑换')
    await click('兑换 30 天')
    expect(wrapper.get('[role=dialog]').text()).toContain('已拥有 电影')
    await click('确认兑换')
    const writes = api.mock.calls.filter(([c]) => c.method === 'post')
    expect(writes[1]?.[0].data.configVersion).toBe(8)
    expect(writes[1]?.[0].data.idempotencyKey).not.toBe(writes[0]?.[0].data.idempotencyKey)
  })

  it('撤销按授权 ID 和版本提交，原因必填，撤权清空弹窗', async () => {
    auth.isAdmin = true
    api.mockImplementation(async ({ url }) => url?.includes('grants') ? { ...shop, data: [grant], total: 1 } : shop)
    await render(HiddenLibraryGrants, grant)
    await click('撤销授权')
    expect(wrapper.get<HTMLButtonElement>('[data-test="revoke"]').element.disabled).toBe(true)
    await wrapper.get('[data-test="reason"]').setValue('已核实')
    api.mockResolvedValueOnce({ id: grant.id, version: 3, syncStatus: 'synced' })
    await click('确认撤销')
    expect(api).toHaveBeenCalledWith({ url: '/admin/hidden-library-grants/grant%2F1/revoke', method: 'post', data: { version: 2, reason: '已核实' } })
    await click('撤销授权')
    auth.isAdmin = false
    await flushPromises()
    expect(wrapper.find('[data-test="revoke"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('member')
  })

  it('关闭未知结果后重查，重新确认同一报价保留幂等键，版本变化后使用新键', async () => {
    await render(HiddenLibraryShop)
    await click('兑换 30 天')
    api.mockRejectedValueOnce(new Error('timeout'))
    await click('确认兑换')
    await click('取消')
    expect(api.mock.calls.at(-1)?.[0].method).toBe('get')
    await click('兑换 30 天')
    api.mockResolvedValueOnce({ syncStatus: 'pending' }).mockResolvedValueOnce({ ...shop, data: [grant] })
    await click('确认兑换')
    await click('续期 30 天')
    api.mockResolvedValueOnce({ syncStatus: 'synced' })
    await click('确认续期')
    const writes = api.mock.calls.filter(([c]) => c.method === 'post')
    expect(writes[1]).toEqual(writes[0])
    expect(writes[2]?.[0].data.idempotencyKey).not.toBe(writes[0]?.[0].data.idempotencyKey)
    expect(writes[2]?.[0].data.version).toBe(grant.version)
  })

  it('仅改价无需确认持有人数，失败可重试，目标保持原包', async () => {
    auth.isAdmin = true
    await render(HiddenLibrarySettings, library)
    await click('编辑')
    expect(wrapper.find('[data-test="confirm-change"]').exists()).toBe(false)
    await wrapper.get('[data-test="price"]').setValue('0')
    await click('保存配置')
    expect(api).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-test="price"]').setValue('22')
    api.mockRejectedValueOnce(new Error('timeout'))
    await click('保存配置')
    await click('保存配置')
    expect(api.mock.calls[1]?.[0]).toEqual({
      method: 'put', url: '/admin/hidden-libraries/test%2Fa',
      data: { libraryIds: ['film', 'tv'], libraryName: '影音包', configVersion: 7, pointsPerMonth: 22, enabled: true, description: '介绍', sortOrder: 0 },
    })
    expect(api.mock.calls[2]).toEqual(api.mock.calls[1])
  })

  it('筛选和重置授权记录，撤销冲突后重读版本且不重放', async () => {
    auth.isAdmin = true
    api.mockImplementation(async ({ url }) => url?.includes('grants') ? { ...shop, data: [grant], total: 1 } : shop)
    await render(HiddenLibraryGrants, grant)
    await wrapper.get('[data-test="username"]').setValue(' bob ')
    await click('查询')
    expect(api.mock.calls.at(-1)?.[0].params).toMatchObject({ username: 'bob', page: 1 })
    await click('重置')
    expect(api.mock.calls.at(-1)?.[0].params.username).toBeUndefined()
    await click('撤销授权')
    await wrapper.get('[data-test="reason"]').setValue('已核实')
    api.mockRejectedValueOnce({ response: { status: 409 } })
    await click('确认撤销')
    expect(wrapper.find('[data-test="revoke"]').exists()).toBe(false)
    expect(api.mock.calls.at(-1)?.[0].url).toBe('/admin/hidden-library-grants')
    expect(api.mock.calls.filter(([c]) => c.method === 'post')).toHaveLength(1)
  })
})
