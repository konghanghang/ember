<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import type { Tone } from '@/components/ember/tokens'
import TurnstileWidget from '@/components/TurnstileWidget.vue'
import TelegramLoginWidget from '@/components/TelegramLoginWidget.vue'
import { useAuthStore } from '@/store/auth'
import { useUserStore } from '@/store/user'
import { resetAllStores } from '@/store/reset'
import { getTelegramWebAppInitData, isTelegramMiniApp } from '@/utils/telegram-webapp'
import type { TelegramLoginPayload } from '@/types/api'
import { User, Lock, ArrowLeft, RefreshRight } from '@element-plus/icons-vue'

const router = useRouter()
const route = useRoute()
const authStore = useAuthStore()
const userStore = useUserStore()
const form = ref({
  username: '',
  password: ''
})
const loading = ref(false)
const telegramLoading = ref(false)
const telegramWidgetError = ref('')
const inTelegramMiniApp = computed(() => isTelegramMiniApp())
const autoBindTelegramWebApp = ref(true)
const recoveryLoading = ref(false)
const redirectTarget = ref('/console/dashboard')
const turnstileToken = ref('')
const turnstileReady = ref(false)
const turnstileError = ref('')
const configLoading = ref(true)
const configError = ref<string | null>(null)
const turnstileWidgetRef = ref<{ reset: () => void } | null>(null)

const resolveSafeRedirect = (value: unknown) => {
  if (typeof value !== 'string' || !value.startsWith('/') || value.startsWith('//')) {
    return '/console/dashboard'
  }

  const resolved = router.resolve(value)
  if (resolved.matched.length === 0 || resolved.name === 'not-found') {
    return '/console/dashboard'
  }

  return value
}

const updateRedirectTarget = () => {
  redirectTarget.value = resolveSafeRedirect(route.query.redirect)
}

const isTurnstileEnabled = computed(() => {
  const config = authStore.protectionConfig
  return Boolean(config?.turnstileLoginEnabled && config.turnstileSiteKey?.trim())
})

const turnstileSiteKey = computed(() => authStore.protectionConfig?.turnstileSiteKey?.trim() ?? '')

const isTelegramLoginEnabled = computed(() => {
  if (inTelegramMiniApp.value) {
    return false
  }
  const config = authStore.protectionConfig
  return Boolean(config?.telegramLoginEnabled && config.telegramBotUsername?.trim())
})

const telegramBotUsername = computed(() => authStore.protectionConfig?.telegramBotUsername?.trim() ?? '')

const turnstileHint = computed(() => {
  if (!isTurnstileEnabled.value) {
    return ''
  }
  if (turnstileError.value) {
    return turnstileError.value
  }
  if (!turnstileReady.value) {
    return 'Turnstile 验证组件加载中...'
  }
  if (!turnstileToken.value) {
    return '请完成 Turnstile 验证后再登录'
  }
  return '验证通过，可继续登录'
})

const turnstileHintClass = computed(() => (turnstileError.value ? 'text-ember' : 'text-text-secondary'))
const loginBlockedReason = computed(() => {
  if (configLoading.value) {
    return '登录保护配置加载中，请稍后再试'
  }
  if (configError.value) {
    return configError.value
  }
  return ''
})
const isSessionRecovery = computed(() => authStore.isAuthenticated && route.query.recovery === 'profile')
const recoveryTone: Tone = 'warning'

/**
 * 判断恢复重试是否收到认证失效。
 *
 * request.ts 的 401 回调在生产环境会先清理身份并跳登录页；这里保留同样的分支，
 * 让组件测试和 fake API 路径也能稳定退出恢复态。
 */
function isUnauthorizedError(error: unknown) {
  return typeof error === 'object'
    && error !== null
    && 'response' in error
    && (error as { response?: { status?: number } }).response?.status === 401
}

const resetTurnstileState = () => {
  turnstileToken.value = ''
  turnstileReady.value = false
  turnstileError.value = ''
}

const handleTurnstileReady = () => {
  turnstileReady.value = true
  turnstileError.value = ''
}

const handleTurnstileResolved = (token: string) => {
  turnstileToken.value = token
  turnstileError.value = ''
}

const handleTurnstileError = (message: string) => {
  turnstileError.value = message
  turnstileToken.value = ''
  turnstileReady.value = false
}

const loadProtectionConfig = async () => {
  configLoading.value = true
  configError.value = null
  try {
    const config = await authStore.loadProtectionConfig()
    if (config.turnstileLoginEnabled && !config.turnstileSiteKey?.trim()) {
      configError.value = '登录保护未完成配置，暂时关闭验证'
    }
  } catch {
    configError.value = '登录保护配置加载失败，刷新页面重试'
  } finally {
    configLoading.value = false
  }
}

/**
 * 重试恢复当前 token 对应的 profile。
 *
 * 该路径只用于守卫已确认 token 存在但 /profile 暂时失败的会话；成功后回到原目标路由，
 * 401 则清理本地身份并留在普通登录页，网络/5xx 继续停在恢复态等待下一次重试。
 */
