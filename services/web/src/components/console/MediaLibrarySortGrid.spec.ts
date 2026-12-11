import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import MediaLibrarySortGrid from './MediaLibrarySortGrid.vue'

const sortableState = vi.hoisted(() => ({
  options: null as null | Record<string, any>,
  option: vi.fn(),
  destroy: vi.fn(),
}))

vi.mock('sortablejs', () => ({
  default: {
    create: (_el: HTMLElement, options: Record<string, any>) => {
      sortableState.options = options
      return { option: sortableState.option, destroy: sortableState.destroy }
    },
  },
}))

const items = [
  { id: 'guid_movie', name: '电影', summary: '100 项' },
  { id: 'guid_series', name: '剧集', summary: '' },
  { id: 'guid_anime', name: '动漫', summary: '30 项' },
]

function mountGrid(disabled = false) {
  return mount(MediaLibrarySortGrid, {
    props: { items, disabled },
    attachTo: document.body,
    global: { stubs: { 'el-icon': true } },
  })
}

describe('MediaLibrarySortGrid', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    sortableState.options = null
  })

  it('只允许手柄拖动，拖放结束后还原 DOM 并发出移动事件', async () => {
    const wrapper = mountGrid()
    const options = sortableState.options!
    expect(options.handle).toBe('[data-test="library-sort-handle"]')

    const grid = wrapper.find('[data-test="library-sort-grid"]').element
    const cards = wrapper.findAll('[data-test="library-sort-card"]').map(card => card.element)
    const originNext = cards[2].nextSibling

    options.onStart({ item: cards[2] })
    grid.insertBefore(cards[2], cards[0])
    options.onEnd({ item: cards[2], from: grid, oldIndex: 2, newIndex: 0 })

    expect(cards[2].nextSibling).toBe(originNext)
    expect(wrapper.emitted('move')).toEqual([[2, 0]])
    wrapper.unmount()
    expect(sortableState.destroy).toHaveBeenCalled()
  })

  it('手柄方向键移动一位，越界与禁用时不发出事件', async () => {
    const wrapper = mountGrid()
    const handles = wrapper.findAll('[data-test="library-sort-handle"]')

    await handles[0].trigger('keydown', { key: 'ArrowDown' })
    await handles[0].trigger('keydown', { key: 'ArrowUp' })
    await handles[2].trigger('keydown', { key: 'ArrowLeft' })
    expect(wrapper.emitted('move')).toEqual([[0, 1], [2, 1]])

    await wrapper.setProps({ disabled: true })
    await flushPromises()
    expect(sortableState.option).toHaveBeenCalledWith('disabled', true)
    await handles[1].trigger('keydown', { key: 'ArrowDown' })
    expect(wrapper.emitted('move')).toHaveLength(2)
    wrapper.unmount()
  })

  it('展示序号、名称与摘要', () => {
    const wrapper = mountGrid()
    const text = wrapper.text()
    expect(text).toContain('1电影')
    expect(text).toContain('100 项')
    expect(text).toContain('3动漫')
    wrapper.unmount()
  })
})
