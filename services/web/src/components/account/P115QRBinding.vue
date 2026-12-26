<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { startP115QR, stepP115QR } from '@/api/p115Binding'
import type { P115QRInput, P115QRResult } from '@/types/api'
import { useAuthStore } from '@/store/auth'

const props = defineProps<{ admin?: boolean; input: P115QRInput; device?: string; disabled?: boolean }>()
const emit = defineEmits<{ completed: [accountId: string] }>()
const auth = useAuthStore()
const device = ref(props.device === 'android' ? 'android' : 'web')
const session = ref<P115QRResult>()
const image = ref('')
const message = ref('')
const seconds = ref(0)
const starting = ref(false)
const confirming = ref(false)
let generation = 0
let polling = false
let timer: ReturnType<typeof setInterval> | undefined
let nextPoll = 0
const status = computed(() => session.value?.status)
const locked = computed(() => confirming.value || status.value === 'committing')
const labels = {
  waiting: '请使用 115 App 扫码', scanned: '已扫码，请在 115 App 确认',
  verifying: '正在验证账号', committing: '正在保存绑定', confirm_change: '请确认更换账号',
  expired: '二维码已过期', cancelled: '已取消扫码', failed: '验证未完成，请重新扫码', completed: '已完成绑定',
}

function clear() {
  generation++
  if (timer !== undefined) clearInterval(timer)
  timer = undefined
  session.value = undefined
  image.value = message.value = ''
  starting.value = confirming.value = polling = false
}

/** 先废弃当前页面的异步结果。已提交的操作需以重新读取的账号摘要为准。 */
function cancel(notify = true) {
  const active = session.value
  clear()
  if (notify && active && active.status !== 'committing') {
    void stepP115QR(!!props.admin, active.sessionId, 'cancel').catch(() => {})
  }
}

function accept(result: P115QRResult) {
  if (result.status === 'completed' && result.accountId) {
    clear()
    emit('completed', result.accountId)
    return
  }
  if (['cancelled', 'expired', 'failed'].includes(result.status)) {
    clear()
    message.value = labels[result.status]
    return
  }
  session.value = result
  message.value = ''
  if (result.status !== 'waiting') image.value = ''
}

function fail(error: unknown) {
  const response = (error as { response?: { status?: number; data?: { error?: string } } })?.response
  const reason = response?.data?.error
  if (!response || response.status === 429 || response.status === 502) {
    if (session.value && !confirming.value) {
      message.value = '查询暂时中断，正在重试'
      nextPoll = Date.now() + 4000
      return
    }
  }
  clear()
  message.value = reason || '暂时无法扫码，请重试或使用手动绑定'
}

async function advance(action: 'poll' | 'confirm') {
  const current = generation
  const active = session.value
  if (!active || polling || confirming.value || props.disabled) return
  polling = true
  confirming.value = action === 'confirm'
  try {
    const result = await stepP115QR(!!props.admin, active.sessionId, action)
    if (current === generation) accept(result)
  } catch (error) {
    if (current === generation) fail(error)
  } finally {
    if (current === generation) {
      polling = confirming.value = false
      nextPoll = Math.max(nextPoll, Date.now() + 1500)
    }
  }
}

function tick() {
  if (!session.value || document.hidden) return
  seconds.value = Math.ceil((Date.parse(session.value.expiresAt) - Date.now()) / 1000)
  if (seconds.value <= 0 && !locked.value) {
    cancel()
    message.value = labels.expired
    return
  }
  if (status.value !== 'confirm_change' && Date.now() >= nextPoll) void advance('poll')
}

async function start() {
  if (props.disabled || starting.value || locked.value) return
  cancel()
  const current = generation
  const token = auth.token
  starting.value = true
  try {
    const result = await startP115QR(!!props.admin, props.input, device.value)
    if (current !== generation) {
      if (token === auth.token) void stepP115QR(!!props.admin, result.sessionId, 'cancel').catch(() => {})
      return
    }
    if (!result.png || !result.sessionId || !Number.isFinite(Date.parse(result.expiresAt))) {
      throw new Error('invalid_qr')
    }
    image.value = 'data:image/png;base64,' + result.png
    accept(result)
    nextPoll = Date.now() + 1500
    timer = setInterval(tick, 500)
    tick()
  } catch (error) {
    if (current === generation) fail(error)
  } finally {
    if (current === generation) starting.value = false
  }
}

function resume() {
  if (!document.hidden) {
    nextPoll = 0
    tick()
  }
}

watch(() => JSON.stringify(props.input), () => cancel())
watch(() => auth.token, () => cancel(false))
onMounted(() => document.addEventListener('visibilitychange', resume))
onBeforeUnmount(() => {
  document.removeEventListener('visibilitychange', resume)
  cancel()
})
</script>

<template>
  <div class="space-y-3 rounded-2xl border border-gray-100 bg-white p-4 text-sm text-gray-700">
    <label class="flex items-center justify-between gap-3">
      登录设备
      <select v-model="device" class="form-select rounded-xl border border-gray-200 bg-white px-3 py-2"
        :disabled="disabled || starting || locked" @change="cancel()">
        <option value="web">Web</option>
        <option value="android">Android</option>
      </select>
    </label>
    <p class="text-xs leading-5 text-gray-600">
      仅扫描本人发起的码。Ember 会加密保存登录凭证用于{{ input.role === 'source' ? '访问源目录和接收资源' : '播放和转存' }}，同类设备可能下线。
    </p>
    <div v-if="image" class="flex flex-col items-center gap-2">
      <img :src="image" alt="115 登录二维码" class="h-48 w-48 max-w-full rounded-lg bg-white object-contain p-2">
      <a class="text-ember" :href="image" download="115-login.png">保存二维码图片</a>
      <p class="text-xs text-gray-500">无法下载时可尝试长按保存，请勿转发</p>
    </div>
    <div v-if="status === 'confirm_change'" class="rounded-lg bg-amber-50 p-3 text-amber-900">
      从 {{ session?.previous }} 更换为 {{ session?.next }}，需重新核实目录。
    </div>
    <p v-if="message || status" aria-live="polite" class="text-center">
      {{ message || (status && labels[status]) }}
      <span v-if="session && seconds > 0" class="text-xs text-gray-500"> · {{ seconds }} 秒</span>
    </p>
    <div class="flex flex-wrap justify-center gap-2">
      <button v-if="session" type="button" data-test="cancel-qr" class="cursor-pointer rounded-lg border border-gray-200 bg-white px-4 py-2"
        :disabled="locked" @click="cancel()">取消</button>
      <button v-if="status === 'confirm_change'" type="button" data-test="confirm-qr" class="btn-ember rounded-xl px-4 py-2"
        :disabled="disabled || locked" @click="advance('confirm')">确认更换</button>
      <button v-else type="button" data-test="start-qr" class="btn-ember rounded-xl px-4 py-2 disabled:opacity-50"
        :disabled="disabled || locked || starting" @click="start">
        {{ starting ? '正在生成' : session ? '刷新二维码' : '生成二维码' }}
      </button>
    </div>
  </div>
</template>