const handleRecoveryRetry = async () => {
  if (recoveryLoading.value) {
    return
  }

  recoveryLoading.value = true
  try {
    await userStore.fetchProfile()
    await router.replace(redirectTarget.value)
  } catch (error) {
    if (isUnauthorizedError(error)) {
      resetAllStores()
      await router.replace({ name: 'login', query: { redirect: redirectTarget.value } })
      return
    }
  } finally {
    recoveryLoading.value = false
  }
}

updateRedirectTarget()

onMounted(() => {
  void loadProtectionConfig()
})

watch(() => route.query.redirect, updateRedirectTarget)
watch(turnstileSiteKey, (current, previous) => {
  if (current !== previous) {
    resetTurnstileState()
    turnstileWidgetRef.value?.reset()
  }
})
watch(isTurnstileEnabled, (enabled) => {
  if (!enabled) {
    resetTurnstileState()
    turnstileWidgetRef.value?.reset()
  }
})

const handleLogin = async () => {
  if (!form.value.username || !form.value.password) {
    ElMessage.warning('请输入用户名和密码')
    return
  }

  if (loginBlockedReason.value) {
    ElMessage.warning(loginBlockedReason.value)
    return
  }

  if (isTurnstileEnabled.value && !turnstileToken.value) {
    ElMessage.warning('请完成 Turnstile 验证')
    return
  }

  loading.value = true
  try {
    const payload = {
      ...form.value,
      ...(turnstileToken.value ? { turnstileToken: turnstileToken.value } : {})
    }
    const result = await authStore.login(payload)
    const miniAppInitData = inTelegramMiniApp.value && autoBindTelegramWebApp.value
      ? getTelegramWebAppInitData()
      : ''
    if (miniAppInitData) {
      try {
        await authStore.bindTelegramByWebApp(miniAppInitData)
        ElMessage.success('登录成功，已自动绑定当前 Telegram')
      } catch {
        ElMessage.warning('登录成功，但自动绑定 Telegram 失败，可在账号中心重试')
      }
    } else {
      ElMessage.success('登录成功')
    }
    if (result.user.passwordResetRequired) {
      ElMessage.warning('当前账号必须先修改密码')
      await router.replace({ name: 'console-account' })
      return
    }
    await router.replace(redirectTarget.value)
  } catch {
    if (isTurnstileEnabled.value) {
      resetTurnstileState()
      turnstileWidgetRef.value?.reset()
    }
    // 错误提示由全局请求拦截器统一处理，避免重复弹窗
  } finally {
    loading.value = false
  }
}

const handleTelegramWidgetError = (message: string) => {
  telegramWidgetError.value = message
}

const handleTelegramAuth = async (payload: TelegramLoginPayload) => {
  if (loading.value || telegramLoading.value) {
    return
  }

  telegramLoading.value = true
  telegramWidgetError.value = ''
  try {
    const result = await authStore.loginWithTelegram(payload)
    ElMessage.success('登录成功')
    if (result.user.passwordResetRequired) {
      ElMessage.warning('当前账号必须先修改密码')
      await router.replace({ name: 'console-account' })
      return
    }
    await router.replace(redirectTarget.value)
  } catch {
    // 错误提示由全局请求拦截器统一处理，避免重复弹窗
  } finally {
    telegramLoading.value = false
  }
}
</script>

