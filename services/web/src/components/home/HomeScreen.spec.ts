import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import HomeScreen from './HomeScreen.vue'

describe('HomeScreen', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('压暗层不透明度跟随 scrim', () => {
    const wrapper = mount(HomeScreen, { props: { scrim: 0.8 } })
    expect(wrapper.get('[data-testid="screen-scrim"]').attributes('style')).toContain('opacity: 0.8')
  })

  it('lightPoster 点亮一张海报，约 1.4 秒后熄灭', async () => {
    const wrapper = mount(HomeScreen)
    ;(wrapper.vm as unknown as { lightPoster: () => void }).lightPoster()
    expect(wrapper.findAll('.poster.lit')).toHaveLength(1)

    vi.advanceTimersByTime(1400)
    expect(wrapper.findAll('.poster.lit')).toHaveLength(0)
  })

  it('卸载时清理点亮计时器', () => {
    const wrapper = mount(HomeScreen)
    ;(wrapper.vm as unknown as { lightPoster: () => void }).lightPoster()
    wrapper.unmount()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('标题通过插槽渲染在银幕上', () => {
    const wrapper = mount(HomeScreen, { slots: { default: '<h1>你的私人放映厅</h1>' } })
    expect(wrapper.get('h1').text()).toBe('你的私人放映厅')
  })
})
