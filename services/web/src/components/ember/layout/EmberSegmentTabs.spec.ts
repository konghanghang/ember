import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'

import EmberSegmentTabs from './EmberSegmentTabs.vue'

const tabs = ['a', 'b', 'c', 'd', 'e'].map((key) => ({ key, label: `分段${key}` }))

/** jsdom 无布局：手动给容器和分段按钮设定宽度与偏移，模拟窄屏横向溢出。 */
function mockLayout(root: HTMLElement, buttons: HTMLElement[]) {
  Object.defineProperty(root, 'clientWidth', { configurable: true, value: 200 })
  buttons.forEach((button, index) => {
    Object.defineProperty(button, 'offsetLeft', { configurable: true, value: 4 + index * 100 })
    Object.defineProperty(button, 'offsetWidth', { configurable: true, value: 100 })
  })
}

function mountTabs(modelValue = 'a') {
  return mount(EmberSegmentTabs, {
    props: { modelValue, tabs, fullWidth: false, ariaLabel: '测试分段' },
    global: { stubs: { 'el-icon': true } },
  })
}

describe('EmberSegmentTabs', () => {
  it('选中项位于视口右侧之外时，把容器滚到刚好露出选中项', async () => {
    const wrapper = mountTabs()
    const root = wrapper.get('[role="radiogroup"]').element as HTMLElement
    mockLayout(root, wrapper.findAll('[role="radio"]').map((item) => item.element as HTMLElement))

    await wrapper.setProps({ modelValue: 'd' })

    expect(root.scrollLeft).toBe(204)
  })

  it('选中项位于视口左侧之外时，把容器滚回选中项起点；已可见时不移动', async () => {
    const wrapper = mountTabs('e')
    const root = wrapper.get('[role="radiogroup"]').element as HTMLElement
    mockLayout(root, wrapper.findAll('[role="radio"]').map((item) => item.element as HTMLElement))
    root.scrollLeft = 304

    await wrapper.setProps({ modelValue: 'b' })
    expect(root.scrollLeft).toBe(104)

    await wrapper.setProps({ modelValue: 'c' })
    expect(root.scrollLeft).toBe(104)
  })

  it('方向键仍按单选语义切换到下一个分段', async () => {
    const wrapper = mountTabs('e')

    await wrapper.findAll('[role="radio"]')[4].trigger('keydown', { key: 'ArrowRight' })

    expect(wrapper.emitted('update:modelValue')?.[0]).toEqual(['a'])
    expect(wrapper.emitted('change')?.[0]).toEqual(['a'])
  })
})
