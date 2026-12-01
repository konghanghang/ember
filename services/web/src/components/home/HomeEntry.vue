<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { getRegistrationMode } from '@/api/auth'
import { useAuthStore } from '@/store/auth'

/**
 * 首页入口：注册 / 登录两个按钮 + 一行跟随注册模式的说明。
 * 首页只负责引导，兑换码的填写与校验留在注册页。
 * 注册模式读取失败或尚未返回时不显示说明，不猜测是否需要兑换码。
 * 已登录时把“登录”换成“进入控制台”。
 */

const authStore = useAuthStore()
const isAuthenticated = computed(() => authStore.isAuthenticated)

const mode = ref<'invite' | 'open' | null>(null)

const modeText = computed(() => {
  if (mode.value === 'invite') return '注册需要兑换码，没有请联系服务器管理员'
  if (mode.value === 'open') return '现在开放注册，不需要兑换码'
  return ''
})

onMounted(async () => {
  try {
    const res = await getRegistrationMode()
    mode.value = res.mode
  } catch {
    // 读取失败时不显示说明，注册页会按真实模式处理。
  }
})
</script>

<template>
  <div class="flex flex-col items-center gap-3 text-center">
    <div class="flex flex-wrap items-center justify-center gap-3">
      <router-link
        v-if="isAuthenticated"
        to="/console/dashboard"
        class="btn-ember inline-flex h-12 items-center justify-center rounded-xl px-7 text-base font-bold shadow-sm cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ember"
      >
        进入控制台
      </router-link>
      <router-link
        :to="{ name: 'register' }"
        :class="isAuthenticated
          ? 'inline-flex h-12 items-center justify-center rounded-xl bg-white px-7 text-base font-bold text-gray-800 ring-1 ring-gray-900/15 transition-shadow hover:ring-gray-900/40 cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-gray-800'
          : 'btn-ember inline-flex h-12 items-center justify-center rounded-xl px-7 text-base font-bold shadow-sm cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ember'"
      >
        注册
      </router-link>
      <router-link
        v-if="!isAuthenticated"
        to="/login"
        class="inline-flex h-12 items-center justify-center rounded-xl bg-white px-7 text-base font-bold text-gray-800 ring-1 ring-gray-900/15 transition-shadow hover:ring-gray-900/40 cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-gray-800"
      >
        登录
      </router-link>
    </div>
    <div class="min-h-[1.25rem]">
      <p v-if="modeText" class="text-sm font-semibold text-gray-600" data-testid="registration-mode">{{ modeText }}</p>
    </div>
  </div>
</template>
