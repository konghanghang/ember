<template>
  <div ref="containerRef" class="telegram-login-widget"></div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { TelegramLoginPayload } from '@/types/api'

interface RawTelegramAuthUser {
  id: number
  first_name?: string
  last_name?: string
  username?: string
  photo_url?: string
  auth_date: number
  hash: string
}

const TELEGRAM_WIDGET_SCRIPT_URL = 'https://telegram.org/js/telegram-widget.js?22'

let callbackSeq = 0

const props = withDefaults(defineProps<{
  botUsername: string
  buttonSize?: 'large' | 'medium' | 'small'
  cornerRadius?: number
}>(), {
  buttonSize: 'large',
  cornerRadius: 12
})

const emit = defineEmits<{
  (event: 'auth', payload: TelegramLoginPayload): void
  (event: 'error', message: string): void
}>()

const containerRef = ref<HTMLElement | null>(null)
let activeCallbackName: string | null = null

const cleanupWidget = () => {
  if (activeCallbackName && typeof window !== 'undefined') {
    delete (window as unknown as Record<string, unknown>)[activeCallbackName]
    activeCallbackName = null
  }
  if (containerRef.value) {
    containerRef.value.innerHTML = ''
  }
}

/**
 * 挂载官方 Telegram Login Widget 脚本并通过 data-onauth 回调回传标准化后的授权数据。
 */
const mountWidget = () => {
  cleanupWidget()

  const normalizedBot = props.botUsername.trim().replace(/^@+/, '')
  if (!normalizedBot || !containerRef.value || typeof window === 'undefined') {
    return
  }

  callbackSeq += 1
  const callbackName = `__emberTelegramLoginCallback_${callbackSeq}`
  activeCallbackName = callbackName

  ;(window as unknown as Record<string, unknown>)[callbackName] = (user: RawTelegramAuthUser) => {
    if (!user || typeof user.id !== 'number' || typeof user.auth_date !== 'number' || !user.hash) {
      emit('error', 'Telegram 授权数据不完整，请重试')
      return
    }
    emit('auth', {
      id: user.id,
      ...(user.first_name ? { firstName: user.first_name } : {}),
      ...(user.last_name ? { lastName: user.last_name } : {}),
      ...(user.username ? { username: user.username } : {}),
      ...(user.photo_url ? { photoUrl: user.photo_url } : {}),
      authDate: user.auth_date,
      hash: user.hash
    })
  }

  const script = document.createElement('script')
  script.src = TELEGRAM_WIDGET_SCRIPT_URL
  script.async = true
  script.setAttribute('data-telegram-login', normalizedBot)
  script.setAttribute('data-size', props.buttonSize)
  script.setAttribute('data-radius', String(props.cornerRadius))
  script.setAttribute('data-onauth', `${callbackName}(user)`)
  script.addEventListener('error', () => {
    emit('error', 'Telegram 登录组件加载失败，请使用账号密码登录')
  }, { once: true })

  containerRef.value.appendChild(script)
}

onMounted(() => {
  mountWidget()
})

watch(() => props.botUsername, () => {
  mountWidget()
})

onBeforeUnmount(() => {
  cleanupWidget()
})
</script>

<style scoped>
.telegram-login-widget {
  display: flex;
  justify-content: center;
  align-items: center;
  min-height: 40px;
}

.telegram-login-widget :deep(iframe) {
  max-width: 100%;
}
</style>
