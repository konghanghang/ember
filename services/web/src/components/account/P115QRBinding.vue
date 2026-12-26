<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Monitor } from '@element-plus/icons-vue'
import { getP115QRDevices, startP115QR, stepP115QR } from '@/api/p115Binding'
import type { P115QRDevices, P115QRInput, P115QRResult } from '@/types/api'
import { useAuthStore } from '@/store/auth'

const props = defineProps<{ admin?: boolean; input: P115QRInput; device?: string; disabled?: boolean }>()
const emit = defineEmits<{ completed: [accountId: string] }>()
const auth = useAuthStore()
const catalog = ref<P115QRDevices>()
const loadingDevices = ref(false)
const device = ref('')
let catalogRequest = 0
const deviceReady = computed(() => catalog.value?.data.some(item => item.value === device.value) === true)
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

/** 更新优先回选已支持的设备，旧类型不可用时由用户明确选择。 */
function selectOriginalDevice() {
  const list = catalog.value
  const preferred = props.device || list?.defaultDevice
  device.value = list?.data.find(item => item.value === preferred)?.value ?? ''
}

/** 身份变化时重新加载，忽略旧请求和已卸载组件的响应。 */
async function loadDevices() {
  const current = ++catalogRequest
  catalog.value = undefined
  device.value = ''
  loadingDevices.value = !!auth.token
  if (!auth.token) return
  try {
    const list = await getP115QRDevices(!!props.admin)
    if (current !== catalogRequest || !list.data?.length) return
    catalog.value = list
    selectOriginalDevice()
  } catch {
    // 设备目录不可用时不猜测旧设备，保留手动绑定和重试入口。
  } finally {
    if (current === catalogRequest) loadingDevices.value = false
  }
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
function abandon(notify = true) {
  const active = session.value
  clear()
  if (notify && active && active.status !== 'committing') {
    void stepP115QR(!!props.admin, active.sessionId, 'cancel').catch(() => {})
  }
}

// 取消可能与服务端的最终提交交错，以返回的状态为准。
async function cancel() {
  const active = session.value
  if (!active || locked.value) return
  const current = ++generation
  polling = false
  confirming.value = true
  try {
    const result = await stepP115QR(!!props.admin, active.sessionId, 'cancel')
    if (current === generation) accept(result)
  } catch {
    if (current === generation) {
      clear()
      message.value = '取消结果未确认，请刷新账号查看绑定状态'
    }
  } finally {
    if (current === generation) confirming.value = false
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
    if (session.value) {
      // 确认请求超时后只轮询原会话，不能自动重新发起换号。
      if (confirming.value) session.value.status = 'committing'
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
  if (seconds.value <= 0 && !confirming.value && !polling) {
    const pending = locked.value || status.value === 'verifying'
    abandon(!pending)
    message.value = pending ? '绑定结果未确认，请刷新账号查看' : labels.expired
    return
  }
  if (status.value !== 'confirm_change' && Date.now() >= nextPoll) void advance('poll')
}

/** 仅使用当前登录身份可选的设备，刷新失败时保留仍在提交的绑定。 */
async function start() {
  if (!deviceReady.value || props.disabled || starting.value || locked.value) return
  const previous = session.value
  const previousImage = image.value
  // 刷新由服务端原子替换会话，不与取消请求争用旧状态。
  clear()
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
    if (current !== generation) return
    const code = (error as { response?: { status?: number } })?.response?.status
    if (previous && code === 429) {
      // 上游可能正在提交旧绑定，刷新被拒时继续核对原会话。
      session.value = previous
      image.value = previousImage
      message.value = '正在核对原扫码状态'
      nextPoll = Date.now() + 1000
      timer = setInterval(tick, 500)
      tick()
    } else {
      fail(error)
      if (previous) message.value = '刷新二维码失败，请先刷新账号核对绑定状态'
    }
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

watch(() => JSON.stringify(props.input), () => abandon())
watch(() => props.device, selectOriginalDevice)
watch(device, () => abandon())
watch([() => auth.token, () => props.admin], () => {
  abandon(false)
  void loadDevices()
}, { immediate: true })
onMounted(() => document.addEventListener('visibilitychange', resume))
onBeforeUnmount(() => {
  catalogRequest++
  document.removeEventListener('visibilitychange', resume)
  abandon()
})
</script>

<template>
  <div class="space-y-3 rounded-2xl border border-gray-100 bg-white p-4 text-sm text-gray-700">
    <div class="flex items-center gap-3">
      <span class="shrink-0 font-medium text-gray-700">登录设备</span>
      <el-select v-model="device" class="form-select min-w-0 flex-1" aria-label="登录设备"
        :loading="loadingDevices" :disabled="!catalog || starting || locked || disabled"
        :placeholder="loadingDevices ? '加载中' : catalog ? '请选择登录设备' : '暂无可用设备'">
        <template #prefix><Monitor aria-hidden="true" class="h-4 w-4 text-gray-400" /></template>
        <el-option v-for="item in catalog?.data" :key="item.value" :label="item.label" :value="item.value" />
      </el-select>
    </div>
    <p v-if="auth.token && !loadingDevices && !catalog" role="status" class="text-xs leading-5 text-amber-700">
      暂时无法获取设备，可使用手动绑定。
      <button type="button" data-test="retry-devices" class="cursor-pointer font-medium text-ember" @click="loadDevices">重试</button>
    </p>
    <p v-else-if="catalog && props.device && !deviceReady" role="status" class="text-xs text-amber-700">
      原登录设备暂不支持扫码，请重新选择。
    </p>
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
        :disabled="!deviceReady || disabled || locked || starting" @click="start">
        {{ starting ? '正在生成' : session ? '刷新二维码' : '生成二维码' }}
      </button>
    </div>
  </div>
</template>
