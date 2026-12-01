import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import SeatingHall from './SeatingHall.vue'
import { SEAT_ROWS, fillTarget } from './screening'

const FRONT_COUNT = SEAT_ROWS[SEAT_ROWS.length - 1].count
const TARGET = fillTarget(FRONT_COUNT)

function mockReducedMotion(reduce: boolean) {
  window.matchMedia = vi.fn().mockReturnValue({ matches: reduce }) as unknown as typeof window.matchMedia
}

const visibleFrontCount = (wrapper: ReturnType<typeof mount>) =>
  wrapper.findAll('.front-person').filter((person) => !person.classes('hidden')).length

describe('SeatingHall', () => {
  const originalMatchMedia = window.matchMedia

  beforeEach(() => {
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
    window.matchMedia = originalMatchMedia
  })

  it('行人走到座位后坐下：观众出现在前排，并通知外层', async () => {
    mockReducedMotion(false)
    const wrapper = mount(SeatingHall)
    await flushPromises()

    expect(wrapper.findAll('[data-testid="hall-walker"]')).toHaveLength(1)
    expect(visibleFrontCount(wrapper)).toBe(0)

    // 最远的行走距离约 58%，110ms/% ≈ 6.4s
    await vi.advanceTimersByTimeAsync(7000)

    expect(wrapper.emitted('seated')?.length).toBeGreaterThanOrEqual(1)
    expect(visibleFrontCount(wrapper)).toBeGreaterThanOrEqual(1)
    const occupancy = wrapper.emitted('occupancy')!
    expect(occupancy.at(-1)?.[1]).toBe(TARGET)
    wrapper.unmount()
  })

  it('前排坐满后停留几个周期再清场，清场时入座人数归零', async () => {
    mockReducedMotion(false)
    const wrapper = mount(SeatingHall)

    // 足够长：坐满目标人数并经过停留周期
    await vi.advanceTimersByTimeAsync(60_000)

    const counts = wrapper.emitted('occupancy')!.map(([count]) => count as number)
    expect(Math.max(...counts)).toBe(TARGET)
    expect(counts).toContain(0)
    expect(Math.max(...counts)).toBeLessThanOrEqual(TARGET)
    wrapper.unmount()
  })

  it('减少动态效果时不派行人、不启动计时器，前排固定坐着部分观众', async () => {
    mockReducedMotion(true)
    const wrapper = mount(SeatingHall)
    await vi.advanceTimersByTimeAsync(10_000)

    expect(wrapper.findAll('[data-testid="hall-walker"]')).toHaveLength(0)
    expect(visibleFrontCount(wrapper)).toBe(Math.ceil(FRONT_COUNT / 3))
    expect(wrapper.emitted('seated')).toBeUndefined()
    expect(wrapper.emitted('occupancy')).toEqual([[Math.ceil(FRONT_COUNT / 3), TARGET]])
    expect(vi.getTimerCount()).toBe(0)
    wrapper.unmount()
  })

  it('卸载后清理全部计时器', async () => {
    mockReducedMotion(false)
    const wrapper = mount(SeatingHall)
    await vi.advanceTimersByTimeAsync(2000)
    wrapper.unmount()
    expect(vi.getTimerCount()).toBe(0)
  })
})
