<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  createSeatInvite, joinSeat, leaveSeat, removePassenger, revokeSeatInvite, setSeatSharing,
} from '@/api/p115Seats'
import type { P115Passenger, P115Seat, P115SeatHost, CreatedP115SeatInvite } from '@/types/api'
import { useAuthStore } from '@/store/auth'
import { copyToClipboard } from '@/utils/clipboard'
import { formatDateTimeInTimezone } from '@/utils/date'

const props = defineProps<{
  host: P115SeatHost
  seat: P115Seat
  defaultSource: string
  disabled: boolean
  failed: boolean
}>()
const emit = defineEmits<{ refresh: [] }>()
const code = ref('')
const issued = ref<CreatedP115SeatInvite | null>(null)
const auth = useAuthStore()
let disposed = false
onBeforeUnmount(() => { disposed = true })
watch([() => auth.token, () => auth.currentUserId], () => {
  issued.value = null
  code.value = ''
}, { flush: 'sync' })
const pending = ref(false)
const busy = computed(() => props.disabled || pending.value)
const invitePage = ref(1)
const pageSize = 10
const pageCount = computed(() => Math.max(1, Math.ceil(props.host.invites.length / pageSize)))
const visibleInvites = computed(() => props.host.invites.slice((invitePage.value - 1) * pageSize, invitePage.value * pageSize))
const canInvite = computed(() => props.host.hostEnabled && props.host.sharingEnabled && props.host.serviceable && props.host.availableSeats > 0)

// 邀请明文仅在本页本次生成后可见，已核销或撤销时立即清除。
watch(() => props.host, (host) => {
  invitePage.value = Math.min(invitePage.value, pageCount.value)
  if (!host.invites?.some(item => item.id === issued.value?.id)) issued.value = null
})

async function perform(action: () => Promise<unknown>, message: string, confirmation?: string) {
  if (busy.value) return
  const token = auth.token
  const userId = auth.currentUserId
  const valid = () => !disposed && token === auth.token && userId === auth.currentUserId
  pending.value = true
  try {
    if (confirmation) {
      await ElMessageBox.confirm(confirmation, message, {
        type: 'warning', confirmButtonText: '确认', cancelButtonText: '取消',
      })
    }
    if (!valid() || props.disabled) return
    await action()
    if (!valid()) {
      issued.value = null
      return
    }
    code.value = ''
    ElMessage.success(message + '成功')
    emit('refresh')
  } catch (error) {
    if (valid() && (error as { response?: { status?: number } })?.response?.status === 409) emit('refresh')
  } finally {
    pending.value = false
  }
}

function toggleSharing() {
  const enabled = !props.host.sharingEnabled
  const version = props.host.sharingVersion
  if (enabled ? !props.host.hostEnabled || !props.host.canEnable : !version) return
  void perform(async () => {
    if (enabled) await setSeatSharing(true)
    else await setSeatSharing(false, version)
    issued.value = null
  }, enabled ? '开启共享' : '关闭共享', enabled
    ? '多人使用同一个 115 账号可能触发风控或违反平台条款，确认了解风险并开启共享？'
    : '将解散车队，所有乘客下车，未使用的邀请码也会失效。')
}

function join() {
  const inviteCode = code.value.trim()
  if (!inviteCode || !props.host.canJoin) return
  void perform(() => joinSeat(inviteCode), '加入车队')
}

function leave() {
  const id = props.seat.seatId
  if (id) void perform(() => leaveSeat(id), '退出车队', '退出后恢复套餐默认播放来源，再次上车需要新的邀请码。')
}

function revoke(id: string) {
  void perform(async () => {
    await revokeSeatInvite(id)
    if (issued.value?.id === id) issued.value = null
  }, '撤销邀请码', `撤销邀请 #${id.slice(-6)} 后，该邀请码立即失效。`)
}

function remove(passenger: P115Passenger) {
  void perform(() => removePassenger(passenger.seatId), '移除乘客', `确定移除 ${passenger.username}（车位 #${passenger.seatId.slice(-6)}）？再次上车需要新的邀请码。`)
}

