import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import MediaLibraryOrderSection from './MediaLibraryOrderSection.vue'
import { getUserMediaLibraryOrder, updateUserMediaLibraryOrder } from '@/api/console'

vi.mock('@/api/console', () => ({
  getUserMediaLibraryOrder: vi.fn(),
  updateUserMediaLibraryOrder: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: { success: vi.fn(), warning: vi.fn() },
}))

const libraries = [
  { id: 'lib_a', name: '电影', type: 'movies' },
  { id: 'lib_b', name: '剧集', type: 'tvshows' },
  { id: 'lib_c', name: '动漫', type: 'tvshows' },
]

const mountSection = (props: { active: boolean; reloadKey?: number }) =>
  mount(MediaLibraryOrderSection, {
    props,
    global: { stubs: { 'el-icon': true } },
  })

const rowNames = (wrapper: ReturnType<typeof mountSection>) =>
  wrapper.findAll('[data-test="library-order-row"]').map(row => row.attributes('data-library-id'))

describe('MediaLibraryOrderSection', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getUserMediaLibraryOrder).mockResolvedValue({ data: { libraries } })
  })

  it('未激活时不请求 Emby，激活后按接口顺序展示', async () => {
    const wrapper = mountSection({ active: false })
    await flushPromises()
    expect(getUserMediaLibraryOrder).not.toHaveBeenCalled()

    await wrapper.setProps({ active: true })
    await flushPromises()
    expect(getUserMediaLibraryOrder).toHaveBeenCalledTimes(1)
    expect(rowNames(wrapper)).toEqual(['lib_a', 'lib_b', 'lib_c'])
  })

  it('首行不可上移、末行不可下移，未调整时不能保存', async () => {
    const wrapper = mountSection({ active: true })
    await flushPromises()

    expect(wrapper.find('[aria-label="上移 电影"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[aria-label="下移 动漫"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-test="library-order-save"]').attributes('disabled')).toBeDefined()
  })

  it('调整后保存提交完整顺序，并以接口返回结果为准', async () => {
    vi.mocked(updateUserMediaLibraryOrder).mockResolvedValue({
      data: { libraries: [libraries[1], libraries[0], libraries[2]] },
    })
    const wrapper = mountSection({ active: true })
    await flushPromises()

    await wrapper.find('[aria-label="下移 电影"]').trigger('click')
    expect(rowNames(wrapper)).toEqual(['lib_b', 'lib_a', 'lib_c'])

    await wrapper.find('[data-test="library-order-save"]').trigger('click')
    await flushPromises()
    expect(updateUserMediaLibraryOrder).toHaveBeenCalledWith(['lib_b', 'lib_a', 'lib_c'])
    expect(wrapper.find('[data-test="library-order-save"]').attributes('disabled')).toBeDefined()
  })

  it('撤销恢复到上次保存的顺序', async () => {
    const wrapper = mountSection({ active: true })
    await flushPromises()

    await wrapper.find('[aria-label="上移 动漫"]').trigger('click')
    await wrapper.find('[data-test="library-order-revert"]').trigger('click')
    expect(rowNames(wrapper)).toEqual(['lib_a', 'lib_b', 'lib_c'])
  })

  it('读取失败时展示重试入口，重试成功后恢复列表', async () => {
    vi.mocked(getUserMediaLibraryOrder).mockRejectedValueOnce(new Error('503'))
    const wrapper = mountSection({ active: true })
    await flushPromises()

    expect(rowNames(wrapper)).toEqual([])
    await wrapper.find('[data-test="library-order-retry"]').trigger('click')
    await flushPromises()
    expect(rowNames(wrapper)).toEqual(['lib_a', 'lib_b', 'lib_c'])
  })

  it('已加载后 reloadKey 变化会重新读取', async () => {
    const wrapper = mountSection({ active: true, reloadKey: 0 })
    await flushPromises()

    await wrapper.setProps({ reloadKey: 1 })
    await flushPromises()
    expect(getUserMediaLibraryOrder).toHaveBeenCalledTimes(2)
  })
})
