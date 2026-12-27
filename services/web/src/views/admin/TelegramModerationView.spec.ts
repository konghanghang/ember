import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { reactive } from 'vue'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import TelegramModerationView from './TelegramModerationView.vue'

const routeState = reactive<{ query: Record<string, any> }>({ query: {} })
const routerReplaceMock = vi.fn(async (target: { query?: Record<string, any> }) => {
  routeState.query = { ...(target.query || {}) }
})

const viewer = vi.hoisted(() => ({ isAdmin: true, can: () => true }))
vi.mock('@/store/auth', () => ({ useAuthStore: () => viewer }))

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
  useRouter: () => ({ replace: routerReplaceMock })
}))

const getTelegramKeywordRulesMock = vi.fn()
const createTelegramKeywordRuleMock = vi.fn()
const getTelegramGroupVerificationsMock = vi.fn()
const getTelegramGroupBansMock = vi.fn()
const unbanTelegramGroupMemberMock = vi.fn()

vi.mock('@/api/admin', () => ({
  getTelegramKeywordRules: (...args: any[]) => getTelegramKeywordRulesMock(...args),
  createTelegramKeywordRule: (...args: any[]) => createTelegramKeywordRuleMock(...args),
  updateTelegramKeywordRule: vi.fn(),
  deleteTelegramKeywordRule: vi.fn(),
  getTelegramGroupVerifications: (...args: any[]) => getTelegramGroupVerificationsMock(...args),
  getTelegramGroupBans: (...args: any[]) => getTelegramGroupBansMock(...args),
  unbanTelegramGroupMember: (...args: any[]) => unbanTelegramGroupMemberMock(...args)
}))

vi.mock('element-plus', () => ({
  ElMessage: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
  ElMessageBox: { confirm: vi.fn().mockResolvedValue('confirm') }
}))

const globalStubs = {
  EmberPageHeaderCard: {
    template: '<div><h1 v-if="!hideTitle">{{ title }}</h1><slot name="titleSuffix" /><slot name="actions" /><slot /></div>',
    props: ['title', 'hideTitle']
  },
  EmberSegmentTabs: {
    template: '<div><button v-for="t in tabs" :key="t.key" :data-tab="t.key" @click="$emit(\'change\', t.key)">{{ t.label }}</button></div>',
    props: ['modelValue', 'tabs', 'ariaLabel'],
    emits: ['change']
  },
  EmberFilterPanel: {
    template: '<div><slot /><slot name="actions" /></div>'
  },
  EmberSearchInput: {
    template: '<input :value="modelValue" :placeholder="placeholder" @input="$emit(\'update:modelValue\', $event.target.value)" />',
    props: ['modelValue', 'label', 'placeholder', 'ariaLabel', 'icon'],
    emits: ['update:modelValue', 'enter']
  },
  EmberSelectField: {
    template: '<div><slot /></div>',
    props: ['modelValue', 'label', 'placeholder', 'icon']
  },
  EmberTableCard: {
    template: '<div>{{ JSON.stringify(data) }}<slot /><slot name="pagination" /></div>',
    props: ['data', 'loading']
  },
  EmberEmptyStateCard: {
    template: '<div>{{ title }}</div>',
    props: ['title', 'description', 'actionLabel']
  },
  EmberFormDialog: {
    template: '<div v-if="modelValue"><h2>{{ title }}</h2><slot /><slot name="footer" /></div>',
    props: ['modelValue', 'title', 'width']
  },
  'el-icon': { template: '<span><slot /></span>' },
  'el-table-column': true,
  'el-tag': true,
  'el-select': true,
  'el-option': true,
  'el-input': true,
  'el-input-number': true,
  'el-switch': true,
  'el-form': { template: '<form><slot /></form>' },
  'el-form-item': { template: '<div><slot /></div>' },
  'el-pagination': true,
  TelegramGroupSettingsPanel: { template: '<div data-testid="group-settings-panel" />' }
}

const recordStubs = {
  ...globalStubs,
  EmberTableCard: { props: ['data'], template: '<div v-if="data.length"><slot /></div>' },
  'el-table-column': {
    props: ['label'],
    template: '<div v-if="label === \'状态\' || label === \'来源\'"><slot :row="$parent.data[0]" /></div>'
  },
  'el-tag': { template: '<span><slot /></span>' }
}

