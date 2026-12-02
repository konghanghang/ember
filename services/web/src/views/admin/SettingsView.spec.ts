import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import ElCheckbox, { ElCheckboxGroup } from 'element-plus/es/components/checkbox/index'

import SettingsView from './SettingsView.vue'
import type { AdminConfigItem, ConfigGroupTestResult } from '@/types/api'
import {
  getConfigs,
  getExternalApiKeyStatus,
  runCronJob,
  testConfigGroup,
  updateConfig,
} from '@/api/admin'
import { ElMessage, ElMessageBox } from 'element-plus'
import { onBeforeRouteLeave } from 'vue-router'

vi.mock('@/api/admin', () => ({
  getConfigs: vi.fn(),
  getExternalApiKeyStatus: vi.fn(),
  runCronJob: vi.fn(),
  testConfigGroup: vi.fn(),
  updateConfig: vi.fn(),
}))

vi.mock('vue-router', () => ({
  onBeforeRouteLeave: vi.fn(),
}))

const authState = vi.hoisted(() => ({ isAuthenticated: true }))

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
    modelValue: {
      type: String,
      default: '',
    },
    placeholder: {
      type: String,
      default: '',
    },
    type: {
      type: String,
      default: 'text',
    },
    rows: {
      type: Number,
      default: 2,
    },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () => {
      if (props.type === 'textarea') {
        return h('textarea', {
          value: props.modelValue,
          placeholder: props.placeholder,
          rows: props.rows,
          onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLTextAreaElement).value),
        })
      }

      return h('input', {
        value: props.modelValue,
        placeholder: props.placeholder,
        onInput: (event: Event) => emit('update:modelValue', (event.target as HTMLInputElement).value),
      })
    }
  },
})

const ElInputNumberStub = defineComponent({
  props: {
    modelValue: {
      type: Number,
      default: 0,
    },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () =>
      h('input', {
        type: 'number',
        value: props.modelValue,
        onInput: (event: Event) =>
          emit('update:modelValue', Number((event.target as HTMLInputElement).value || 0)),
      })
  },
})

const ElSwitchStub = defineComponent({
  props: {
    modelValue: {
      type: Boolean,
      default: false,
    },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () =>
      h('input', {
        type: 'checkbox',
        checked: props.modelValue,
        onChange: (event: Event) =>
          emit('update:modelValue', (event.target as HTMLInputElement).checked),
      })
  },
})

function createConfigItem(overrides: Partial<AdminConfigItem> = {}): AdminConfigItem {
  return {
    key: 'notify_group_link',
    group: 'business',
    groupLabel: '基础业务',
    label: '通知群组链接',
    description: 'Telegram 欢迎消息中展示的群组链接',
    type: 'url',
    placeholder: 'https://t.me/ember',
    multiline: false,
    editable: true,
    sensitive: false,
    restartRequired: false,
    allowEmpty: true,
    emptyValueMode: 'disable',
    emptyValueHint: '保存为空值后将关闭欢迎消息中的群组链接展示。',
    missingValueLevel: 'none',
    source: 'env',
    hasValue: true,
    value: 'https://t.me/original',
    ...overrides,
  }
}

/** 挂载设置页并允许用错误处理器观察事件回调是否泄漏请求异常。 */
function mountView(errorHandler?: (error: unknown) => void) {
  return mount(SettingsView, {
    global: {
      config: { errorHandler },
      directives: {
        loading: {
          mounted() {},
          updated() {},
        },
      },
      stubs: {
        'el-icon': passthroughStub,
        'el-tooltip': passthroughStub,
        'el-input': ElInputStub,
        'el-input-number': ElInputNumberStub,
        'el-switch': ElSwitchStub,
        'el-checkbox-group': ElCheckboxGroup,
        'el-checkbox': ElCheckbox,
        'el-radio-group': passthroughStub,
        'el-radio-button': passthroughStub,
      },
    },
  })
}

function findButton(wrapper: ReturnType<typeof mountView>, label: string) {
  const button = wrapper.findAll('button').find(item => item.text().includes(label))
  expect(button, `未找到按钮: ${label}`).toBeTruthy()
  return button!
}

