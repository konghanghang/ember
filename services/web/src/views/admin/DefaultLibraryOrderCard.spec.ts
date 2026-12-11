import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import DefaultLibraryOrderCard from './DefaultLibraryOrderCard.vue'
import { useDefaultOrderApply } from './useDefaultOrderApply'
import type { DefaultMediaLibraryOrder, DefaultMediaLibraryOrderApplyStatus } from '@/types/api'
import {
  applyDefaultMediaLibraryOrder,
  getDefaultMediaLibraryOrder,
  getDefaultMediaLibraryOrderApplyPreview,
  getDefaultMediaLibraryOrderApplyStatus,
  retryFailedDefaultMediaLibraryOrderApply,
  updateDefaultMediaLibraryOrder,
} from '@/api/admin'
import { ElMessage, ElMessageBox } from 'element-plus'

vi.mock('@/api/admin', () => ({
  applyDefaultMediaLibraryOrder: vi.fn(),
  getDefaultMediaLibraryOrder: vi.fn(),
  getDefaultMediaLibraryOrderApplyPreview: vi.fn(),
  getDefaultMediaLibraryOrderApplyStatus: vi.fn(),
  retryFailedDefaultMediaLibraryOrderApply: vi.fn(),
  updateDefaultMediaLibraryOrder: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: { info: vi.fn(), success: vi.fn(), warning: vi.fn() },
  ElMessageBox: { confirm: vi.fn() },
}))

vi.mock('sortablejs', () => ({
  default: { create: () => ({ option: vi.fn(), destroy: vi.fn() }) },
}))

const iconStub = defineComponent({
  setup(_, { slots }) {
    return () => h('i', slots.default?.())
  },
})

const libraries = [
  { id: 'guid_movie', name: '电影', type: 'movies', itemCount: 100 },
  { id: 'guid_series', name: '剧集', type: 'tvshows' },
  { id: 'guid_anime', name: '动漫', type: 'tvshows', itemCount: 30 },
]

function order(overrides: Partial<DefaultMediaLibraryOrder> = {}): { data: DefaultMediaLibraryOrder } {
  return { data: { configured: true, libraries, ...overrides } }
}

function status(overrides: Partial<DefaultMediaLibraryOrderApplyStatus> = {}): { data: DefaultMediaLibraryOrderApplyStatus } {
  return { data: { status: 'idle', total: 0, completed: 0, failed: 0, failures: [], ...overrides } }
}

function conflictError() {
  return { response: { status: 409 } }
}

/** 批量应用状态由页面持有，这里用宿主组件模拟页面把状态传给卡片。 */
const CardHost = defineComponent({
  setup() {
    const apply = useDefaultOrderApply()
    return () => h(DefaultLibraryOrderCard, { apply })
  },
})

function mountCard() {
  return mount(CardHost, {
    global: { stubs: { 'el-icon': iconStub } },
  })
}

const cardNames = (wrapper: ReturnType<typeof mountCard>) =>
  wrapper.findAll('[data-test="library-sort-card"]').map(card => card.attributes('data-library-id'))

const button = (wrapper: ReturnType<typeof mountCard>, name: string) =>
  wrapper.find<HTMLButtonElement>(`[data-test="default-order-${name}"]`)

