<script setup lang="ts">
import { computed } from 'vue'
import BrandMark from '@/components/common/BrandMark.vue'
import { useAuthStore } from '@/store/auth'

/**
 * 首页悬浮顶栏：与放映厅主内容区同宽对齐，提供品牌标识、页内锚点与账号动作入口。
 */
const authStore = useAuthStore()
const isAuthenticated = computed(() => authStore.isAuthenticated)

const scrollToSection = (sectionId: string) => {
  const el = document.getElementById(sectionId)
  if (!el) return
  const reducedMotion =
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches
  el.scrollIntoView({ behavior: reducedMotion ? 'auto' : 'smooth', block: 'start' })
}
</script>

<template>
  <header class="sticky top-3 z-30 px-4 sm:px-6">
    <nav
      aria-label="主导航"
      class="mx-auto flex h-14 max-w-[1040px] items-center justify-between rounded-2xl border border-gray-200/80 bg-white/80 px-3.5 shadow-[0_10px_30px_-18px_rgba(31,26,26,0.22)] backdrop-blur-md sm:px-5"
    >
      <router-link
        to="/"
        class="rounded-lg cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ember"
        aria-label="Ember 首页"
      >
        <BrandMark />
      </router-link>

      <div class="hidden items-center gap-1 md:flex">
        <button
          type="button"
          class="cursor-pointer rounded-xl px-3.5 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100/80 hover:text-gray-900 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ember"
          @click="scrollToSection('home-hall')"
        >
          放映厅
        </button>
        <button
          type="button"
          class="cursor-pointer rounded-xl px-3.5 py-1.5 text-sm font-medium text-gray-600 transition-colors hover:bg-gray-100/80 hover:text-gray-900 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ember"
          @click="scrollToSection('home-after-entry')"
        >
          入场之后
        </button>
      </div>

      <div class="flex items-center gap-1.5 sm:gap-2.5">
        <template v-if="isAuthenticated">
          <router-link
            to="/console/dashboard"
            class="btn-ember inline-flex h-9 items-center rounded-xl px-4 text-sm font-semibold cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ember"
          >
            进入控制台
          </router-link>
        </template>
        <template v-else>
          <router-link
            to="/login"
            class="inline-flex h-9 items-center rounded-xl px-3 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-100 hover:text-gray-900 cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ember"
          >
            登录
          </router-link>
          <router-link
            :to="{ name: 'register' }"
            class="btn-ember inline-flex h-9 items-center rounded-xl px-4 text-sm font-semibold cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ember"
          >
            注册
          </router-link>
        </template>
      </div>
    </nav>
  </header>
</template>
