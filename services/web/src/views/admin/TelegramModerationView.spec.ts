import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import TelegramModerationView from './TelegramModerationView.vue'

const getTelegramKeywordRulesMock = vi.fn()
const getTelegramGroupVerificationsMock = vi.fn()
const getTelegramGroupBansMock = vi.fn()
const unbanTelegramGroupMemberMock = vi.fn()

vi.mock('@/api/admin', () => ({
  getTelegramKeywordRules: (...args: any[]) => getTelegramKeywordRulesMock(...args),
  createTelegramKeywordRule: vi.fn(),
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

describe('TelegramModerationView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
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

  it('fetches keyword rules on mount and renders rule title', async () => {
    const wrapper = mount(TelegramModerationView, {
      global: {
        directives: { loading: () => {} },
        stubs: {
          EmberPageHeaderCard: { template: '<div><h1>{{ title }}</h1><slot name="actions" /></div>', props: ['title'] },
          EmberEmptyStateCard: true,
          EmberFormDialog: true,
          'el-tabs': { template: '<div><slot /></div>' },
          'el-tab-pane': { template: '<div><slot /></div>' },
          'el-table': { template: '<div>{{ JSON.stringify(data) }}</div>', props: ['data'] },
          'el-table-column': true,
          'el-button': { template: '<button><slot /></button>' },
          'el-tag': true,
          'el-select': true,
          'el-option': true,
          'el-input': true,
          'el-input-number': true,
          'el-switch': true,
          'el-form': true,
          'el-form-item': true,
          'el-pagination': true
        }
      }
    })

    await flushPromises()
    expect(getTelegramKeywordRulesMock).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('Telegram 群管')
    expect(wrapper.text()).toContain('续费指引')
  })
})
