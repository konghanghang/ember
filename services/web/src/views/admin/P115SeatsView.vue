<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Search } from '@element-plus/icons-vue'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberSearchInput from '@/components/ember/filters/EmberSearchInput.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { closeSeatHost, endSeat, getSeatHosts } from '@/api/p115Seats'
import { useAuthStore } from '@/store/auth'
import type { AdminP115SeatHost, P115Passenger } from '@/types/api'
import { formatDateTimeInTimezone } from '@/utils/date'

const auth = useAuthStore()
const readable = computed(() => auth.can('p115Seat.read'))
const keyword = ref('')
const page = ref(1)
const pageSize = ref(20)
const rows = ref<AdminP115SeatHost[]>([])
const total = ref(0)
const loading = ref(false)
const writing = ref(false)
let revision = 0
onBeforeUnmount(() => { revision++ })

async function load() {
  if (!readable.value) return
  const requestId = ++revision
  loading.value = true
  try {
    const result = await getSeatHosts({ keyword: keyword.value.trim(), page: page.value, pageSize: pageSize.value })
    if (requestId !== revision) return
    rows.value = result.data
    total.value = result.total
  } catch {
    if (requestId !== revision) return
    rows.value = []
    total.value = 0
  } finally {
    if (requestId === revision) loading.value = false
  }
}

// 切换身份时丢弃旧响应，避免把管理员数据留在运营视图。
watch([readable, () => auth.isAdmin, () => auth.currentUserId, () => auth.token], () => {
  revision++
  rows.value = []
  total.value = 0
  loading.value = false
  keyword.value = ''
  search()
}, { immediate: true })

function search() {
  page.value = 1
  void load()
}

function canEnd(host: AdminP115SeatHost, passenger: P115Passenger) {
  return readable.value && auth.can('p115Seat.end') && passenger.canEnd && host.hostUserId !== auth.currentUserId
}

async function remove(host: AdminP115SeatHost, passenger: P115Passenger) {
  if (!canEnd(host, passenger) || writing.value) return
  const current = revision
  const token = auth.token
  writing.value = true
  try {
    const { value } = await ElMessageBox.prompt(`将 ${passenger.username}（车位 #${passenger.seatId.slice(-6)}）从 ${host.hostName} 的车队 #${host.hostUserId.slice(-6)} 移除`, '强制下车', {
      inputPlaceholder: auth.isAdmin ? '操作原因（选填）' : '请填写操作原因',
      inputPattern: auth.isAdmin ? undefined : /\S/,
      inputErrorMessage: '请填写操作原因',
      confirmButtonText: '强制下车', cancelButtonText: '取消', type: 'warning',
    })
    const reason = value?.trim() ?? ''
    if (token !== auth.token || current !== revision || !canEnd(host, passenger) || (!auth.isAdmin && !reason)) return
    await endSeat(passenger.seatId, reason)
    if (current !== revision) return
    ElMessage.success('乘客已下车')
    await load()
  } catch (error) {
    if (current === revision && (error as { response?: { status?: number } })?.response?.status === 409) await load()
  } finally {
    writing.value = false
  }
}

async function close(host: AdminP115SeatHost) {
  if (!auth.isAdmin || writing.value || !host.sharingVersion) return
  const current = revision
  const token = auth.token
  writing.value = true
  try {
    await ElMessageBox.confirm(`关闭 ${host.hostName} 的车队 #${host.hostUserId.slice(-6)} 将移除所有乘客，未使用的邀请码也会失效。`, '关闭车队', {
      confirmButtonText: '关闭车队', cancelButtonText: '取消', type: 'warning',
    })
    if (token !== auth.token || !auth.isAdmin || current !== revision) return
    await closeSeatHost(host.hostUserId, host.sharingVersion)
    if (current !== revision) return
    ElMessage.success('车队已关闭')
    if (rows.value.length === 1 && page.value > 1) page.value--
    await load()
  } catch (error) {
    if (current === revision && (error as { response?: { status?: number } })?.response?.status === 409) await load()
  } finally {
    writing.value = false
  }
}
</script>

<template>
  <div v-if="readable" class="space-y-6">
    <EmberPageHeaderCard title="115 车位">
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">{{ total }} 支车队</span>
      </template>
      <EmberFilterPanel content-class="sm:max-w-md">
        <EmberSearchInput v-model="keyword" :icon="Search" label="车主或乘客" placeholder="搜索用户名" @enter="search" />
        <template #actions>
          <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm" @click="keyword = ''; search()">重置</button>
          <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold" @click="search">查询</button>
        </template>
      </EmberFilterPanel>
    </EmberPageHeaderCard>

    <EmberTableCard :data="rows" :loading="loading" row-key="hostUserId" empty-text="暂无车队">
      <el-table-column label="车主" min-width="128">
        <template #default="{ row }">
          <p class="break-all">{{ row.hostName }}</p>
          <p class="font-mono text-xs text-gray-500">车队 #{{ row.hostUserId.slice(-6) }}</p>
        </template>
      </el-table-column>
      <el-table-column label="共享状态" min-width="146">
        <template #default="{ row }">
          <span :class="row.serviceable ? 'text-emerald-700' : 'text-amber-700'">
            {{ row.serviceable ? '正常' : row.unavailableReason || '暂停共享' }}
          </span>
        </template>
      </el-table-column>
      <el-table-column label="占用 / 总路数" min-width="118">
        <template #default="{ row }">
          <span class="tabular-nums">{{ row.occupiedStreams ?? '—' }} / {{ row.maxConcurrentStreams || '—' }}</span>
        </template>
      </el-table-column>
      <el-table-column label="车位" min-width="110">
        <template #default="{ row }">
          <p>{{ row.passengerCount }} 人在车</p>
          <p class="text-xs text-gray-500">剩余 {{ row.availableSeats }} 个</p>
        </template>
      </el-table-column>
      <el-table-column label="乘客" min-width="310">
        <template #default="{ row }: { row: AdminP115SeatHost }">
          <span v-if="!row.passengers?.length" class="text-gray-400">暂无乘客</span>
          <div v-for="member in row.passengers" :key="member.seatId" class="flex items-center gap-3 py-1">
            <div class="mr-auto">
              <div class="break-all font-medium">{{ member.username }} <span class="font-mono text-xs text-gray-500">#{{ member.seatId.slice(-6) }}</span></div>
              <div class="text-xs text-gray-500">{{ formatDateTimeInTimezone(member.joinedAt, row.businessTimezone) }} 上车</div>
            </div>
            <span v-if="!member.serviceable" class="text-xs text-amber-700">{{ member.unavailableReason || '已暂停' }}</span>
            <button v-if="canEnd(row, member)" class="seat-action" type="button" data-test="end-seat"
              :disabled="writing || loading" @click="remove(row, member)">强制下车</button>
          </div>
        </template>
      </el-table-column>
      <el-table-column v-if="auth.isAdmin" label="管理" width="108" fixed="right">
        <template #default="{ row }">
          <button type="button" data-test="close-host" class="seat-action" :disabled="writing || loading" @click="close(row)">关闭车队</button>
        </template>
      </el-table-column>
      <template #pagination>
        <el-pagination
          v-model:current-page="page" v-model:page-size="pageSize" :total="total" :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next" background @current-change="load" @size-change="search"
        />
      </template>
    </EmberTableCard>
  </div>
</template>

<style scoped>
.seat-action { @apply shrink-0 cursor-pointer rounded-lg px-2 py-1.5 text-sm font-medium text-red-600 hover:bg-red-50 disabled:cursor-not-allowed disabled:opacity-50; }
</style>
