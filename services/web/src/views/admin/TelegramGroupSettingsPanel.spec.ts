import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import TelegramGroupSettingsPanel from './TelegramGroupSettingsPanel.vue'
import type { AdminConfigItem } from '@/types/api'
import { getConfigs, updateConfig } from '@/api/admin'
import { ElMessage, ElMessageBox } from 'element-plus'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'

vi.mock('@/api/admin', () => ({
  getConfigs: vi.fn(),
  updateConfig: vi.fn(),
}))

vi.mock('vue-router', () => ({
  onBeforeRouteLeave: vi.fn(),
  onBeforeRouteUpdate: vi.fn(),
}))

const authState = vi.hoisted(() => ({ isAuthenticated: true, invalidateProtectionConfig: vi.fn() }))

vi.mock('@/store/auth', () => ({
  useAuthStore: () => authState,
}))

vi.mock('element-plus', () => ({
  ElMessage: {
    error: vi.fn(),
    info: vi.fn(),
    success: vi.fn(),
    warning: vi.fn(),
  },
  ElMessageBox: {
    confirm: vi.fn(),
  },
}))

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', slots.default?.())
  },
})

const ElInputStub = defineComponent({
  props: {
    modelValue: { type: String, default: '' },
    type: { type: String, default: 'text' },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () =>
      h(props.type === 'textarea' ? 'textarea' : 'input', {
        value: props.modelValue,
        onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
      })
  },
})

function createConfigItem(key: string, overrides: Partial<AdminConfigItem> = {}): AdminConfigItem {
  return {
    key,
    group: 'notification',
    groupLabel: '通知与 Bot',
    label: key,
    description: '',
    type: 'string',
    multiline: false,
    editable: true,
    sensitive: false,
    restartRequired: false,
    allowEmpty: true,
    emptyValueMode: 'disable',
    missingValueLevel: 'none',
    source: 'database',
    hasValue: true,
    value: '',
    ...overrides,
  }
}

function createConfigs(welcome = '欢迎 {names}'): AdminConfigItem[] {
  return [
    createConfigItem('BOT_NOTIFY_URL', { label: 'Bot 通知地址' }),
    createConfigItem('telegram_group_verify_enabled', { label: '入群网页验证开关', type: 'boolean', value: 'false' }),
    createConfigItem('telegram_group_verify_timeout_seconds', { label: '入群验证超时（秒）', type: 'integer', value: '300' }),
    createConfigItem('telegram_welcome_message_template', {
      label: 'Telegram 欢迎语模板',
      multiline: true,
      value: welcome,
    }),
    createConfigItem('notify_group_link', { label: '通知群组链接', type: 'url', value: 'https://t.me/demo' }),
  ]
}

function mountPanel() {
  return mount(TelegramGroupSettingsPanel, {
    global: {
      directives: { loading: { mounted() {}, updated() {} } },
      stubs: {
        EmberPageHeaderCard: {
          template: '<div><slot name="titleSuffix" /><slot name="actions" /></div>',
        },
        EmberEmptyStateCard: { template: '<div>{{ title }}</div>', props: ['title'] },
        'el-icon': passthroughStub,
        'el-tooltip': passthroughStub,
        'el-input': ElInputStub,
        'el-input-number': true,
        'el-switch': true,
      },
    },
  })
}

function findButton(wrapper: ReturnType<typeof mountPanel>, label: string) {
  const button = wrapper.findAll('button').find(item => item.text().includes(label))
  expect(button, `未找到按钮: ${label}`).toBeTruthy()
  return button!
}

type Guard = (...args: any[]) => boolean | Promise<boolean>

describe('TelegramGroupSettingsPanel', () => {
  afterEach(() => vi.restoreAllMocks())

  beforeEach(() => {
    vi.clearAllMocks()
    authState.isAuthenticated = true
    vi.mocked(getConfigs).mockReset()
    vi.mocked(updateConfig).mockReset()
    vi.mocked(ElMessageBox.confirm).mockReset()
  })

  it('只展示入群验证与欢迎语配置，修改后按组保存并重新拉取', async () => {
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({ data: createConfigs() })
      .mockResolvedValueOnce({ data: createConfigs('欢迎 {names}\n{notifyGroupLink}') })
    vi.mocked(updateConfig).mockResolvedValue(createConfigItem('telegram_welcome_message_template'))

    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('入群验证')
    expect(wrapper.text()).toContain('欢迎语')
    expect(wrapper.text()).toContain('通知群组链接')
    expect(wrapper.text()).not.toContain('Bot 通知地址')

    await wrapper.find('textarea').setValue('欢迎 {names}\n{notifyGroupLink}')
    await flushPromises()
    expect(wrapper.find('[data-testid="telegram-group-settings-save-bar"]').exists()).toBe(true)

    await findButton(wrapper, '保存入群设置').trigger('click')
    await flushPromises()

    expect(updateConfig).toHaveBeenCalledTimes(1)
    expect(updateConfig).toHaveBeenCalledWith('telegram_welcome_message_template', {
      value: '欢迎 {names}\n{notifyGroupLink}',
    })
    expect(ElMessage.success).toHaveBeenCalledWith('入群设置保存成功')
    expect(getConfigs).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-testid="telegram-group-settings-save-bar"]').exists()).toBe(false)
  })

  it('有未保存修改时切换分段或离开页面需确认，同分段更新与登出直接放行', async () => {
    vi.mocked(getConfigs).mockResolvedValue({ data: createConfigs() })

    const wrapper = mountPanel()
    await flushPromises()

    const updateGuard = vi.mocked(onBeforeRouteUpdate).mock.calls[0]?.[0] as unknown as Guard
    const leaveGuard = vi.mocked(onBeforeRouteLeave).mock.calls[0]?.[0] as unknown as Guard
    const settingsRoute = { query: { tab: 'settings' } }
    const keywordsRoute = { query: { tab: 'keywords' } }

    await expect(updateGuard(keywordsRoute, settingsRoute)).resolves.toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()

    await wrapper.find('textarea').setValue('新的欢迎语')
    await flushPromises()

    vi.mocked(ElMessageBox.confirm).mockRejectedValueOnce('cancel')
    await expect(updateGuard(keywordsRoute, settingsRoute)).resolves.toBe(false)
    expect(updateGuard({ query: { tab: 'settings', page: '2' } }, settingsRoute)).toBe(true)

    vi.mocked(ElMessageBox.confirm).mockResolvedValueOnce('confirm' as never)
    await expect(leaveGuard({ name: 'console-users' })).resolves.toBe(true)
    expect(leaveGuard({ name: 'login' })).toBe(true)
    expect(ElMessageBox.confirm).toHaveBeenCalledTimes(2)
  })

  it('后端未返回任何入群设置时显示空状态', async () => {
    vi.mocked(getConfigs).mockResolvedValue({ data: [createConfigItem('BOT_NOTIFY_URL')] })

    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.text()).toContain('暂无入群设置')
  })
})
