<script setup lang="ts">
import { computed } from 'vue'
import BrandMark from '@/components/common/BrandMark.vue'
import ProjectSourceLink from '@/components/common/ProjectSourceLink.vue'
import { useAuthStore } from '@/store/auth'

/**
 * 首页顶栏：只有品牌、源码链接和一个账号入口，移动端不需要折叠菜单。
 */
const authStore = useAuthStore()
const isAuthenticated = computed(() => authStore.isAuthenticated)
</script>

<template>
  <nav class="absolute inset-x-0 top-0 z-10" aria-label="主导航">
    <div class="mx-auto flex h-20 max-w-6xl items-center justify-between px-4 sm:px-6">
      <router-link to="/" class="rounded-lg cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ember" aria-label="Ember 首页">
        <BrandMark />
      </router-link>

      <div class="flex items-center gap-2 sm:gap-3">
        <ProjectSourceLink :show-commit="false" />
        <router-link
          :to="isAuthenticated ? '/console/dashboard' : '/login'"
          class="inline-flex h-10 items-center rounded-xl border border-gray-300 bg-white px-4 text-sm font-semibold text-gray-900 transition-colors hover:border-gray-900 cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ember"
        >
          {{ isAuthenticated ? '进入控制台' : '登录' }}
        </router-link>
      </div>
    </div>
  </nav>
</template>
