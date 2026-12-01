<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'

/**
 * 首页银幕：抽象海报墙慢推镜头，中间压暗承载标题。
 * - `scrim` 控制压暗层不透明度（由外层根据入座比例计算），越小银幕越亮；
 * - `lightPoster()` 点亮一张当前在银幕可见范围内的海报，用于与入座联动。
 * 海报只有色块与几何图形，不展示任何真实片源。
 */

withDefaults(defineProps<{ scrim?: number }>(), { scrim: 1 })

/** 海报样式循环使用，6 列 × 5 张铺满银幕 */
const POSTER_STYLES = ['p1', 'p2', 'p3', 'p4', 'p5', 'p6', 'p7', 'p8']
const columns = Array.from({ length: 6 }, (_, column) =>
  Array.from({ length: 5 }, (_, row) => POSTER_STYLES[(row * 3 + column * 5 + 1) % POSTER_STYLES.length]),
)

const LIT_DURATION_MS = 1400

const screenRef = ref<HTMLElement | null>(null)
const reelRef = ref<HTMLElement | null>(null)
const timers = new Set<ReturnType<typeof setTimeout>>()

/**
 * 点亮一张海报约 1.4 秒。优先选银幕可见范围内的海报；
 * 拿不到布局尺寸时（如测试环境）退化为在全部海报中挑选。
 */
const lightPoster = () => {
  const screen = screenRef.value
  const reel = reelRef.value
  if (!screen || !reel) return

  const posters = Array.from(reel.querySelectorAll<HTMLElement>('.poster:not(.lit)'))
  const box = screen.getBoundingClientRect()
  const candidates = box.width > 0
    ? posters.filter((poster) => {
      const rect = poster.getBoundingClientRect()
      return rect.left > box.left && rect.right < box.right && rect.top > box.top && rect.bottom < box.bottom
    })
    : posters
  const target = candidates[Math.floor(Math.random() * candidates.length)]
  if (!target) return

  target.classList.add('lit')
  const timer = setTimeout(() => {
    target.classList.remove('lit')
    timers.delete(timer)
  }, LIT_DURATION_MS)
  timers.add(timer)
}

defineExpose({ lightPoster })

onBeforeUnmount(() => {
  timers.forEach((timer) => clearTimeout(timer))
  timers.clear()
})
</script>

<template>
  <div ref="screenRef" class="home-screen">
    <div ref="reelRef" class="reel" aria-hidden="true" data-testid="screen-reel">
      <div v-for="(column, columnIndex) in columns" :key="columnIndex" class="reel-column">
        <div v-for="(style, rowIndex) in column" :key="rowIndex" class="poster" :class="style"></div>
      </div>
    </div>
    <div class="scrim" :style="{ opacity: scrim }" aria-hidden="true" data-testid="screen-scrim"></div>
    <!-- 银幕两侧窄丝绒幕布，强化影院银幕而非显示器边框的视觉锚点 -->
    <div class="curtain curtain-left" aria-hidden="true"></div>
    <div class="curtain curtain-right" aria-hidden="true"></div>
    <div class="screen-copy">
      <slot />
    </div>
  </div>
</template>

<style scoped>
.home-screen {
  position: relative;
  margin: 0 auto;
  max-width: 860px;
  aspect-ratio: 2.35 / 1;
  min-height: 240px;
  overflow: hidden;
  border-radius: 14px;
  background: #141115;
  border: 1px solid rgba(43, 18, 24, 0.22);
  box-shadow:
    inset 0 0 0 1px rgba(255, 255, 255, 0.08),
    0 34px 72px -28px rgba(72, 18, 24, 0.45);
}

.curtain {
  position: absolute;
  top: 0;
  bottom: 0;
  width: 24px;
  pointer-events: none;
  z-index: 2;
}

.curtain-left {
  left: 0;
  background:
    repeating-linear-gradient(
      90deg,
      rgba(52, 6, 12, 0.96) 0 5px,
      rgba(122, 16, 26, 0.92) 5px 10px,
      rgba(68, 8, 15, 0.95) 10px 15px
    );
  box-shadow: 10px 0 20px -4px rgba(0, 0, 0, 0.55);
}

