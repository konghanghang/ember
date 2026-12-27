<template>
  <div class="min-h-screen bg-cinema-bg flex items-center justify-center px-4 py-10">
    <div class="w-full max-w-md bg-white rounded-2xl border border-gray-100 shadow-sm p-6 sm:p-8 space-y-6">
      <div class="flex items-center justify-between">
        <BrandMark />
        <el-tag v-if="statusTag" :type="statusTag.type" effect="light">{{ statusTag.label }}</el-tag>
      </div>

      <div class="space-y-1">
        <h1 class="text-2xl font-bold text-gray-900">入群人机验证</h1>
        <p v-if="info?.displayName" class="text-sm text-gray-600">
          成员：{{ info.displayName }}
        </p>
      </div>

      <div v-if="loading" class="py-8 text-center text-sm text-gray-500">
        正在加载验证信息...
      </div>

      <div v-else-if="loadError" class="rounded-xl bg-red-50 border border-red-100 p-4 text-sm text-red-700">
        {{ loadError }}
      </div>

      <div v-else-if="submitted || info?.status === 'passed' || info?.status === 'manual_passed'" class="rounded-xl bg-emerald-50 border border-emerald-100 p-4 text-sm text-emerald-700 space-y-1">
        <p class="font-semibold">验证已通过</p>
        <p>群内发言限制已解除，现在可以关闭页面返回 Telegram 群聊。</p>
      </div>

      <div v-else-if="info?.status === 'manual_banned'" class="rounded-xl bg-red-50 border border-red-100 p-4 text-sm text-red-700">
        管理员已封禁该成员，本次验证已结束。
      </div>

      <div v-else-if="info?.status !== 'pending' || expiredByCountdown" class="rounded-xl bg-amber-50 border border-amber-100 p-4 text-sm text-amber-800">
        该验证已超时或已结束，请重新加入群组获取新的验证链接。
      </div>

      <div v-else class="space-y-5">
        <div v-if="remainingSeconds > 0" class="text-xs text-gray-500">
          剩余有效时间：<span class="font-medium text-gray-900">{{ remainingSeconds }} 秒</span>
        </div>

        <div v-if="info.requireInitData && !initData" class="rounded-xl bg-amber-50 border border-amber-100 p-4 text-sm text-amber-800">
          请从 Telegram Bot 私聊按钮内打开此验证页。
        </div>

        <template v-else>
          <div v-if="info.turnstileSiteKey" class="space-y-2">
            <TurnstileWidget
              ref="turnstileWidgetRef"
              :siteKey="info.turnstileSiteKey"
              action="telegram_group_verify"
              @ready="handleTurnstileReady"
              @resolved="handleTurnstileResolved"
              @error="handleTurnstileError"
            />
            <p v-if="turnstileError" class="text-xs text-ember">{{ turnstileError }}</p>
            <p v-else-if="!turnstileReady" class="text-xs text-gray-500">验证组件加载中...</p>
          </div>
          <div v-else class="rounded-xl bg-red-50 border border-red-100 p-4 text-sm text-red-700">
            站点尚未配置 Turnstile Site Key，请联系群管理员放行。
          </div>

          <button
            type="button"
            class="btn-ember h-[42px] w-full cursor-pointer rounded-xl text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99] disabled:cursor-not-allowed disabled:opacity-60"
            :disabled="!canSubmit || submitting"
            @click="handleSubmit"
          >
            {{ submitting ? '验证中...' : '确认通过验证' }}
          </button>
        </template>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus'
import BrandMark from '@/components/common/BrandMark.vue'
import TurnstileWidget from '@/components/TurnstileWidget.vue'
import { getPublicGroupVerification, submitPublicGroupVerification } from '@/api/admin'
import type { PublicGroupVerificationInfo } from '@/types/api'
import { getTelegramWebAppInitData } from '@/utils/telegram-webapp'

const route = useRoute()
const loading = ref(true)
const loadError = ref('')
const info = ref<PublicGroupVerificationInfo | null>(null)
const submitted = ref(false)
const submitting = ref(false)

