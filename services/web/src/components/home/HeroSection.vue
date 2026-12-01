<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import HomeEntry from './HomeEntry.vue'
import HomeScreen from './HomeScreen.vue'
import SeatingHall from './SeatingHall.vue'
import { MAX_SCREEN_BRIGHTEN, screenScrimOpacity } from './screening'

/**
 * 首页首屏：银幕（标题）+ 放映厅入座动画 + 注册 / 登录入口。
 * 银幕与座位联动：有人坐下时点亮一张海报；前排越满，银幕与漫反射光晕越亮，清场后暗回去。
 * 桌面端在未开启减弱动效时提供轻量 CSS 3D 透视与鼠标微视差。
 */

const screenRef = ref<InstanceType<typeof HomeScreen> | null>(null)
const scrim = ref(1)
const tiltX = ref(0)
const tiltY = ref(0)
const parallaxEnabled = ref(false)

/** 银幕漫反射光晕强度（0.35 ~ 1），随入座提亮同步增强 */
const screenGlow = computed(() => {
  const ratio = MAX_SCREEN_BRIGHTEN > 0 ? (1 - scrim.value) / MAX_SCREEN_BRIGHTEN : 0
  return Number(Math.min(1, Math.max(0.35, 0.35 + ratio * 0.65)).toFixed(3))
})

const handleSeated = () => {
  screenRef.value?.lightPoster()
}

const handleOccupancy = (seatedCount: number, target: number) => {
  scrim.value = screenScrimOpacity(seatedCount, target)
}

/** 根据指针在首屏区域内的归一化位置更新微视差角度（-1 ~ 1） */
const handlePointerMove = (event: PointerEvent) => {
  if (!parallaxEnabled.value) return
  const target = event.currentTarget as HTMLElement | null
  if (!target) return
  const rect = target.getBoundingClientRect()
  if (rect.width <= 0 || rect.height <= 0) return
  const nx = ((event.clientX - rect.left) / rect.width - 0.5) * 2
  const ny = ((event.clientY - rect.top) / rect.height - 0.5) * 2
  tiltX.value = Math.max(-1, Math.min(1, nx))
  tiltY.value = Math.max(-1, Math.min(1, ny))
}

const resetTilt = () => {
  tiltX.value = 0
  tiltY.value = 0
}

onMounted(() => {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
  const finePointer = window.matchMedia('(pointer: fine)').matches
  const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  parallaxEnabled.value = finePointer && !reducedMotion
})
</script>

<template>
  <section
    id="home-hall"
    class="relative scroll-mt-24 overflow-hidden px-4 pb-14 pt-6 sm:px-6 sm:pt-8 lg:pb-16"
    @pointermove="handlePointerMove"
    @pointerleave="resetTilt"
  >
    <!-- 放映机光束：从顶部柔和地打亮银幕 -->
    <div
      class="pointer-events-none absolute left-1/2 top-0 h-[640px] w-[120%] -translate-x-1/2 bg-[radial-gradient(ellipse_46%_100%_at_50%_0%,rgba(255,255,255,.95),rgba(255,255,255,0)_72%)]"
      aria-hidden="true"
    ></div>

    <div
      class="cinema-stage relative mx-auto max-w-[1040px]"
      :style="{ '--tilt-x': tiltX, '--tilt-y': tiltY, '--screen-glow': screenGlow }"
    >
      <div class="stage-screen">
        <HomeScreen ref="screenRef" :scrim="scrim">
          <h1 class="text-[2.25rem] font-black leading-[1.05] tracking-tight [text-shadow:0_4px_30px_rgba(0,0,0,.5)] sm:text-6xl lg:text-7xl">
            你的私人放映厅
          </h1>
          <p class="mt-4 max-w-lg text-sm leading-7 text-white/95 [text-shadow:0_2px_12px_rgba(0,0,0,.55)] [text-wrap:balance] sm:text-lg">
            Ember 是这台 Emby 服务器的会员入口。注册之后，续费、求片和追剧更新都在这里处理。
          </p>
        </HomeScreen>
      </div>

      <!-- 银幕漫反射光晕：把银幕光线自然洒向下方放映厅前排与过道 -->
      <div class="stage-spill" aria-hidden="true"></div>

      <div class="stage-hall">
        <SeatingHall :screen-glow="screenGlow" @seated="handleSeated" @occupancy="handleOccupancy" />
      </div>

      <div class="mt-7">
        <HomeEntry />
      </div>
    </div>
  </section>
</template>

<style scoped>
.cinema-stage {
  perspective: 1100px;
}

.stage-screen {
  position: relative;
  z-index: 2;
  transform: rotateX(calc(var(--tilt-y, 0) * -2deg)) rotateY(calc(var(--tilt-x, 0) * 2.4deg)) translateZ(0);
  transition: transform 240ms cubic-bezier(0.22, 1, 0.36, 1);
  will-change: transform;
}

.stage-spill {
  position: relative;
  z-index: 1;
  margin: -18px auto -24px;
  height: 64px;
  max-width: 780px;
  pointer-events: none;
  background: radial-gradient(
    ellipse 62% 100% at 50% 0%,
    rgba(245, 184, 100, 0.24) 0%,
    rgba(179, 20, 29, 0.1) 48%,
    rgba(179, 20, 29, 0) 78%
  );
  opacity: var(--screen-glow, 0.35);
  transition: opacity 1.2s ease;
}

.stage-hall {
  position: relative;
  z-index: 1;
  transform-origin: 50% 0%;
  transform: rotateX(9deg) translate3d(calc(var(--tilt-x, 0) * -6px), calc(var(--tilt-y, 0) * -3px), 0);
  transition: transform 280ms cubic-bezier(0.22, 1, 0.36, 1);
  will-change: transform;
}

@media (max-width: 639px) {
  .stage-hall {
    transform: rotateX(5deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .stage-screen,
  .stage-hall {
    transform: none;
    transition: none;
  }
}
</style>
