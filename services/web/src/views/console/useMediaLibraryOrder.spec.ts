import { nextTick, ref } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useMediaLibraryOrder } from './useMediaLibraryOrder'
import { getUserMediaLibraryOrder, updateUserMediaLibraryOrder } from '@/api/console'
import { ElMessage } from 'element-plus'

vi.mock('@/api/console', () => ({
  getUserMediaLibraryOrder: vi.fn(),
  updateUserMediaLibraryOrder: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: { success: vi.fn(), warning: vi.fn() },
}))

const movie = { id: 'guid_movie', name: '电影', type: 'movies' }
const series = { id: 'guid_series', name: '剧集', type: 'tvshows' }
const anime = { id: 'guid_anime', name: '动漫', type: 'tvshows' }

function setup(initialActive = true) {
  const active = ref(initialActive)
  const reloadKey = ref(0)
  const order = useMediaLibraryOrder(() => active.value, () => reloadKey.value)
  return { active, reloadKey, order }
}

describe('useMediaLibraryOrder', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getUserMediaLibraryOrder).mockResolvedValue({ data: { libraries: [movie, series, anime] } } as never)
  })

  it('未激活时不读取，激活后按接口顺序建立位置索引', async () => {
    const { active, order } = setup(false)
    await flushPromises()
    expect(getUserMediaLibraryOrder).not.toHaveBeenCalled()

    active.value = true
    await flushPromises()

    expect(getUserMediaLibraryOrder).toHaveBeenCalledTimes(1)
    expect(order.orderIndex.value.get('guid_series')).toBe(1)
  })

  it('排序模式移动后保存提交完整顺序，并以接口返回为准回到浏览态', async () => {
    const saved = [anime, movie, series]
    vi.mocked(updateUserMediaLibraryOrder).mockResolvedValue({ data: { libraries: saved } } as never)
    const { order } = setup()
    await flushPromises()

    await order.startSorting()
    expect(order.sorting.value).toBe(true)
    expect(order.dirty.value).toBe(false)

    order.move(2, 0)
    expect(order.draft.value.map(item => item.id)).toEqual(['guid_anime', 'guid_movie', 'guid_series'])
    expect(order.dirty.value).toBe(true)

    await order.saveSorting()

    expect(updateUserMediaLibraryOrder).toHaveBeenCalledWith(['guid_anime', 'guid_movie', 'guid_series'])
    expect(order.sorting.value).toBe(false)
    expect(order.orderIndex.value.get('guid_anime')).toBe(0)
    expect(ElMessage.success).toHaveBeenCalledWith('显示顺序已保存')
  })

  it('保存失败时留在排序模式并保留草稿', async () => {
    vi.mocked(updateUserMediaLibraryOrder).mockRejectedValue(new Error('mismatch'))
    const { order } = setup()
    await flushPromises()

    await order.startSorting()
    order.move(0, 1)
    await order.saveSorting()

    expect(order.sorting.value).toBe(true)
    expect(order.draft.value.map(item => item.id)).toEqual(['guid_series', 'guid_movie', 'guid_anime'])
    expect(order.saving.value).toBe(false)
    expect(ElMessage.warning).toHaveBeenCalledWith('保存失败，请刷新后重试')
  })

  it('取消排序丢弃草稿，不发起写入', async () => {
    const { order } = setup()
    await flushPromises()

    await order.startSorting()
    order.move(0, 2)
    order.cancelSorting()

    expect(order.sorting.value).toBe(false)
    expect(updateUserMediaLibraryOrder).not.toHaveBeenCalled()
    expect(order.orderIndex.value.get('guid_movie')).toBe(0)
  })

  it('顺序读取失败时进入排序前重试，仍失败则提示并留在浏览态', async () => {
    vi.mocked(getUserMediaLibraryOrder).mockRejectedValue(new Error('emby down'))
    const { order } = setup()
    await flushPromises()
    expect(order.orderIndex.value.size).toBe(0)

    await order.startSorting()

    expect(getUserMediaLibraryOrder).toHaveBeenCalledTimes(2)
    expect(order.sorting.value).toBe(false)
    expect(ElMessage.warning).toHaveBeenCalledWith('显示顺序暂时无法读取，请稍后重试')
  })

  it('已加载后 reloadKey 变化会重新读取', async () => {
    const { reloadKey } = setup()
    await flushPromises()

    reloadKey.value += 1
    await nextTick()
    await flushPromises()

    expect(getUserMediaLibraryOrder).toHaveBeenCalledTimes(2)
  })
})
