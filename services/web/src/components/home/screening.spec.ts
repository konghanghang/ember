import { describe, expect, it } from 'vitest'
import {
  HALL_WIDTH,
  SEAT_ROWS,
  fillTarget,
  isPreseated,
  layoutSeats,
  pickEmptySeat,
  screenScrimOpacity,
  walkDurationMs,
  walkStartPercent,
} from './screening'

describe('screening', () => {
  it('每排座位数量与规格一致，并在放映厅内水平居中', () => {
    const rows = layoutSeats()
    rows.forEach((row, rowIndex) => {
      expect(row).toHaveLength(SEAT_ROWS[rowIndex].count)
      const left = row[0].x
      const right = HALL_WIDTH - (row[row.length - 1].x + row[row.length - 1].width)
      expect(Math.abs(left - right)).toBeLessThan(0.001)
    })
  })

  it('挑空座位时跳过已占用的座位，坐满返回 null', () => {
    const front = layoutSeats()[SEAT_ROWS.length - 1]
    const occupied = new Set(front.slice(1).map((seat) => seat.index))
    expect(pickEmptySeat(front, occupied, () => 0.99)?.index).toBe(front[0].index)
    expect(pickEmptySeat(front, new Set(front.map((seat) => seat.index)))).toBeNull()
  })

  it('坐满目标按前排六成向上取整', () => {
    expect(fillTarget(16)).toBe(10)
    expect(fillTarget(0)).toBe(0)
  })

  it('行人从离座位更近的一侧入场，时长与距离成正比', () => {
    expect(walkStartPercent(20)).toBe(-4)
    expect(walkStartPercent(80)).toBe(104)
    expect(walkDurationMs(-4, 46)).toBe(walkDurationMs(104, 54))
  })

  it('银幕压暗层随入座比例从 1 降到 0.72，超出目标不再变化', () => {
    expect(screenScrimOpacity(0, 10)).toBe(1)
    expect(screenScrimOpacity(5, 10)).toBe(0.86)
    expect(screenScrimOpacity(10, 10)).toBe(0.72)
    expect(screenScrimOpacity(20, 10)).toBe(0.72)
    expect(screenScrimOpacity(3, 0)).toBe(1)
  })

  it('后排预先入座是确定性的，大约三成', () => {
    const back = layoutSeats().slice(0, -1).flat()
    const preseated = back.filter((seat) => isPreseated(seat.row, seat.index))
    expect(preseated.length / back.length).toBeGreaterThan(0.2)
    expect(preseated.length / back.length).toBeLessThan(0.4)
    expect(back.filter((seat) => isPreseated(seat.row, seat.index))).toEqual(preseated)
  })
})