describe('TelegramModerationView', () => {
  let activeWrapper: VueWrapper | null = null

  beforeEach(() => {
    vi.clearAllMocks()
    routeState.query = {}
    getTelegramKeywordRulesMock.mockResolvedValue({
      data: [
        {
          id: 'rule_1',
          name: '续费指引',
          matchType: 'contains',
          pattern: '续费',
          replyText: '请使用 /buy',
          replyButtons: [],
          cooldownSeconds: 10,
          deleteAfterSeconds: 30,
          priority: 10,
          enabled: true,
          createdAt: '2026-12-02T10:00:00Z',
          updatedAt: '2026-12-02T10:00:00Z'
        }
      ],
      total: 1
    })
    getTelegramGroupVerificationsMock.mockResolvedValue({ data: [], total: 0, page: 1, pageSize: 20 })
    getTelegramGroupBansMock.mockResolvedValue({ data: [], total: 0, page: 1, pageSize: 20 })
  })

  afterEach(() => {
    viewer.isAdmin = true
    activeWrapper?.unmount()
    activeWrapper = null
  })

  it('运营从设置深链进入时仅加载关键词', async () => {
    viewer.isAdmin = false
    routeState.query = { tab: 'settings' }
    activeWrapper = mount(TelegramModerationView, {
      global: { directives: { loading: () => {} }, stubs: globalStubs }
    })
    await flushPromises()
    expect(activeWrapper.find('[data-testid="group-settings-panel"]').exists()).toBe(false)
    expect(activeWrapper.find('[data-tab="settings"]').exists()).toBe(false)
    expect(getTelegramKeywordRulesMock).toHaveBeenCalledOnce()
    viewer.isAdmin = true
  })

  it('defaults to group settings tab without loading moderation lists', async () => {
    const wrapper = mount(TelegramModerationView, {
      global: {
        directives: { loading: () => {} },
        stubs: globalStubs
      }
    })
    activeWrapper = wrapper

    await flushPromises()
    expect(wrapper.find('[data-testid="group-settings-panel"]').exists()).toBe(true)
    expect(wrapper.findAll('button[data-tab]').map((b) => b.text())).toEqual(['入群设置', '关键词回复', '验证记录', '封禁名单'])
    expect(getTelegramKeywordRulesMock).not.toHaveBeenCalled()
    expect(getTelegramGroupVerificationsMock).not.toHaveBeenCalled()
    expect(getTelegramGroupBansMock).not.toHaveBeenCalled()
  })

  it('uses EmberSegmentTabs + EmberTableCard and loads keyword rules on mount', async () => {
    routeState.query = { tab: 'keywords' }
    const wrapper = mount(TelegramModerationView, {
      global: {
        directives: { loading: () => {} },
        stubs: globalStubs
      }
    })
    activeWrapper = wrapper

    await flushPromises()
    expect(getTelegramKeywordRulesMock).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('Telegram 群管')
    expect(wrapper.text()).toContain('续费指引')
    expect(wrapper.text()).toContain('共 1 条规则')
  })

  it('switches tab via route query and loads verifications and bans', async () => {
    const wrapper = mount(TelegramModerationView, {
      global: {
        directives: { loading: () => {} },
        stubs: globalStubs
      }
    })
    activeWrapper = wrapper

    await flushPromises()
    await wrapper.find('button[data-tab="verifications"]').trigger('click')
    await flushPromises()
    expect(routerReplaceMock).toHaveBeenCalledWith({ query: { tab: 'verifications' } })
    expect(getTelegramGroupVerificationsMock).toHaveBeenCalledTimes(1)

    await wrapper.find('button[data-tab="bans"]').trigger('click')
    await flushPromises()
    expect(routerReplaceMock).toHaveBeenCalledWith({ query: { tab: 'bans' } })
    expect(getTelegramGroupBansMock).toHaveBeenCalledTimes(1)
  })

  it.each([true, false])('申请验证记录展示来源和待核对状态，不新增审批入口，isAdmin=%s', async (isAdmin) => {
    viewer.isAdmin = isAdmin
    routeState.query = { tab: 'verifications' }
    getTelegramGroupVerificationsMock.mockResolvedValue({ data: [{ source: 'join_request', status: 'join_review' }], total: 1 })
    activeWrapper = mount(TelegramModerationView, { global: { stubs: recordStubs } })
    await flushPromises()
    expect(activeWrapper.text()).toContain('入群申请')
    expect(activeWrapper.text()).toContain('待核对')
    expect(activeWrapper.find('[value="join_review"]').exists()).toBe(true)
    expect(activeWrapper.findAll('button').some(button => /批准|拒绝/.test(button.text()))).toBe(false)
  })

  it('区分入群手动封禁的验证状态和封禁来源', async () => {
    routeState.query = { tab: 'verifications' }
    getTelegramGroupVerificationsMock.mockResolvedValue({ data: [{ status: 'manual_banned' }], total: 1 })
    getTelegramGroupBansMock.mockResolvedValue({ data: [{ source: 'verify_manual' }], total: 1 })
    activeWrapper = mount(TelegramModerationView, { global: { stubs: recordStubs } })
    await flushPromises()
    expect(activeWrapper.text()).toContain('直接入群')
    expect(activeWrapper.text()).toContain('管理员封禁')
    expect(activeWrapper.find('[value="manual_banned"]').exists()).toBe(true)
    await activeWrapper.get('button[data-tab="bans"]').trigger('click')
    await flushPromises()
    expect(activeWrapper.text()).toContain('入群封禁')
  })

  it('renders dialog footer buttons inside EmberFormDialog', async () => {
    routeState.query = { tab: 'keywords' }
    const wrapper = mount(TelegramModerationView, {
      global: {
        directives: { loading: () => {} },
        stubs: globalStubs
      }
    })
    activeWrapper = wrapper

    await flushPromises()
    const createBtn = wrapper.findAll('button').find((b) => b.text().includes('新增规则'))
    expect(createBtn).toBeTruthy()
    await createBtn!.trigger('click')
    expect(wrapper.text()).toContain('新增关键词规则')
    expect(wrapper.text()).toContain('取消')
    expect(wrapper.text()).toContain('创建规则')
  })
})
