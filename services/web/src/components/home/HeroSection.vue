<script setup lang="ts">
import { ref } from 'vue'
import HomeEntry from './HomeEntry.vue'
import HomeScreen from './HomeScreen.vue'
import SeatingHall from './SeatingHall.vue'
import { screenScrimOpacity } from './screening'

/**
 * 首页首屏：银幕（标题）+ 放映厅入座动画 + 注册 / 登录入口。
 * 银幕与座位联动：有人坐下时点亮一张海报；前排越满，银幕越亮，清场后暗回去。
 */

const screenRef = ref<InstanceType<typeof HomeScreen> | null>(null)
const scrim = ref(1)

const handleSeated = () => {
  screenRef.value?.lightPoster()
}

const handleOccupancy = (seatedCount: number, target: number) => {
  scrim.value = screenScrimOpacity(seatedCount, target)
}
</script>

<template>
  <section class="relative overflow-hidden px-4 pb-14 pt-16 sm:px-6 sm:pt-20 lg:pb-16">
    <!-- 放映机光束：从顶部柔和地打亮银幕 -->
    <div
      class="pointer-events-none absolute left-1/2 top-0 h-[640px] w-[120%] -translate-x-1/2 bg-[radial-gradient(ellipse_46%_100%_at_50%_0%,rgba(255,255,255,.95),rgba(255,255,255,0)_72%)]"
      aria-hidden="true"
    ></div>

    <div class="relative mx-auto max-w-[1040px]">
      <HomeScreen ref="screenRef" :scrim="scrim">
        <h1 class="text-[2.25rem] font-black leading-[1.05] tracking-tight [text-shadow:0_4px_30px_rgba(0,0,0,.5)] sm:text-6xl lg:text-7xl">
          你的私人放映厅
        </h1>
        <p class="mt-4 max-w-lg text-sm leading-7 text-white/95 [text-shadow:0_2px_12px_rgba(0,0,0,.55)] [text-wrap:balance] sm:text-lg">
          Ember 是这台 Emby 服务器的会员入口。注册之后，续费、求片和追剧更新都在这里处理。
        </p>
      </HomeScreen>

      <SeatingHall @seated="handleSeated" @occupancy="handleOccupancy" />

      <div class="mt-7">
        <HomeEntry />
      </div>
    </div>
  </section>
</template>
