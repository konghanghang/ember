/**
 * 首页放映厅的纯逻辑：座位布局、入座选择、行走时长与银幕亮度。
 * 组件只负责渲染与计时，规则集中在这里便于测试。
 * 坐标统一使用放映厅 SVG 的 viewBox 单位（HALL_WIDTH × HALL_HEIGHT）。
 */

export const HALL_WIDTH = 1000
export const HALL_HEIGHT = 276
/** 前排之前的过道纵坐标（行人脚下的位置） */
export const AISLE_Y = 266

export interface SeatRowSpec {
  y: number
  count: number
  width: number
  height: number
  gap: number
  /** 中轴过道宽度：把每排分成左右两区，并形成向银幕收拢的影厅透视 */
  centerAisle: number
  /** 两侧向银幕方向的微弧抬升量（px） */
  arcLift: number
  colorTop: string
  colorBottom: string
}

/** 从远排到近排：越靠前座位越宽大、排幅越宽、颜色越深，行距预留足够头部空间避免与前排座椅重叠 */
export const SEAT_ROWS: SeatRowSpec[] = [
  { y: 34, count: 18, width: 26, height: 20, gap: 11, centerAisle: 52, arcLift: 8, colorTop: '#e7a9ac', colorBottom: '#d48288' },
  { y: 82, count: 16, width: 32, height: 24, gap: 12, centerAisle: 64, arcLift: 10, colorTop: '#dc737a', colorBottom: '#c2515a' },
  { y: 136, count: 14, width: 38, height: 29, gap: 14, centerAisle: 76, arcLift: 12, colorTop: '#cc3b45', colorBottom: '#9f202a' },
  { y: 198, count: 14, width: 44, height: 34, gap: 14, centerAisle: 88, arcLift: 14, colorTop: '#b3141d', colorBottom: '#7e0d15' },
]

/** 观众上衣颜色：低饱和的多色，避免整片红色 */
export const SHIRT_COLORS = ['#d9a441', '#3f6f78', '#7a4a8c', '#c9653f', '#2f4a6b', '#5b7f4a', '#8b5a2b', '#4a4f8c']

export interface Seat {
  row: number
  index: number
  x: number
  /** 座位中心横坐标 */
  cx: number
  y: number
  width: number
  height: number
}

/** 按行规格把每排座位分左右两区居中排布，并施加影院微弧曲线（外层为排，远排在前） */
export function layoutSeats(rows: SeatRowSpec[] = SEAT_ROWS, hallWidth = HALL_WIDTH): Seat[][] {
  return rows.map((row, rowIndex) => {
    const halfCount = Math.floor(row.count / 2)
    const total =
      row.count * row.width +
      Math.max(0, row.count - 2) * row.gap +
      (row.count > 1 ? row.centerAisle : 0)
    const startX = (hallWidth - total) / 2
    const halfSpan = Math.max(1, total / 2)

    return Array.from({ length: row.count }, (_, index) => {
      const extraAisle = index >= halfCount ? row.centerAisle - row.gap : 0
      const x = startX + index * (row.width + row.gap) + extraAisle
      const cx = x + row.width / 2
      const normalized = (cx - hallWidth / 2) / halfSpan
      const y = Number((row.y - normalized * normalized * row.arcLift).toFixed(2))
      return { row: rowIndex, index, x, cx, y, width: row.width, height: row.height }
    })
  })
}

/**
 * 后排预先坐着的观众：按位置确定性地挑约三成座位，
 * 不用随机数，保证每次渲染一致、测试可复现。
 */
export function isPreseated(row: number, index: number): boolean {
  return (index * 7 + row * 3) % 10 < 3
}

/** 前排入座到这个比例后视为“坐满”，等待一段时间再清场 */
export const FRONT_FILL_RATIO = 0.6

export function fillTarget(frontSeatCount: number): number {
  return Math.ceil(frontSeatCount * FRONT_FILL_RATIO)
}

/** 从空座位中随机挑一个；没有空位时返回 null */
export function pickEmptySeat(seats: Seat[], occupied: ReadonlySet<number>, random: () => number = Math.random): Seat | null {
  const empty = seats.filter((seat) => !occupied.has(seat.index))
  if (empty.length === 0) return null
  return empty[Math.min(empty.length - 1, Math.floor(random() * empty.length))]
}

/** 行人从离座位更近的一侧屏幕外入场，返回起点横坐标（百分比） */
export function walkStartPercent(targetPercent: number): number {
  return targetPercent < 50 ? -4 : 104
}

/** 行走时长与距离成正比，保证不同座位的步速一致 */
export const WALK_MS_PER_PERCENT = 110

export function walkDurationMs(fromPercent: number, toPercent: number): number {
  return Math.abs(toPercent - fromPercent) * WALK_MS_PER_PERCENT
}

/** 银幕压暗层最多减淡的比例：坐满时压暗层降到 1 - 0.28 = 72% */
export const MAX_SCREEN_BRIGHTEN = 0.28

/** 前排越满，银幕压暗层越淡（银幕越亮）；空场时为 1 */
export function screenScrimOpacity(occupiedCount: number, target: number): number {
  if (target <= 0) return 1
  const ratio = Math.min(1, Math.max(0, occupiedCount / target))
  return Number((1 - ratio * MAX_SCREEN_BRIGHTEN).toFixed(3))
}
