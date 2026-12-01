<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import {
  AISLE_Y,
  HALL_HEIGHT,
  HALL_WIDTH,
  SEAT_ROWS,
  SHIRT_COLORS,
  fillTarget,
  isPreseated,
  layoutSeats,
  pickEmptySeat,
  walkDurationMs,
  walkStartPercent,
} from './screening'

/**
 * 首页放映厅：四排座椅 + 观众入座动画。
 *
 * 流程：每隔 SPAWN_INTERVAL_MS 派一位行人从近侧屏幕外沿过道走到前排空座位前，
 * 到达后“坐下”（行人缩小淡出，座位上显示观众）。前排坐到目标人数后停留几个周期再整体清场，循环往复。
 *
 * - 每次有人坐下触发 `seated`；入座人数变化（含清场）触发 `occupancy`，供外层联动银幕。
 * - 系统开启“减少动态效果”时不启动任何计时器，前排固定显示部分观众。
 * - 页面不可见时跳过派人，组件卸载时清理全部计时器。
 */

const emit = defineEmits<{
  (e: 'seated'): void
  (e: 'occupancy', seatedCount: number, target: number): void
}>()

const SPAWN_INTERVAL_MS = 1500
/** 坐满后再等几个派人周期才清场，让观众看清“坐满”的状态 */
const FULL_HOLD_TICKS = 3
/** 行人插入后等一小段时间再设置终点，保证 CSS 过渡从起点开始 */
const WALK_START_DELAY_MS = 20
const SIT_FADE_MS = 500

interface Walker {
  id: number
  left: number
  dir: 1 | -1
  color: string
  duration: number
  sitting: boolean
}

const rows = layoutSeats()
const frontRowIndex = rows.length - 1
const frontSeats = rows[frontRowIndex]
const target = fillTarget(frontSeats.length)

/** 已被行人“预定”的座位（含正在走过去的） */
const reserved = new Set<number>()
/** 已经坐下、需要显示观众的座位 */
const seated = reactive(new Set<number>())
const walkers = ref<Walker[]>([])

const hallRef = ref<HTMLElement | null>(null)
const scale = ref(1)
const timers = new Set<ReturnType<typeof setTimeout>>()
let spawnTimer: ReturnType<typeof setInterval> | null = null
let fullTicks = 0
let nextWalkerId = 0

const aisleTopPercent = (AISLE_Y / HALL_HEIGHT) * 100
const viewBox = `0 0 ${HALL_WIDTH} ${HALL_HEIGHT}`

const prefersReducedMotion = () =>
  typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches === true

const schedule = (fn: () => void, delay: number) => {
  const timer = setTimeout(() => {
    timers.delete(timer)
    fn()
  }, delay)
  timers.add(timer)
}

/** 观众剪影（头 + 肩），尺寸随座位大小缩放 */
const personShape = (seat: (typeof frontSeats)[number]) => {
  const shoulderWidth = seat.width * 0.62
  return {
    shoulder: {
      x: seat.cx - shoulderWidth / 2,
      y: seat.y - seat.height * 0.45,
      width: shoulderWidth,
      height: seat.height * 0.7,
      rx: shoulderWidth * 0.35,
    },
    head: { cx: seat.cx, cy: seat.y - seat.height * 0.62, r: seat.width * 0.2 },
  }
}

const backAudience = computed(() =>
  rows
    .slice(0, frontRowIndex)
    .flat()
    .filter((seat) => isPreseated(seat.row, seat.index))
    .map((seat) => ({ key: `${seat.row}-${seat.index}`, color: SHIRT_COLORS[(seat.index + seat.row) % SHIRT_COLORS.length], ...personShape(seat) })),
)

const frontAudience = computed(() =>
  frontSeats.map((seat) => ({ key: seat.index, index: seat.index, color: SHIRT_COLORS[seat.index % SHIRT_COLORS.length], ...personShape(seat) })),
)

const emitOccupancy = () => emit('occupancy', seated.size, target)

let roundId = 0