<template>
  <div class="min-h-screen bg-cinema-bg flex items-center justify-center p-4 relative overflow-hidden">
    <div class="absolute -top-[30%] -right-[10%] w-[70%] h-[70%] bg-ember/5 opacity-60 blur-[100px] rounded-full pointer-events-none"></div>
    <div class="absolute bottom-[10%] -left-[10%] w-[40%] h-[40%] bg-gray-50 opacity-60 blur-[80px] rounded-full pointer-events-none"></div>

    <div class="w-full max-w-md relative z-10 animate-fade-in">

      <router-link to="/" class="inline-flex items-center text-text-secondary hover:text-ember mb-8 transition-colors text-sm group cursor-pointer">
        <el-icon class="mr-1 transition-transform group-hover:-translate-x-1"><ArrowLeft /></el-icon>
        返回首页
      </router-link>

      <div class="panel-clean rounded-2xl p-8 md:p-10">

        <div class="text-center mb-10">
          <div class="inline-flex items-center justify-center w-12 h-12 rounded-xl bg-ember/10 text-ember mb-4">
            <el-icon class="text-2xl"><User /></el-icon>
          </div>
          <h1 class="text-2xl font-bold text-text-primary tracking-tight">欢迎回来</h1>
        </div>

        <EmberEmptyStateCard
          v-if="isSessionRecovery"
          class="mb-6"
          title="会话暂时无法恢复"
          :icon="RefreshRight"
          :tone="recoveryTone"
          compact
          role="status"
          aria-live="polite"
        >
          <template #actions>
            <el-button
              type="warning"
              plain
              :loading="recoveryLoading"
              class="!rounded-xl !font-semibold"
              @click="handleRecoveryRetry"
            >
              <el-icon class="mr-1"><RefreshRight /></el-icon>
              重试
            </el-button>
          </template>
        </EmberEmptyStateCard>

        <el-form :model="form" @submit.prevent="handleLogin" size="large" class="space-y-6">
          <div
            v-if="inTelegramMiniApp && (authStore.telegramWebAppUnbound || authStore.telegramWebAppAuthError)"
            class="rounded-xl border border-amber-200 bg-amber-50/80 px-3.5 py-2.5 text-xs text-amber-900"
            data-testid="telegram-mini-app-notice"
          >
            {{ authStore.telegramWebAppAuthError || '当前 Telegram 账号尚未绑定 Ember 账号，请登录或注册。' }}
          </div>

          <div class="space-y-4">
            <div class="space-y-1">
              <label for="login-username" class="text-xs font-semibold text-text-secondary uppercase tracking-wider ml-1">用户名</label>
              <el-input
                id="login-username"
                v-model="form.username"
                placeholder="请输入用户名"
                class="input-ember"
                :prefix-icon="User"
              />
            </div>

            <div class="space-y-1">
              <label for="login-password" class="text-xs font-semibold text-text-secondary uppercase tracking-wider ml-1">密码</label>
              <el-input
                id="login-password"
                v-model="form.password"
                type="password"
                placeholder="••••••••"
                class="input-ember"
                :prefix-icon="Lock"
                show-password
              />
            </div>
            <div v-if="inTelegramMiniApp && authStore.telegramWebAppUnbound" class="pt-1">
              <el-checkbox v-model="autoBindTelegramWebApp" data-testid="telegram-auto-bind-checkbox">
                登录后自动绑定当前 Telegram
              </el-checkbox>
            </div>
          </div>

          <div class="space-y-2">
            <div v-if="configLoading" class="text-center text-xs text-text-secondary">
              登录保护配置加载中...
            </div>
            <div v-else>
              <div v-if="configError" class="text-center text-xs font-medium text-ember">
                {{ configError }}
              </div>
              <div v-else-if="isTurnstileEnabled" class="space-y-2">
                <div class="turnstile-shell">
                  <TurnstileWidget
                    v-if="turnstileSiteKey"
                    ref="turnstileWidgetRef"
                    :siteKey="turnstileSiteKey"
                    size="flexible"
                    @ready="handleTurnstileReady"
                    @resolved="handleTurnstileResolved"
                    @error="handleTurnstileError"
                  />
                </div>
                <p class="text-xs" :class="turnstileHintClass">{{ turnstileHint }}</p>
              </div>
            </div>
          </div>

          <el-button
            native-type="submit"
            :loading="loading"
            :disabled="Boolean(loginBlockedReason)"
            class="btn-ember w-full !h-12 !text-base !rounded-xl !font-semibold mt-2 shadow-lg"
          >
            登 录
          </el-button>
        </el-form>

        <div
          v-if="!configLoading && !configError && isTelegramLoginEnabled"
          class="mt-6 space-y-3"
          data-testid="telegram-login-section"
        >
          <div class="relative flex items-center">
            <div class="flex-grow border-t border-gray-100"></div>
            <span class="mx-3 text-xs text-text-secondary">或使用快捷登录</span>
            <div class="flex-grow border-t border-gray-100"></div>
          </div>

          <TelegramLoginWidget
            :bot-username="telegramBotUsername"
            @auth="handleTelegramAuth"
            @error="handleTelegramWidgetError"
          />

          <p v-if="telegramLoading" class="text-center text-xs text-text-secondary">
            正在验证 Telegram 授权...
          </p>
          <p v-else-if="telegramWidgetError" class="text-center text-xs text-text-secondary">
            {{ telegramWidgetError }}
          </p>
        </div>

        <div class="mt-8 pt-6 border-t border-gray-100">
          <div class="flex items-center justify-center gap-6 text-sm">
            <router-link to="/forgot-password" class="text-text-secondary hover:text-ember transition-colors font-medium cursor-pointer">
              忘记密码？
            </router-link>
            <span class="text-gray-200">|</span>
            <router-link to="/register" class="text-text-secondary hover:text-ember transition-colors font-medium cursor-pointer">
              注册新账号
            </router-link>
          </div>
        </div>

      </div>

      <p class="text-center text-text-muted text-xs mt-8">
        &copy; 2026 Ember Project
      </p>

    </div>
  </div>
</template>

<style scoped>
.turnstile-shell {
  width: 100%;
  min-height: 76px;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 0.75rem;
  border-radius: 0.75rem;
  background-color: #faf7f5;
  box-shadow: 0 0 0 1px #e8e0db inset;
}
</style>