describe('DefaultLibraryOrderCard', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.useFakeTimers()
    vi.mocked(getDefaultMediaLibraryOrder).mockResolvedValue(order())
    vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mockResolvedValue(status())
    vi.mocked(ElMessageBox.confirm).mockResolvedValue('confirm' as never)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('按接口顺序展示全部媒体库与摘要，未修改时保存与重置不可用', async () => {
    const wrapper = mountCard()
    await flushPromises()

    expect(cardNames(wrapper)).toEqual(['guid_movie', 'guid_series', 'guid_anime'])
    expect(wrapper.text()).toContain('movies · 100 项')
    expect(button(wrapper, 'save').element.disabled).toBe(true)
    expect(button(wrapper, 'reset').element.disabled).toBe(true)
    expect(button(wrapper, 'apply').element.disabled).toBe(false)
    expect(wrapper.find('[data-test="default-order-apply-status"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('没有媒体库时显示空状态', async () => {
    vi.mocked(getDefaultMediaLibraryOrder).mockResolvedValue(order({ libraries: [] }))
    const wrapper = mountCard()
    await flushPromises()

    expect(wrapper.text()).toContain('暂无媒体库')
    expect(wrapper.find('[data-test="library-sort-grid"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('读取失败时可重新读取', async () => {
    vi.mocked(getDefaultMediaLibraryOrder).mockRejectedValueOnce(new Error('network'))
    const wrapper = mountCard()
    await flushPromises()

    expect(wrapper.text()).toContain('媒体库读取失败')
    expect(button(wrapper, 'apply').element.disabled).toBe(true)
    await button(wrapper, 'reload').trigger('click')
    await flushPromises()
    expect(cardNames(wrapper)).toEqual(['guid_movie', 'guid_series', 'guid_anime'])
    wrapper.unmount()
  })

  it('调整后保存提交完整 ID 顺序，成功后以返回结果为准并恢复未修改状态', async () => {
    const saved = [libraries[1], libraries[0], libraries[2]]
    vi.mocked(updateDefaultMediaLibraryOrder).mockResolvedValue(order({ libraries: saved }))
    const wrapper = mountCard()
    await flushPromises()

    await wrapper.findAll('[data-test="library-sort-handle"]')[0].trigger('keydown', { key: 'ArrowDown' })
    expect(cardNames(wrapper)).toEqual(['guid_series', 'guid_movie', 'guid_anime'])
    expect(button(wrapper, 'save').element.disabled).toBe(false)
    expect(button(wrapper, 'apply').element.disabled).toBe(true)

    await button(wrapper, 'save').trigger('click')
    await flushPromises()

    expect(updateDefaultMediaLibraryOrder).toHaveBeenCalledWith(['guid_series', 'guid_movie', 'guid_anime'])
    expect(ElMessage.success).toHaveBeenCalledWith('默认顺序已保存')
    expect(button(wrapper, 'save').element.disabled).toBe(true)
    expect(button(wrapper, 'apply').element.disabled).toBe(false)
    wrapper.unmount()
  })

  it('保存失败保留草稿，重置恢复最近读取的顺序', async () => {
    vi.mocked(updateDefaultMediaLibraryOrder).mockRejectedValue({ response: { status: 400 } })
    const wrapper = mountCard()
    await flushPromises()

    await wrapper.findAll('[data-test="library-sort-handle"]')[2].trigger('keydown', { key: 'ArrowUp' })
    await button(wrapper, 'save').trigger('click')
    await flushPromises()

    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(cardNames(wrapper)).toEqual(['guid_movie', 'guid_anime', 'guid_series'])

    await button(wrapper, 'reset').trigger('click')
    expect(cardNames(wrapper)).toEqual(['guid_movie', 'guid_series', 'guid_anime'])
    expect(button(wrapper, 'save').element.disabled).toBe(true)
    wrapper.unmount()
  })

  it('未配置默认顺序时不能应用到现有用户', async () => {
    vi.mocked(getDefaultMediaLibraryOrder).mockResolvedValue(order({ configured: false }))
    const wrapper = mountCard()
    await flushPromises()

    expect(wrapper.text()).toContain('未配置')
    expect(button(wrapper, 'apply').element.disabled).toBe(true)
    wrapper.unmount()
  })

  it('应用流程：确认框展示影响人数，提交后轮询到完成即停止', async () => {
    vi.mocked(getDefaultMediaLibraryOrderApplyPreview).mockResolvedValue({ data: { affectedUserCount: 12 } })
    vi.mocked(applyDefaultMediaLibraryOrder).mockResolvedValue(status({ status: 'running', total: 12 }))
    const wrapper = mountCard()
    await flushPromises()

    await button(wrapper, 'apply').trigger('click')
    await flushPromises()

    expect(vi.mocked(ElMessageBox.confirm).mock.calls[0][0]).toContain('12 个现有用户')
    expect(applyDefaultMediaLibraryOrder).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('应用中 0/12，失败 0')
    expect(button(wrapper, 'apply').element.disabled).toBe(true)

    vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mockClear()
    vi.mocked(getDefaultMediaLibraryOrderApplyStatus)
      .mockRejectedValueOnce(new Error('network'))
      .mockResolvedValueOnce(status({ status: 'running', total: 12, completed: 6 }))
      .mockResolvedValue(status({ status: 'completed', total: 12, completed: 12 }))

    await vi.advanceTimersByTimeAsync(2000)
    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.text()).toContain('应用中 6/12，失败 0')

    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.text()).toContain('成功 12，失败 0')
    expect(ElMessage.success).toHaveBeenCalledWith('默认顺序已应用到现有用户')
    expect(button(wrapper, 'apply').element.disabled).toBe(false)

    const calls = vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mock.calls.length
    await vi.advanceTimersByTimeAsync(6000)
    expect(getDefaultMediaLibraryOrderApplyStatus).toHaveBeenCalledTimes(calls)
    wrapper.unmount()
  })

  it('取消确认不发起应用', async () => {
    vi.mocked(getDefaultMediaLibraryOrderApplyPreview).mockResolvedValue({ data: { affectedUserCount: 3 } })
    vi.mocked(ElMessageBox.confirm).mockRejectedValue('cancel')
    const wrapper = mountCard()
    await flushPromises()

    await button(wrapper, 'apply').trigger('click')
    await flushPromises()

    expect(applyDefaultMediaLibraryOrder).not.toHaveBeenCalled()
    expect(button(wrapper, 'apply').element.disabled).toBe(false)
    wrapper.unmount()
  })

  it('已有批量运行时返回 409：提示并接上进度轮询', async () => {
    vi.mocked(getDefaultMediaLibraryOrderApplyPreview).mockResolvedValue({ data: { affectedUserCount: 3 } })
    vi.mocked(applyDefaultMediaLibraryOrder).mockRejectedValue(conflictError())
    const wrapper = mountCard()
    await flushPromises()

    vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mockResolvedValue(status({ status: 'running', total: 3, completed: 1 }))
    await button(wrapper, 'apply').trigger('click')
    await flushPromises()

    expect(ElMessage.warning).toHaveBeenCalledWith('已有批量应用正在进行，请稍后')
    expect(wrapper.text()).toContain('应用中 1/3，失败 0')
    expect(button(wrapper, 'apply').element.disabled).toBe(true)

    vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mockClear()
    await vi.advanceTimersByTimeAsync(2000)
    expect(getDefaultMediaLibraryOrderApplyStatus).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('挂载时批量运行中则禁用应用并轮询，卸载后停止', async () => {
    vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mockResolvedValue(status({ status: 'running', total: 5, completed: 2, failed: 1 }))
    const wrapper = mountCard()
    await flushPromises()

    expect(wrapper.text()).toContain('应用中 2/5，失败 1')
    expect(button(wrapper, 'apply').element.disabled).toBe(true)

    await vi.advanceTimersByTimeAsync(2000)
    expect(getDefaultMediaLibraryOrderApplyStatus).toHaveBeenCalledTimes(2)

    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(10000)
    expect(getDefaultMediaLibraryOrderApplyStatus).toHaveBeenCalledTimes(2)
  })

  it('轮询连续失败达到上限后停止', async () => {
    vi.mocked(getDefaultMediaLibraryOrderApplyStatus)
      .mockResolvedValueOnce(status({ status: 'running', total: 5 }))
      .mockRejectedValue(new Error('network'))
    const wrapper = mountCard()
    await flushPromises()

    await vi.advanceTimersByTimeAsync(2000 * 10)
    expect(getDefaultMediaLibraryOrderApplyStatus).toHaveBeenCalledTimes(6)
    wrapper.unmount()
  })

  it('最近一次有失败时展示失败列表并可重试失败项', async () => {
    vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mockResolvedValue(status({
      status: 'completed',
      total: 3,
      completed: 3,
      failed: 2,
      failures: [
        { userId: 'u1', username: 'alice', error: 'Emby 写入失败' },
        { userId: 'u2', username: 'bob', error: '超时' },
      ],
    }))
    vi.mocked(retryFailedDefaultMediaLibraryOrderApply).mockResolvedValue(status({ status: 'running', total: 2 }))
    const wrapper = mountCard()
    await flushPromises()

    expect(wrapper.text()).toContain('成功 1，失败 2')
    const failures = wrapper.find('[data-test="default-order-failures"]').text()
    expect(failures).toContain('alice')
    expect(failures).toContain('Emby 写入失败')

    await button(wrapper, 'retry').trigger('click')
    await flushPromises()

    expect(retryFailedDefaultMediaLibraryOrderApply).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('应用中 0/2，失败 0')
    expect(button(wrapper, 'retry').exists()).toBe(false)
    expect(button(wrapper, 'apply').element.disabled).toBe(true)

    vi.mocked(getDefaultMediaLibraryOrderApplyStatus).mockResolvedValue(status({
      status: 'completed',
      total: 2,
      completed: 2,
      failed: 1,
      failures: [{ userId: 'u2', username: 'bob', error: '超时' }],
    }))
    await vi.advanceTimersByTimeAsync(2000)
    expect(ElMessage.warning).toHaveBeenCalledWith('默认顺序应用完成，1 个用户失败')
    expect(button(wrapper, 'retry').exists()).toBe(true)
    wrapper.unmount()
  })
})
