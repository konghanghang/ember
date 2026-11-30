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
  <div class="flex flex-col items-center gap-3.5 text-center">
    <div class="flex gap-3">
      <router-link
        :to="{ name: 'register' }"
        class="inline-flex h-12 items-center justify-center rounded-xl bg-[#fde3d3] px-7 text-base font-bold text-[#8f2410] shadow-[0_10px_24px_-12px_rgba(200,80,40,.6),inset_0_0_0_1px_rgba(143,36,16,.15)] transition-colors hover:bg-[#f9cdb2] cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-[#8f2410]"
      >
        注册
      </router-link>
      <router-link
        :to="isAuthenticated ? '/console/dashboard' : '/login'"
        class="inline-flex h-12 items-center justify-center rounded-xl bg-white px-7 text-base font-bold text-gray-800 ring-1 ring-gray-900/15 transition-shadow hover:ring-gray-900/40 cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-gray-800"
      >
        {{ isAuthenticated ? '进入控制台' : '登录' }}
      </router-link>
    </div>
    <p v-if="modeText" class="text-sm font-semibold text-gray-600" data-testid="registration-mode">{{ modeText }}</p>
  </div>
</template>