/** 派一位行人走向前排空座；没有空座时什么都不做 */
const spawnWalker = () => {
  const seat = pickEmptySeat(frontSeats, reserved)
  if (!seat) return
  reserved.add(seat.index)
  const currentRound = roundId

  const targetPercent = (seat.cx / HALL_WIDTH) * 100
  const startPercent = walkStartPercent(targetPercent)
  const walker = reactive<Walker>({
    id: nextWalkerId++,
    left: startPercent,
    dir: startPercent < targetPercent ? 1 : -1,
    color: SHIRT_COLORS[seat.index % SHIRT_COLORS.length],
    duration: walkDurationMs(startPercent, targetPercent),
    sitting: false,
  })
  walkers.value.push(walker)

  schedule(() => {
    if (currentRound !== roundId) return
    walker.left = targetPercent
  }, WALK_START_DELAY_MS)

  schedule(() => {
    if (currentRound !== roundId) return
    walker.sitting = true
    seated.add(seat.index)
    emit('seated')
    emitOccupancy()
    schedule(() => {
      walkers.value = walkers.value.filter((item) => item.id !== walker.id)
    }, SIT_FADE_MS)
  }, WALK_START_DELAY_MS + walker.duration)
}

/** 清场：前排观众全部离席，银幕随之暗回去 */
const resetFront = () => {
  roundId += 1
  reserved.clear()
  seated.clear()
  walkers.value = []
  fullTicks = 0
  emitOccupancy()
}

/** 派人节拍：目标人数全部落座后再停留 FULL_HOLD_TICKS 个周期清场 */
const tick = () => {
  if (typeof document !== 'undefined' && document.hidden) return
  if (reserved.size >= target) {
    if (seated.size < target) return
    fullTicks += 1
    if (fullTicks > FULL_HOLD_TICKS) resetFront()
    return
  }
  spawnWalker()
}

/** 行人尺寸随放映厅宽度等比缩放，窄屏下不会比座位大一截 */
const syncScale = () => {
  const width = hallRef.value?.clientWidth ?? HALL_WIDTH
  scale.value = Math.min(1, width / HALL_WIDTH) || 1
}

onMounted(() => {
  syncScale()
  window.addEventListener('resize', syncScale)

  if (prefersReducedMotion()) {
    // 不做动画：前排每隔两个座位固定坐一位观众，并同步银幕亮度
    frontSeats.filter((_, k) => k % 3 === 0).forEach((seat) => seated.add(seat.index))
    emitOccupancy()
    return
  }

  spawnWalker()
  spawnTimer = setInterval(tick, SPAWN_INTERVAL_MS)
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', syncScale)
  if (spawnTimer) clearInterval(spawnTimer)
  timers.forEach((timer) => clearTimeout(timer))
  timers.clear()
})

defineExpose({ target })
</script>

<template>
  <div ref="hallRef" class="hall" aria-hidden="true" :style="{ '--walker-scale': scale }">
    <svg class="seats" :viewBox="viewBox" data-testid="hall-seats">
      <defs>
        <linearGradient v-for="(row, rowIndex) in SEAT_ROWS" :id="`seat-row-${rowIndex}`" :key="rowIndex" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" :stop-color="row.colorTop" />
          <stop offset="1" :stop-color="row.colorBottom" />
        </linearGradient>
      </defs>

      <!-- 前排前的过道 -->
      <rect x="0" y="196" :width="HALL_WIDTH" height="34" rx="6" fill="rgba(160,60,50,.10)" />

      <!-- 观众画在椅背之前，椅背会遮住肩膀下半部分 -->
      <g v-for="person in backAudience" :key="person.key">
        <rect v-bind="person.shoulder" :fill="person.color" />
        <circle v-bind="person.head" fill="#2b1218" />
      </g>
      <g
        v-for="person in frontAudience"
        :key="person.key"
        class="front-person"
        :class="{ hidden: !seated.has(person.index) }"
        :data-seat="person.index"
      >
        <rect v-bind="person.shoulder" :fill="person.color" />
        <circle v-bind="person.head" fill="#2b1218" />
      </g>

      <template v-for="row in rows" :key="row[0].row">
        <g v-for="seat in row" :key="seat.index">
          <rect :x="seat.x" :y="seat.y" :width="seat.width" :height="seat.height" :rx="seat.height / 3" :fill="`url(#seat-row-${seat.row})`" />
          <rect :x="seat.x + 3" :y="seat.y + 2" :width="seat.width - 6" height="3" rx="1.5" fill="rgba(255,255,255,.25)" />
        </g>
      </template>
    </svg>

    <div class="walkers">
      <div
        v-for="walker in walkers"
        :key="walker.id"
        class="walker-track"
        :style="{ transform: `translate3d(${walker.left}%, 0, 0)`, transitionDuration: walker.sitting ? '0ms' : `${walker.duration}ms` }"
      >
        <div
          class="walker"
          :class="{ sitting: walker.sitting }"
          :style="{ top: `${aisleTopPercent}%` }"
          data-testid="hall-walker"
        >
          <div class="figure" :style="{ '--dir': walker.dir, '--shirt': walker.color }">
            <span class="arm a"></span>
            <span class="leg a"></span>
            <span class="leg b"></span>
            <span class="torso"></span>
            <span class="head"></span>
            <span class="arm b"></span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.hall {
  position: relative;
  margin: 28px auto 0;
  max-width: 1000px;
}