const turnstileToken = ref('')
const turnstileReady = ref(false)
const turnstileError = ref('')
const turnstileWidgetRef = ref<{ reset: () => void } | null>(null)
const initData = ref('')
const remainingSeconds = ref(0)
const expiredByCountdown = ref(false)

let countdownTimer: ReturnType<typeof setInterval> | null = null

const stopCountdown = () => {
  if (countdownTimer) {
    clearInterval(countdownTimer)
    countdownTimer = null
  }
}

const token = computed(() => String(route.query.token ?? '').trim())

const statusTag = computed(() => {
  if (submitted.value || info.value?.status === 'passed' || info.value?.status === 'manual_passed') {
    return { type: 'success' as const, label: '已通过' }
  }
  if (info.value?.status === 'pending' && !expiredByCountdown.value) {
    return { type: 'warning' as const, label: '待验证' }
  }
  if (info.value) {
    return { type: 'info' as const, label: '已失效' }
  }
  return null
})

const canSubmit = computed(() => {
  if (!info.value || info.value.status !== 'pending' || expiredByCountdown.value || !info.value.turnstileSiteKey) {
    return false
  }
  if (info.value.requireInitData && !initData.value) {
    return false
  }
  return Boolean(turnstileToken.value)
})

const updateCountdown = () => {
  if (!info.value?.expiresAt || info.value.status !== 'pending' || submitted.value) {
    remainingSeconds.value = 0
    stopCountdown()
    return
  }
  const diff = Math.floor((new Date(info.value.expiresAt).getTime() - Date.now()) / 1000)
  if (diff <= 0) {
    remainingSeconds.value = 0
    expiredByCountdown.value = true
    stopCountdown()
    return
  }
  remainingSeconds.value = diff
}

const handleTurnstileReady = () => {
  turnstileReady.value = true
  turnstileError.value = ''
}

const handleTurnstileResolved = (resolvedToken: string) => {
  turnstileToken.value = resolvedToken
  turnstileError.value = ''
}

const handleTurnstileError = (message: string) => {
  turnstileToken.value = ''
  turnstileReady.value = false
  turnstileError.value = message
}

const fetchInfo = async () => {
  if (!token.value) {
    loadError.value = '缺少验证参数，请从群聊验证按钮重新进入。'
    loading.value = false
    return
  }
  loading.value = true
  loadError.value = ''
  try {
    const res = await getPublicGroupVerification(token.value)
    info.value = res.data
    expiredByCountdown.value = false
    stopCountdown()
    updateCountdown()
    if (info.value?.status === 'pending' && !expiredByCountdown.value) {
      countdownTimer = setInterval(updateCountdown, 1000)
    }
  } catch (err: any) {
    loadError.value = err?.response?.data?.error || err?.message || '验证链接无效或已过期'
  } finally {
    loading.value = false
  }
}

const handleSubmit = async () => {
  if (!canSubmit.value || submitting.value) {
    return
  }
  submitting.value = true
  try {
    await submitPublicGroupVerification(token.value, {
      turnstileToken: turnstileToken.value,
      ...(initData.value ? { initData: initData.value } : {})
    })
    submitted.value = true
    stopCountdown()
    ElMessage.success('验证通过，已解除群内禁言')
  } catch (err: any) {
    // 管理员可能在网页打开后处理了验证单，按最新状态决定是否还能提交。
    if (err?.response?.status === 409) {
      turnstileToken.value = ''
      await fetchInfo()
      return
    }
    const msg = err?.response?.data?.error || err?.message || '验证失败，请重试'
    ElMessage.error(msg)
    turnstileToken.value = ''
    turnstileWidgetRef.value?.reset()
  } finally {
    submitting.value = false
  }
}

onMounted(() => {
  initData.value = getTelegramWebAppInitData()
  void fetchInfo()
})

onBeforeUnmount(() => {
  stopCountdown()
})
</script>