function issue() {
  if (!canInvite.value) return
  void perform(async () => {
    issued.value = await createSeatInvite()
    invitePage.value = 1
  }, '生成邀请码')
}

async function copy() {
  if (!issued.value) return
  if (await copyToClipboard(issued.value.inviteCode)) ElMessage.success('邀请码已复制')
  else ElMessage.warning('请手动复制邀请码')
}
</script>

<template>
  <div v-if="issued" class="space-y-2 rounded-xl bg-amber-50 p-4 text-sm text-amber-900">
    <p>本次邀请 #{{ issued.id.slice(-6) }} · 仅显示一次，{{ formatDateTimeInTimezone(issued.expiresAt, issued.businessTimezone) }} 到期</p>
    <div class="flex flex-wrap items-center gap-3">
      <code class="select-all break-all font-semibold">{{ issued.inviteCode }}</code>
      <button type="button" class="cursor-pointer font-medium text-ember" @click="copy">复制</button>
      <button type="button" class="cursor-pointer" @click="issued = null">隐藏</button>
    </div>
  </div>
  <section v-if="!failed" class="space-y-4 rounded-2xl border border-gray-100 bg-white p-5 shadow-sm sm:p-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-lg font-semibold text-gray-900">{{ seat.isPassenger || host.sharingEnabled ? '我的车队' : '私家车位' }}</h2>
      <button type="button" class="cursor-pointer text-sm font-medium text-ember" :disabled="busy" @click="emit('refresh')">刷新车队</button>
    </div>

    <template v-if="seat.isPassenger">
      <dl class="grid grid-cols-2 gap-4 text-sm md:grid-cols-5">
        <div><dt class="seat-label">车主</dt><dd>{{ seat.hostName }}</dd></div>
        <div><dt class="seat-label">车位编号</dt><dd class="font-mono">#{{ seat.seatNumber }}</dd></div>
        <div><dt class="seat-label">乘客人数</dt><dd>{{ seat.passengerCount }} 人</dd></div>
        <div><dt class="seat-label">上车时间</dt><dd>{{ seat.joinedAt ? formatDateTimeInTimezone(seat.joinedAt, seat.businessTimezone) : '—' }}</dd></div>
        <div><dt class="seat-label">当前来源</dt><dd :class="seat.serviceable ? 'text-emerald-700' : 'text-amber-700'">
          {{ seat.serviceable ? '车主 115 · 专属 1 路' : seat.unavailableReason || '共享暂停' }}
        </dd></div>
      </dl>
      <p class="text-xs text-gray-500">套餐默认来源 · {{ defaultSource }}。车主可以看到转存文件名和设备数量。</p>
      <button class="seat-danger" type="button" :disabled="busy"
        @click="leave">退出车队</button>
    </template>

    <template v-else-if="host.sharingEnabled">
      <dl class="grid grid-cols-2 gap-4 text-sm tabular-nums sm:grid-cols-3 xl:grid-cols-6">
        <div><dt class="seat-label">账号路数</dt><dd>{{ host.maxConcurrentStreams || '—' }}</dd></div>
        <div><dt class="seat-label">最大车位</dt><dd>{{ host.capacity }}</dd></div>
        <div><dt class="seat-label">已上车</dt><dd>{{ host.passengerCount }}</dd></div>
        <div><dt class="seat-label">剩余车位</dt><dd>{{ host.availableSeats }}</dd></div>
        <div><dt class="seat-label">本人上限</dt><dd>{{ host.ownerStreamLimit }} 路</dd></div>
        <div><dt class="seat-label">总占用</dt><dd>{{ host.occupiedStreams ?? '—' }}</dd></div>
      </dl>
      <p v-if="!host.serviceable" class="rounded-xl bg-amber-50 px-4 py-3 text-sm text-amber-800">
        {{ host.unavailableReason || '共享暂停，车队已保留' }}
      </p>
      <ul v-if="host.passengers?.length" class="divide-y divide-gray-100 border-y border-gray-100">
        <li v-for="member in host.passengers" :key="member.seatId" class="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 text-sm">
          <div class="mr-auto">
            <p class="font-medium text-gray-900">{{ member.username }} <span class="font-mono text-xs text-gray-500">#{{ member.seatId.slice(-6) }}</span></p>
            <p class="text-xs text-gray-500">{{ formatDateTimeInTimezone(member.joinedAt, host.businessTimezone) }} 上车</p>
          </div>
          <span :class="member.serviceable ? 'text-emerald-700' : 'text-amber-700'">
            {{ member.serviceable ? '正常' : member.unavailableReason || '已暂停' }}
          </span>
          <button type="button" class="seat-danger" :aria-label="'移除 ' + member.username + ' 车位 ' + member.seatId.slice(-6)" :disabled="busy" @click="remove(member)">移除</button>
        </li>
      </ul>
      <div v-for="invite in visibleInvites" :key="invite.id" :class="{ 'text-ember font-medium': invite.id === issued?.id }" class="flex flex-wrap items-center justify-between gap-2 text-sm text-gray-600">
        <span>{{ invite.id === issued?.id ? '本次邀请' : '邀请' }} #{{ invite.id.slice(-6) }} · {{ formatDateTimeInTimezone(invite.expiresAt, host.businessTimezone) }} 到期</span>
        <button type="button" class="seat-danger" :disabled="busy" :aria-label="'撤销邀请 ' + invite.id.slice(-6)"
          @click="revoke(invite.id)">撤销</button>
      </div>
      <div v-if="pageCount > 1" class="flex items-center justify-end gap-3 text-sm">
        <span class="text-gray-500">共 {{ host.invites.length }} 张 · {{ invitePage }} / {{ pageCount }}</span>
        <button class="seat-secondary" type="button" :disabled="invitePage === 1" @click="invitePage--">上一页</button>
        <button class="seat-secondary" type="button" :disabled="invitePage === pageCount" @click="invitePage++">下一页</button>
      </div>
      <div class="flex flex-wrap items-center justify-between gap-3">
        <button type="button" class="btn-ember seat-primary" :disabled="busy || !canInvite" @click="issue">生成邀请码</button>
        <button type="button" class="seat-danger" :disabled="busy" @click="toggleSharing">关闭共享</button>
      </div>
      <p class="text-xs text-gray-500">乘客转存的文件会保存在你的 115 网盘，你可以看到文件名和设备数量。</p>
    </template>

    <template v-else>
      <div class="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
        <form class="flex min-w-0 flex-wrap items-center gap-2" @submit.prevent="join">
          <el-input v-model="code" class="input-ember !w-full sm:!w-64" placeholder="输入车位邀请码" aria-label="车位邀请码"
            autocomplete="off" :disabled="busy || !host.canJoin" />
          <button type="submit" class="btn-ember seat-primary" :disabled="busy || !host.canJoin || !code.trim()">加入车队</button>
        </form>
        <button v-if="host.hostEnabled" type="button" class="seat-secondary" :disabled="busy || !host.canEnable" @click="toggleSharing">开启共享</button>
      </div>
      <p class="text-xs text-gray-500">上车后仅使用车主的 115，车主可以看到转存文件名和设备数量。</p>
      <p v-if="host.hostEnabled && !host.canEnable" class="text-xs text-amber-700">{{ host.canJoin ? '开启共享需启用个人账号，并配置至少 2 路及容量上限。' : host.unavailableReason || '当前套餐暂不可用' }}</p>
    </template>
  </section>
</template>

<style scoped>
.seat-label { @apply mb-1 text-xs text-gray-500; }
.seat-primary { @apply cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold; }
.seat-secondary { @apply cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 hover:bg-gray-50; }
.seat-danger { @apply cursor-pointer rounded-lg px-3 py-2 text-sm font-medium text-red-600 hover:bg-red-50; }
button:disabled { @apply cursor-not-allowed opacity-50; }
</style>
