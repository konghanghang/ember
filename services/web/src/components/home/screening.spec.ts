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
  it('每排座位数量与规格一致，水平居中且包含中轴过道与微弧排布', () => {
    const rows = layoutSeats()
    rows.forEach((row, rowIndex) => {
      const spec = SEAT_ROWS[rowIndex]
      expect(row).toHaveLength(spec.count)
      const left = row[0].x
      const right = HALL_WIDTH - (row[row.length - 1].x + row[row.length - 1].width)
      expect(Math.abs(left - right)).toBeLessThan(0.001)

      const half = Math.floor(spec.count / 2)
      const aisleGap = row[half].x - (row[half - 1].x + row[half - 1].width)
      expect(Math.abs(aisleGap - spec.centerAisle)).toBeLessThan(0.001)
      // 两侧座位比中间略微向银幕抬升，形成弧形影厅排布
      expect(row[0].y).toBeLessThan(row[half - 1].y)
      expect(row[0].y).toBe(row[row.length - 1].y)

      // 相邻两排之间为观众头部留足垂直间距，避免后排座椅压住前排观众
      if (rowIndex > 0) {
        const prevRow = rows[rowIndex - 1]
        const prevOuterBottom = prevRow[0].y + prevRow[0].height
        const currOuterHeadTop = row[0].y - row[0].height * 0.42 - row[0].width * 0.17
        expect(currOuterHeadTop).toBeGreaterThan(prevOuterBottom)
      }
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