describe('SettingsView', () => {
  afterEach(() => vi.restoreAllMocks())

  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getConfigs).mockReset()
    vi.mocked(updateConfig).mockReset()
    vi.mocked(ElMessageBox.confirm).mockReset()
    vi.mocked(ElMessageBox.confirm).mockResolvedValue('confirm' as never)
    vi.mocked(getExternalApiKeyStatus).mockResolvedValue({ data: { configured: false } } as never)
    vi.mocked(runCronJob).mockResolvedValue({ message: '任务执行成功' } as never)
  })

  it('挂载后可保存当前分组配置变更', async () => {
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({
        data: [createConfigItem()],
      })
      .mockResolvedValueOnce({
        data: [
          createConfigItem({
            source: 'database',
            value: 'https://t.me/updated',
          }),
        ],
      })
    vi.mocked(updateConfig).mockResolvedValue(
      createConfigItem({
        source: 'database',
        value: 'https://t.me/updated',
      })
    )

    const wrapper = mountView()
    await flushPromises()

    const input = wrapper.find('input[placeholder="https://t.me/ember"]')
    expect(input.exists()).toBe(true)
    await input.setValue('https://t.me/updated')
    await flushPromises()

    await findButton(wrapper, '保存本组配置').trigger('click')
    await flushPromises()

    expect(updateConfig).toHaveBeenCalledWith('notify_group_link', {
      value: 'https://t.me/updated',
    })
    expect(getConfigs).toHaveBeenCalledTimes(2)
    expect(ElMessage.success).toHaveBeenCalledWith('Telegram Bot保存成功')
    expect((wrapper.find('input[placeholder="https://t.me/ember"]').element as HTMLInputElement).value).toBe('https://t.me/updated')
  })

  it('保存调度被拒绝后保留草稿并解除保存态，修正后可重试且不向 Vue 冒泡错误', async () => {
    const config = createConfigItem({
      key: 'WATCH_RETENTION_SCHEDULE',
      group: 'schedule',
      groupLabel: '定时任务',
      label: '观看保号检查时间',
      type: 'string',
      placeholder: '0 2 * * *',
      value: '0 2 * * *',
      allowEmpty: false,
      emptyValueMode: 'not_allowed',
    })
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({ data: [config] })
      .mockResolvedValueOnce({ data: [{ ...config, value: '0 3 * * *' }] })
    let rejectSave!: (reason: Error) => void
    vi.mocked(updateConfig)
      .mockImplementationOnce(() => new Promise<AdminConfigItem>((_resolve, reject) => {
        rejectSave = reject
      }))
      .mockResolvedValueOnce({ ...config, value: '0 3 * * *' })
    const errorHandler = vi.fn()
    const wrapper = mountView(errorHandler)
    await flushPromises()

    const input = wrapper.get('input[placeholder="0 2 * * *"]')
    await input.setValue('@every 24h')
    const saveButton = findButton(wrapper, '保存本组配置')
    await saveButton.trigger('click')
    expect(saveButton.element).toHaveProperty('disabled', true)
    expect(saveButton.text()).toBe('保存中...')

    rejectSave(Object.assign(new Error('观看保号检查时间不支持 @every'), {
      response: { status: 400 },
    }))
    await flushPromises()

    expect(updateConfig).toHaveBeenNthCalledWith(1, 'WATCH_RETENTION_SCHEDULE', { value: '@every 24h' })
    expect(errorHandler).not.toHaveBeenCalled()
    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(ElMessage.error).not.toHaveBeenCalled()
    expect(getConfigs).toHaveBeenCalledTimes(1)
    expect(input.element).toHaveProperty('value', '@every 24h')
    expect(saveButton.element).toHaveProperty('disabled', false)
    expect(saveButton.text()).toBe('保存本组配置')

    await input.setValue('0 3 * * *')
    await saveButton.trigger('click')
    await flushPromises()

    expect(updateConfig).toHaveBeenNthCalledWith(2, 'WATCH_RETENTION_SCHEDULE', { value: '0 3 * * *' })
    expect(ElMessage.success).toHaveBeenCalledOnce()
    expect(ElMessage.success).toHaveBeenCalledWith('任务调度保存成功')
    expect(errorHandler).not.toHaveBeenCalled()
    expect(getConfigs).toHaveBeenCalledTimes(2)
    expect(input.element).toHaveProperty('value', '0 3 * * *')
    expect(saveButton.element).toHaveProperty('disabled', true)
    wrapper.unmount()
  })

  it('分组内部分保存失败时重新拉取配置，保留未保存草稿并提示保存进度', async () => {
    const first = createConfigItem({ key: 'first_link', label: '第一链接', placeholder: 'first', value: 'a' })
    const second = createConfigItem({ key: 'second_link', label: '第二链接', placeholder: 'second', value: 'b' })
    const other = createConfigItem({ key: 'other_link', group: 'media', groupLabel: '媒体服务', label: '媒体链接', placeholder: 'other', value: 'c' })
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({ data: [first, second, other] })
      .mockResolvedValueOnce({ data: [{ ...first, value: 'a2', source: 'database' }, second, other] })
    vi.mocked(updateConfig)
      .mockResolvedValueOnce({ ...first, value: 'a2' })
      .mockRejectedValueOnce(new Error('boom'))
    const errorHandler = vi.fn()
    const wrapper = mountView(errorHandler)
    await flushPromises()

    await findButton(wrapper, 'Emby 与片源').trigger('click')
    await wrapper.get('input[placeholder="other"]').setValue('c2')
    await findButton(wrapper, '注册与门户').trigger('click')
    await wrapper.get('input[placeholder="first"]').setValue('a2')
    await wrapper.get('input[placeholder="second"]').setValue('b2')
    await findButton(wrapper, '保存本组配置').trigger('click')
    await flushPromises()

    expect(updateConfig).toHaveBeenCalledTimes(2)
    expect(getConfigs).toHaveBeenCalledTimes(2)
    expect(errorHandler).not.toHaveBeenCalled()
    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(ElMessage.warning).toHaveBeenCalledWith('注册与门户已保存 1/2 项，其余未保存')
    expect(wrapper.get('input[placeholder="first"]').element).toHaveProperty('value', 'a2')
    expect(wrapper.get('input[placeholder="second"]').element).toHaveProperty('value', 'b2')
    expect(findButton(wrapper, '注册与门户').text()).toContain('未保存')

    await findButton(wrapper, 'Emby 与片源').trigger('click')
    expect(wrapper.get('input[placeholder="other"]').element).toHaveProperty('value', 'c2')
    wrapper.unmount()
  })

  it('分组标签标记未保存修改，离开页面前按确认结果放行或拦截', async () => {
    vi.mocked(getConfigs).mockResolvedValue({ data: [createConfigItem()] })
    const wrapper = mountView()
    await flushPromises()
    const guard = vi.mocked(onBeforeRouteLeave).mock.calls[0]?.[0] as unknown as (to: { name: string }) => Promise<boolean>
    const leaveGuard = () => guard({ name: 'console-dashboard' })

    expect(findButton(wrapper, 'Telegram Bot').text()).not.toContain('未保存')
    await expect(leaveGuard()).resolves.toBe(true)
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()

    await wrapper.get('input[placeholder="https://t.me/ember"]').setValue('https://t.me/draft')
    expect(findButton(wrapper, 'Telegram Bot').text()).toContain('未保存')

    vi.mocked(ElMessageBox.confirm).mockRejectedValueOnce('cancel')
    await expect(leaveGuard()).resolves.toBe(false)
    vi.mocked(ElMessageBox.confirm).mockResolvedValueOnce('confirm' as never)
    await expect(leaveGuard()).resolves.toBe(true)
    expect(ElMessageBox.confirm).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('登出或会话失效时离开设置中心不弹确认框', async () => {
    vi.mocked(getConfigs).mockResolvedValue({ data: [createConfigItem()] })
    const wrapper = mountView()
    await flushPromises()
    const guard = vi.mocked(onBeforeRouteLeave).mock.calls[0]?.[0] as unknown as (to: { name: string }) => Promise<boolean>

    await wrapper.get('input[placeholder="https://t.me/ember"]').setValue('https://t.me/draft')

    await expect(guard({ name: 'login' })).resolves.toBe(true)
    authState.isAuthenticated = false
    await expect(guard({ name: 'console-dashboard' })).resolves.toBe(true)
    authState.isAuthenticated = true
    expect(ElMessageBox.confirm).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('保存一个分组成功后保留其他分组的未保存草稿', async () => {
    const first = createConfigItem({ key: 'first_link', label: '第一链接', placeholder: 'first', value: 'a' })
    const other = createConfigItem({ key: 'other_link', group: 'media', groupLabel: '媒体服务', label: '媒体链接', placeholder: 'other', value: 'c' })
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({ data: [first, other] })
      .mockResolvedValueOnce({ data: [{ ...first, value: 'a2', source: 'database' }, other] })
    vi.mocked(updateConfig).mockResolvedValueOnce({ ...first, value: 'a2' })
    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, 'Emby 与片源').trigger('click')
    await wrapper.get('input[placeholder="other"]').setValue('c2')
    await findButton(wrapper, '注册与门户').trigger('click')
    await wrapper.get('input[placeholder="first"]').setValue('a2')
    await findButton(wrapper, '保存本组配置').trigger('click')
    await flushPromises()

    expect(ElMessage.success).toHaveBeenCalledWith('注册与门户保存成功')
    expect(findButton(wrapper, '注册与门户').text()).not.toContain('未保存')
    expect(findButton(wrapper, 'Emby 与片源').text()).toContain('未保存')
    await findButton(wrapper, 'Emby 与片源').trigger('click')
    expect(wrapper.get('input[placeholder="other"]').element).toHaveProperty('value', 'c2')
    wrapper.unmount()
  })

  it('多选配置保存选项值，勾选与取消不触发弃用警告', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const config = createConfigItem({
      key: 'stripe_allowed_payment_methods',
      label: '支付方式',
      type: 'json_list',
      value: '["card"]',
      options: [
        { label: '银行卡', value: 'card' },
        { label: '支付宝', value: 'alipay' },
      ],
    })
    vi.mocked(getConfigs).mockResolvedValue({ data: [config] })
    vi.mocked(updateConfig).mockResolvedValue({ ...config, value: '["alipay"]' })
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('银行卡')
    expect(wrapper.text()).toContain('支付宝')
    expect(wrapper.find('input[value="card"]').element).toHaveProperty('checked', true)
    await wrapper.find('input[value="alipay"]').setValue(true)
    await wrapper.find('input[value="card"]').setValue(false)
    await findButton(wrapper, '保存本组配置').trigger('click')
    await flushPromises()

    expect(updateConfig).toHaveBeenCalledWith('stripe_allowed_payment_methods', { value: '["alipay"]' })
    expect(warn.mock.calls.flat().map(String).join('\n')).not.toContain('label act as value')
    wrapper.unmount()
  })

  it('Gateway Emby 网页开关作为后台配置保存并标记立即生效', async () => {
    const webConfig = createConfigItem({
      key: 'PLAYBACK_GATEWAY_WEB_ENABLED',
      group: 'media',
      groupLabel: '媒体集成',
      label: 'Gateway Emby 网页访问',
      description: '控制是否允许通过 Playback Gateway 打开 Emby 网页端',
      type: 'boolean',
      source: 'default',
      value: 'true',
      restartRequired: false,
      allowEmpty: false,
      emptyValueMode: 'not_allowed',
    })
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({ data: [webConfig] })
      .mockResolvedValueOnce({
        data: [createConfigItem({ ...webConfig, source: 'database', value: 'false' })],
      })
    vi.mocked(updateConfig).mockResolvedValue(
      createConfigItem({ ...webConfig, source: 'database', value: 'false' })
    )

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Gateway Emby 网页访问')
    expect(wrapper.text()).not.toContain('需重启')
    const toggle = wrapper.find('input[type="checkbox"]')
    expect((toggle.element as HTMLInputElement).checked).toBe(true)
    await toggle.setValue(false)
    await flushPromises()

    await findButton(wrapper, '保存本组配置').trigger('click')
    await flushPromises()

    expect(updateConfig).toHaveBeenCalledWith('PLAYBACK_GATEWAY_WEB_ENABLED', { value: 'false' })
    expect(ElMessage.success).toHaveBeenCalledWith('Gateway 与 115保存成功')
  })

  it('API 和 Gateway 日志级别作为后台枚举配置立即生效', async () => {
    const logConfig = createConfigItem({
      key: 'LOG_LEVEL',
      group: 'deployment',
      groupLabel: '部署与密钥',
      label: 'API / Gateway 日志级别',
      description: '实时控制 API 与 Playback Gateway 的应用日志详细程度',
      type: 'enum',
      options: [
        { label: '信息', value: 'info' },
        { label: '调试', value: 'debug' },
      ],
      source: 'default',
      value: 'info',
      restartRequired: false,
      allowEmpty: false,
      emptyValueMode: 'not_allowed',
    })
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({ data: [logConfig] })
      .mockResolvedValueOnce({
        data: [createConfigItem({ ...logConfig, source: 'database', value: 'debug' })],
      })
    vi.mocked(updateConfig).mockResolvedValue(
      createConfigItem({ ...logConfig, source: 'database', value: 'debug' })
    )

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('API / Gateway 日志级别')
    expect(wrapper.text()).not.toContain('需重启')
    await findButton(wrapper, '调试').trigger('click')
    await findButton(wrapper, '保存本组配置').trigger('click')
    await flushPromises()

    expect(updateConfig).toHaveBeenCalledWith('LOG_LEVEL', { value: 'debug' })
    expect(ElMessage.success).toHaveBeenCalledWith('部署与密钥保存成功')
  })

  it('115 首次转存策略默认严格，兼容与严格模式可往返保存并保持服务端选中态', async () => {
    const transferConfig = createConfigItem({
      key: 'P115_TRANSFER_TRIGGER_MODE',
      group: 'media',
      groupLabel: '媒体集成',
      label: '115 首次转存策略',
      description: '兼容模式下，视频预读也可能触发转存',
      type: 'enum',
      options: [
        { label: '严格模式', value: 'strict' },
        { label: '兼容模式', value: 'compatible' },
      ],
      source: 'default',
      value: 'strict',
      restartRequired: false,
      allowEmpty: false,
      emptyValueMode: 'not_allowed',
    })
    const compatibleConfig = createConfigItem({ ...transferConfig, source: 'database', value: 'compatible' })
    const strictConfig = createConfigItem({ ...transferConfig, source: 'database', value: 'strict' })
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({ data: [transferConfig] })
      .mockResolvedValueOnce({ data: [compatibleConfig] })
      .mockResolvedValueOnce({ data: [strictConfig] })
    vi.mocked(updateConfig)
      .mockResolvedValueOnce(compatibleConfig)
      .mockResolvedValueOnce(strictConfig)

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('115 首次转存策略')
    expect(wrapper.text()).toContain('兼容模式下，视频预读也可能触发转存')
    expect(findButton(wrapper, '严格模式').attributes('aria-pressed')).toBe('true')
    expect(findButton(wrapper, '兼容模式').attributes('aria-pressed')).toBe('false')

    for (const [selected, value, unselected] of [
      ['兼容模式', 'compatible', '严格模式'],
      ['严格模式', 'strict', '兼容模式'],
    ] as const) {
      await findButton(wrapper, selected).trigger('click')
      await findButton(wrapper, '保存本组配置').trigger('click')
      await flushPromises()

      expect(updateConfig).toHaveBeenLastCalledWith('P115_TRANSFER_TRIGGER_MODE', { value })
      expect(findButton(wrapper, selected).attributes('aria-pressed')).toBe('true')
      expect(findButton(wrapper, unselected).attributes('aria-pressed')).toBe('false')
      expect(findButton(wrapper, '保存本组配置').attributes('disabled')).toBeDefined()
    }

    expect(updateConfig).toHaveBeenCalledTimes(2)
    expect(getConfigs).toHaveBeenCalledTimes(3)
    expect(ElMessage.success).toHaveBeenNthCalledWith(1, 'Gateway 与 115保存成功')
    expect(ElMessage.success).toHaveBeenNthCalledWith(2, 'Gateway 与 115保存成功')
    wrapper.unmount()
  })

  it('允许清空可留空的敏感配置项以恢复直连', async () => {
    const configuredProxy = {
      data: [
        createConfigItem({
          key: 'P115_PROXY_URL',
          group: 'media',
          groupLabel: '媒体集成',
          label: '115 出口代理地址',
          type: 'secret',
          sensitive: true,
          allowEmpty: true,
          source: 'database',
          hasValue: true,
          maskedValue: '••••7890',
          value: undefined,
        }),
      ],
    }
    const clearedProxy = {
      data: [
        createConfigItem({
          key: 'P115_PROXY_URL',
          group: 'media',
          groupLabel: '媒体集成',
          label: '115 出口代理地址',
          type: 'secret',
          sensitive: true,
          allowEmpty: true,
          source: 'database',
          hasValue: false,
          maskedValue: undefined,
          value: undefined,
        }),
      ],
    }
    vi.mocked(getConfigs)
      .mockResolvedValueOnce(configuredProxy)
      .mockResolvedValueOnce(clearedProxy)
    vi.mocked(updateConfig).mockResolvedValue(clearedProxy.data[0])

    const wrapper = mountView()
    await flushPromises()

    const clearButton = findButton(wrapper, '清空')
    expect(clearButton.exists()).toBe(true)
    await clearButton.trigger('click')
    await flushPromises()

    expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
    expect(vi.mocked(ElMessageBox.confirm).mock.calls[0]?.[1]).toBe('清空115 出口代理地址')
    expect(updateConfig).toHaveBeenCalledWith('P115_PROXY_URL', { value: '' })
    expect(ElMessage.success).toHaveBeenCalledWith('115 出口代理地址已清空')
    expect(wrapper.findAll('button').some(btn => btn.text().trim() === '清空')).toBe(false)
    wrapper.unmount()
  })

  it('取消二次确认时不清空敏感配置项', async () => {
    vi.mocked(getConfigs).mockResolvedValue({
      data: [
        createConfigItem({
          key: 'P115_PROXY_URL',
          group: 'media',
          groupLabel: '媒体集成',
          label: '115 出口代理地址',
          type: 'secret',
          sensitive: true,
          allowEmpty: true,
          source: 'database',
          hasValue: true,
          maskedValue: '••••7890',
          value: undefined,
        }),
      ],
    })
    vi.mocked(ElMessageBox.confirm).mockRejectedValue('cancel' as never)

    const wrapper = mountView()
    await flushPromises()

    const clearButton = findButton(wrapper, '清空')
    expect(clearButton.exists()).toBe(true)
    await clearButton.trigger('click')
    await flushPromises()

    expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
    expect(updateConfig).not.toHaveBeenCalled()
    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(findButton(wrapper, '清空').exists()).toBe(true)
    expect(getConfigs).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('多行配置项会渲染为 textarea 并按字符串保存', async () => {
    vi.mocked(getConfigs)
      .mockResolvedValueOnce({
        data: [
          createConfigItem({
            key: 'telegram_welcome_message_template',
            label: 'Telegram 欢迎语模板',
            description: 'Telegram 入群欢迎语模板，支持 {names} 和 {notifyGroupLink} 占位符',
            multiline: true,
            value: '👋 欢迎 <b>{names}</b> 加入！',
          }),
        ],
      })
      .mockResolvedValueOnce({
        data: [
          createConfigItem({
            key: 'telegram_welcome_message_template',
            label: 'Telegram 欢迎语模板',
            description: 'Telegram 入群欢迎语模板，支持 {names} 和 {notifyGroupLink} 占位符',
            multiline: true,
            source: 'database',
            value: '欢迎 {names}\n通知群：{notifyGroupLink}',
          }),
        ],
      })
    vi.mocked(updateConfig).mockResolvedValue(
      createConfigItem({
        key: 'telegram_welcome_message_template',
        label: 'Telegram 欢迎语模板',
        description: 'Telegram 入群欢迎语模板，支持 {names} 和 {notifyGroupLink} 占位符',
        multiline: true,
        source: 'database',
        value: '欢迎 {names}\n通知群：{notifyGroupLink}',
      })
    )

    const wrapper = mountView()
    await flushPromises()

    const textarea = wrapper.find('textarea')
    expect(textarea.exists()).toBe(true)
    await textarea.setValue('欢迎 {names}\n通知群：{notifyGroupLink}')
    await flushPromises()

    await findButton(wrapper, '保存本组配置').trigger('click')
    await flushPromises()

    expect(updateConfig).toHaveBeenCalledWith('telegram_welcome_message_template', {
      value: '欢迎 {names}\n通知群：{notifyGroupLink}',
    })
  })

  it('会把数据库显式空值与普通未设置区分展示', async () => {
    vi.mocked(getConfigs).mockResolvedValue({
      data: [
        createConfigItem({
          source: 'database',
          hasValue: false,
          value: '',
        }),
      ],
    })

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('显式空值')
    expect(wrapper.text()).toContain('保存为空值后将关闭欢迎消息中的群组链接展示。')
  })

  it('切换到邮件服务分组后可触发测试连接并展示聚合失败信息', async () => {
    const emailItem = createConfigItem({
      key: 'SMTP_HOST',
      group: 'email',
      groupLabel: '邮件服务',
      label: 'SMTP 主机',
      description: '邮件服务器主机地址',
      placeholder: 'smtp.example.com',
      value: 'smtp.example.com',
      source: 'database',
    })

    vi.mocked(getConfigs).mockResolvedValue({
      data: [createConfigItem(), emailItem],
    })
    vi.mocked(testConfigGroup).mockResolvedValue({
      success: false,
      message: '邮件配置检查失败',
      details: [
        {
          target: 'smtp',
          success: false,
          message: '连接失败',
        },
      ],
    } satisfies ConfigGroupTestResult)

    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, '邮件服务').trigger('click')
    await flushPromises()
    await findButton(wrapper, '测试连接').trigger('click')
    await flushPromises()

    expect(testConfigGroup).toHaveBeenCalledWith('email')
    expect(ElMessage.warning).toHaveBeenCalledWith('smtp: 连接失败')
  })

  it('只读边界项会展示只读原因和缺失影响', async () => {
    vi.mocked(getConfigs).mockResolvedValue({
      data: [
        createConfigItem({
          key: 'TELEGRAM_BOT_TOKEN',
          group: 'deployment',
          groupLabel: '部署与密钥',
          label: 'Telegram Bot Token',
          description: 'Telegram Bot 令牌',
          type: 'secret',
          editable: false,
          sensitive: true,
          restartRequired: true,
          source: 'unset',
          hasValue: false,
          value: undefined,
          allowEmpty: false,
          emptyValueMode: 'not_allowed',
          readOnlyHint: 'Bot 启动时必须从部署环境读取该令牌；修改后需要重启 Bot，不应在后台在线编辑。',
          missingValueHint: '未设置时 Telegram Bot 无法启动，也无法接收或发送通知。',
          missingValueLevel: 'critical',
        }),
      ],
    })

    const wrapper = mountView()
    await flushPromises()

    await findButton(wrapper, '部署与密钥').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('部署期只读边界')
    expect(wrapper.text()).toContain('高风险缺失')
    expect(wrapper.text()).toContain('未设置时 Telegram Bot 无法启动，也无法接收或发送通知。')
    expect(wrapper.text()).toContain('当前分组缺少 Telegram Bot Token，请通过部署环境补齐。')
  })

  it('支持跨分组全局搜索并一键定位，修改后浮现底部粘性保存栏', async () => {
    const bizItem = createConfigItem({
      key: 'registration_mode',
      group: 'business',
      groupLabel: '基础业务',
      label: '注册模式',
      description: '控制开放注册或邀请注册',
      value: 'open',
      source: 'database',
    })
    const reminderToggle = createConfigItem({
      key: 'TELEGRAM_EXPIRY_REMINDER_ENABLED',
      group: 'notification',
      groupLabel: '通知与 Bot',
      label: 'Telegram 到期预警开关',
      description: '到期前私聊提醒',
      type: 'boolean',
      value: 'false',
      source: 'default',
    })
    const reminderDays = createConfigItem({
      key: 'TELEGRAM_EXPIRY_REMINDER_DAYS',
      group: 'notification',
      groupLabel: '通知与 Bot',
      label: 'Telegram 到期预警提前天数',
      description: '提前几天提醒',
      value: '3,1',
      source: 'default',
    })

    vi.mocked(getConfigs).mockResolvedValue({ data: [bizItem, reminderToggle, reminderDays] })
    const wrapper = mountView()
    await flushPromises()

    const searchInput = wrapper.find('input[aria-label="搜索配置项"]')
    await searchInput.setValue('TELEGRAM_EXPIRY')
    await flushPromises()

    const searchPanel = wrapper.find('[data-testid="settings-search-results"]')
    expect(searchPanel.exists()).toBe(true)
    expect(searchPanel.text()).toContain('Telegram 到期预警开关')

    await findButton(wrapper, '进入该分组').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="settings-search-results"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('到期预警')

    // 修改开关后浮现底部粘性保存栏
    expect(wrapper.find('[data-testid="settings-sticky-save-bar"]').exists()).toBe(false)
    const toggle = wrapper.find('input[type="checkbox"]')
    await toggle.setValue(true)
    await flushPromises()
    expect(wrapper.find('[data-testid="settings-sticky-save-bar"]').exists()).toBe(true)
  })
})