.curtain-right {
  right: 0;
  background:
    repeating-linear-gradient(
      270deg,
      rgba(52, 6, 12, 0.96) 0 5px,
      rgba(122, 16, 26, 0.92) 5px 10px,
      rgba(68, 8, 15, 0.95) 10px 15px
    );
  box-shadow: -10px 0 20px -4px rgba(0, 0, 0, 0.55);
}

@media (max-width: 639px) {
  .curtain {
    width: 14px;
  }
}

/* 慢推镜头：极慢推进并轻微平移，往返循环 */
.reel {
  position: absolute;
  inset: -40% -6%;
  display: grid;
  grid-template-columns: repeat(6, 1fr);
  gap: 14px;
  transform-origin: 55% 45%;
  animation: screen-push 38s ease-in-out infinite alternate;
}

@keyframes screen-push {
  from { transform: rotate(-6deg) scale(1) translate(0, 0); }
  to { transform: rotate(-6deg) scale(1.14) translate(-2.5%, -3%); }
}

.reel-column {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.poster {
  position: relative;
  aspect-ratio: 2 / 3;
  overflow: hidden;
  border-radius: 10px;
  box-shadow: 0 8px 18px -8px rgba(0, 0, 0, 0.6);
  transition: filter 0.5s ease, box-shadow 0.5s ease;
}

/* 细颗粒：让色块更像印刷海报 */
.poster::after {
  content: '';
  position: absolute;
  inset: 0;
  opacity: 0.18;
  mix-blend-mode: overlay;
  background-image: radial-gradient(rgba(255, 255, 255, 0.6) 1px, transparent 1px);
  background-size: 3px 3px;
}

.poster.lit {
  z-index: 1;
  filter: brightness(1.7) saturate(1.15);
  box-shadow: 0 0 0 2px rgba(255, 255, 255, 0.85), 0 0 36px 8px rgba(255, 210, 170, 0.55);
}

.p1 { background: linear-gradient(160deg, #1f3a4d, #0f1e29); }
.p1::before { content: ''; position: absolute; left: 50%; top: 30%; width: 46%; aspect-ratio: 1; transform: translateX(-50%); border-radius: 50%; background: #f2b34a; }
.p2 { background: linear-gradient(180deg, #e9d9c4 0 58%, #3b2f2a 58%); }
.p3 { background: linear-gradient(200deg, #6b2737, #2a0f17); }
.p3::before { content: ''; position: absolute; left: 14%; right: 14%; bottom: 18%; height: 2px; background: rgba(255, 255, 255, 0.7); }
.p4 { background: #b3141d; }
.p4::before { content: ''; position: absolute; inset: 22%; border: 3px solid #fff; border-radius: 50%; }
.p5 { background: linear-gradient(170deg, #c9d3cf, #7d8f88); }
.p6 { background: linear-gradient(180deg, #141a2e, #2f3a63); }
.p6::before { content: ''; position: absolute; inset: 0; opacity: 0.6; background: radial-gradient(circle at 70% 25%, #fff 1px, transparent 2px) 0 0 / 22px 22px; }
.p7 { background: linear-gradient(135deg, #d8a14a, #8a4b1d); }
.p8 { background: linear-gradient(180deg, #f4f1ec, #d9d4cb); }
.p8::before { content: ''; position: absolute; left: 20%; right: 20%; top: 24%; bottom: 40%; background: #1f1a1a; }

/* 压暗层：中间最暗以承载白色标题；不透明度由入座比例驱动 */
.scrim {
  position: absolute;
  inset: 0;
  background: radial-gradient(ellipse 62% 70% at 50% 50%, rgba(10, 12, 20, 0.8), rgba(10, 12, 20, 0.4) 70%, rgba(10, 12, 20, 0.2));
  transition: opacity 1.2s ease;
}

.screen-copy {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 24px;
  text-align: center;
  color: #fff;
}

@media (max-width: 639px) {
  .home-screen {
    aspect-ratio: auto;
    min-height: 300px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .reel {
    animation: none;
  }

  .poster.lit {
    filter: none;
    box-shadow: 0 8px 18px -8px rgba(0, 0, 0, 0.6);
  }
}
</style>
