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
const library = {
  libraryId: 'test/a', libraryName: '纪录片', libraryType: 'movies', pointsPerMonth: 30, sortOrder: 0,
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
        'el-select': { props: ['modelValue'], template: `<select :value="modelValue" @change="$emit('update:modelValue', $event.target.value)"><slot /></select>` },
        'el-option': { props: ['label', 'value'], template: '<option :value="value">{{ label }}</option>' },
        'el-input': input, 'el-input-number': input, 'el-switch': true, 'el-icon': true,
        EmberSearchInput: input, EmberSelectField: input,
        EmberFormDialog: { template: '<section><slot /><slot name="footer" /></section>' },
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

describe('隐藏库兑换与授权', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    auth.isAdmin = false
    auth.isUser = true
    mini.active = false
    mini.user = 1
    api.mockResolvedValue(shop)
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
      data: { durationDays: 30, pointsPerMonth: 30, version: 0, idempotencyKey: expect.stringMatching(/^[a-z0-9_-]{8,100}$/i) },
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

  it('已有配置的库与合集不能重复新增，保存只传允许的字段', async () => {
    auth.isAdmin = true
    vi.mocked(getAdminMediaLibraries).mockResolvedValue({ data: [
      { id: 'test/a', name: '已添加', type: 'movies' }, { id: 'extra', name: '可添加', type: 'movies' },
      { id: 'skip', name: '系统合集', type: 'boxsets' },
    ] })
    await render(HiddenLibrarySettings, library)
    await click('新增隐藏库')
    expect(wrapper.text()).not.toMatch(/已添加|系统合集/)
    expect(wrapper.text()).toContain('可添加')
    await wrapper.get('[data-test="library-id"]').setValue('extra')
    await wrapper.get('[data-test="price"]').setValue('15')
    await click('保存配置')
    expect(api).toHaveBeenCalledWith({
      method: 'put', url: '/admin/hidden-libraries/extra',
      data: { pointsPerMonth: 15, sortOrder: 0, description: '', enabled: true },
    })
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

  it('编辑不读取候选库，失败时可修改重试，目标保持原媒体库', async () => {
    auth.isAdmin = true
    await render(HiddenLibrarySettings, library)
    await click('编辑')
    expect(getAdminMediaLibraries).not.toHaveBeenCalled()
    expect(wrapper.find('[data-test="library-id"]').exists()).toBe(false)
    await wrapper.get('[data-test="price"]').setValue('0')
    await click('保存配置')
    expect(api).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-test="price"]').setValue('22')
    api.mockRejectedValueOnce(new Error('timeout'))
    await click('保存配置')
    await click('保存配置')
    expect(api.mock.calls[1]?.[0]).toEqual({
      method: 'put', url: '/admin/hidden-libraries/test%2Fa',
      data: { pointsPerMonth: 22, enabled: true, description: '介绍', sortOrder: 0 },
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
