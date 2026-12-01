<script setup lang="ts">
import { computed } from 'vue'
import BrandMark from '@/components/common/BrandMark.vue'
import ProjectSourceLink from '@/components/common/ProjectSourceLink.vue'
import { useAuthStore } from '@/store/auth'

const currentYear = new Date().getFullYear()
const authStore = useAuthStore()
const isAuthenticated = computed(() => authStore.isAuthenticated)
</script>

<template>
  <footer class="border-t border-dashed border-gray-300/80 bg-white/45 px-4 py-8 sm:px-6">
    <div class="mx-auto flex max-w-[1040px] flex-col gap-5 sm:flex-row sm:items-center sm:justify-between">
      <div class="flex flex-col gap-2">
        <BrandMark size="sm" />
        <p class="text-xs text-gray-500">
          &copy; {{ currentYear }} Ember Project · 开源的 Emby 用户管理系统
        </p>
      </div>

      <div class="flex flex-wrap items-center gap-x-5 gap-y-2 text-sm">
        <router-link
          :to="{ name: 'register' }"
          class="font-medium text-gray-600 transition-colors hover:text-ember cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ember"
        >
          注册
        </router-link>
        <router-link
          :to="isAuthenticated ? '/console/dashboard' : '/login'"
          class="font-medium text-gray-600 transition-colors hover:text-ember cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ember"
        >
          {{ isAuthenticated ? '进入控制台' : '登录' }}
        </router-link>
        <span class="hidden h-3.5 w-px bg-gray-300 sm:inline-block" aria-hidden="true"></span>
        <ProjectSourceLink />
      </div>
    </div>
  </footer>
</template>