.seats {
  display: block;
  width: 100%;
  height: auto;
  overflow: visible;
}

.front-person {
  transition: opacity 0.5s ease, transform 0.5s ease;
}

.front-person.hidden {
  opacity: 0;
  transform: translateY(6px);
}

.walkers {
  position: absolute;
  inset: 0;
  pointer-events: none;
}

/* 行人轨道：外层通过 translate3d 走合成层平移，内层负责定位与坐下缩放 */
.walker-track {
  position: absolute;
  inset: 0;
  transition-property: transform;
  transition-timing-function: linear;
  will-change: transform;
}

.walker {
  position: absolute;
  left: 0;
  transform: translate(-50%, -100%) scale(var(--walker-scale, 1));
  transform-origin: 50% 100%;
}

.walker.sitting {
  opacity: 0;
  transform: translate(-50%, -125%) scale(calc(var(--walker-scale, 1) * 0.6));
  transition: transform 0.45s ease-in, opacity 0.45s ease-in;
}

.figure {
  position: relative;
  width: 26px;
  height: 66px;
  transform: scaleX(var(--dir, 1));
  animation: walker-bob 0.5s ease-in-out infinite alternate;
}

@keyframes walker-bob {
  from { transform: scaleX(var(--dir, 1)) translateY(0); }
  to { transform: scaleX(var(--dir, 1)) translateY(-2px); }
}

.figure span {
  position: absolute;
  display: block;
  background: #2b1218;
}

.figure .head { left: 7px; top: 0; width: 12px; height: 12px; border-radius: 50%; }
.figure .torso { left: 5px; top: 13px; width: 16px; height: 26px; border-radius: 7px 7px 4px 4px; background: var(--shirt); }
.figure .leg { top: 37px; width: 6px; height: 28px; border-radius: 3px; transform-origin: 50% 2px; animation: walker-stride 0.5s ease-in-out infinite alternate; }
.figure .leg.a { left: 7px; }
.figure .leg.b { left: 13px; animation-direction: alternate-reverse; }
.figure .arm { top: 15px; width: 5px; height: 22px; border-radius: 3px; transform-origin: 50% 2px; background: var(--shirt); filter: brightness(0.8); animation: walker-stride 0.5s ease-in-out infinite alternate-reverse; }
.figure .arm.a { left: 3px; }
.figure .arm.b { left: 18px; animation-direction: alternate; }

/* 脚下影子 */
.figure::after {
  content: '';
  position: absolute;
  left: -4px;
  right: -4px;
  bottom: -4px;
  height: 6px;
  border-radius: 50%;
  background: rgba(40, 10, 14, 0.35);
}

@keyframes walker-stride {
  from { transform: rotate(22deg); }
  to { transform: rotate(-22deg); }
}

@media (max-width: 639px) {
  .hall {
    margin-top: 28px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .walkers {
    display: none;
  }
}
</style>
