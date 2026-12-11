<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import {
  applyDefaultMediaLibraryOrder,
  getDefaultMediaLibraryOrder,
  getDefaultMediaLibraryOrderApplyPreview,
  getDefaultMediaLibraryOrderApplyStatus,
  retryFailedDefaultMediaLibraryOrderApply,
  updateDefaultMediaLibraryOrder
} from '@/api/admin'
import MediaLibrarySortGrid, { type MediaLibrarySortCard } from '@/components/console/MediaLibrarySortGrid.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import { isConflictError, isMessageBoxCancel } from '@/utils/api-error'
import { formatDateTime } from '@/utils/date'
import { formatMediaLibrarySummary } from '@/utils/media-library'
import type { DefaultMediaLibraryOrderApplyStatus, MediaLibraryOption } from '@/types/api'

// 批量进度轮询间隔与连续失败上限：瞬时错误继续轮询，连续失败达到上限才停止。
const APPLY_POLL_INTERVAL = 2000
const APPLY_POLL_MAX_ERRORS = 5
const FAILURE_PREVIEW_LIMIT = 5

const libraries = ref<MediaLibraryOption[]>([])
const draft = ref<MediaLibraryOption[]>([])
const configured = ref(false)
const loading = ref(false)
const loadFailed = ref(false)
const saving = ref(false)
const applying = ref(false)
const retrying = ref(false)
const applyStatus = ref<DefaultMediaLibraryOrderApplyStatus | null>(null)
const pollTimer = ref<number | null>(null)
const pollErrorCount = ref(0)
let disposed = false

const dirty = computed(() =>
  draft.value.map(item => item.id).join('\0') !== libraries.value.map(item => item.id).join('\0')
)
const sortCards = computed<MediaLibrarySortCard[]>(() =>
  draft.value.map(item => ({ id: item.id, name: item.name, summary: formatMediaLibrarySummary(item) }))
)
const running = computed(() => applyStatus.value?.status === 'running')
const canApply = computed(() =>
  configured.value && !dirty.value && !running.value && !saving.value && !applying.value && !retrying.value
)
const failures = computed(() => (applyStatus.value?.failures ?? []).slice(0, FAILURE_PREVIEW_LIMIT))
const hiddenFailureCount = computed(() => Math.max((applyStatus.value?.failed ?? 0) - failures.value.length, 0))
const canRetry = computed(() => applyStatus.value?.status === 'completed' && applyStatus.value.failed > 0)
/** 运行中显示进度，结束后显示成功 / 失败数；completed 计入失败项。 */
const statusText = computed(() => {
  const status = applyStatus.value
  if (!status || status.status === 'idle') return ''
  if (status.status === 'running') return `应用中 ${status.completed}/${status.total}，失败 ${status.failed}`
  const finishedAt = status.finishedAt ? ` · ${formatDateTime(status.finishedAt, 'short')}` : ''
  return `最近一次应用：成功 ${Math.max(status.completed - status.failed, 0)}，失败 ${status.failed}${finishedAt}`
})

/** 用接口返回覆盖已加载顺序与草稿。 */
const applyOrder = (order: { configured: boolean; libraries: MediaLibraryOption[] }) => {
  configured.value = order.configured
  libraries.value = [...order.libraries]
  draft.value = [...order.libraries]
}

const load = async () => {
  loading.value = true
  try {
    const res = await getDefaultMediaLibraryOrder()
    applyOrder(res.data)
    loadFailed.value = false
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

const move = (from: number, to: number) => {
  if (from === to || from < 0 || to < 0 || from >= draft.value.length || to >= draft.value.length) return
  const next = [...draft.value]
  const [item] = next.splice(from, 1)
  next.splice(to, 0, item)
  draft.value = next
}

const reset = () => {
  draft.value = [...libraries.value]
}

/** 提交完整顺序；失败时保留草稿，错误由请求拦截器提示（含库列表已变化的 400）。 */
const save = async () => {
  if (!dirty.value || saving.value) return
  saving.value = true
  try {
    const res = await updateDefaultMediaLibraryOrder(draft.value.map(item => item.id))
    applyOrder(res.data)
    ElMessage.success('默认顺序已保存')
  } catch {
    // 拦截器已提示，草稿保留供管理员刷新后重试。
  } finally {
    saving.value = false
  }
}

const stopPolling = () => {
  if (pollTimer.value !== null) {
    window.clearInterval(pollTimer.value)
    pollTimer.value = null
  }
}

/** 批量从运行中结束时给出一次结果提示。 */
const notifyFinished = (status: DefaultMediaLibraryOrderApplyStatus) => {
  if (status.failed > 0) {
    ElMessage.warning(`默认顺序应用完成，${status.failed} 个用户失败`)
  } else {
    ElMessage.success('默认顺序已应用到现有用户')
  }
}

/**
 * 拉取一次批量状态。瞬时错误只累计计数不停止轮询，连续失败达到上限才停止；
 * 状态离开 running 时停止轮询，若本次轮询期间见证了结束则提示结果。
 */
const pollStatus = async () => {
  try {
    const res = await getDefaultMediaLibraryOrderApplyStatus()
    if (disposed) return
    const wasRunning = running.value
    applyStatus.value = res.data
    pollErrorCount.value = 0
    if (res.data.status === 'running') return
    stopPolling()
    if (wasRunning && res.data.status === 'completed') notifyFinished(res.data)
  } catch {
    pollErrorCount.value += 1
    if (pollErrorCount.value >= APPLY_POLL_MAX_ERRORS) stopPolling()
  }
}

const startPolling = () => {
  stopPolling()
  if (disposed) return
  pollErrorCount.value = 0
  pollTimer.value = window.setInterval(() => {
    void pollStatus()
  }, APPLY_POLL_INTERVAL)
}

/** 采用 POST 返回的状态；仍在运行则接着轮询。 */
const trackStatus = (status: DefaultMediaLibraryOrderApplyStatus) => {
  if (disposed) return
  applyStatus.value = status
  if (status.status === 'running') startPolling()
}

/** 409 表示已有批量在运行：提示后立即同步一次状态并接上轮询。 */
const handleRunningConflict = async () => {
  ElMessage.warning('已有批量应用正在进行，请稍后')
  await pollStatus()
  if (running.value && pollTimer.value === null) startPolling()
}

/** 先取影响人数并二次确认，确认后启动批量应用并展示进度。 */
const applyToExistingUsers = async () => {
  if (!canApply.value) return
  applying.value = true
  try {
    const preview = await getDefaultMediaLibraryOrderApplyPreview()
    const count = preview.data.affectedUserCount
    if (count <= 0) {
      ElMessage.info('没有需要应用的用户')
      return
    }
    await ElMessageBox.confirm(
      `将覆盖 ${count} 个现有用户当前的媒体库顺序，确定应用？`,
      '应用默认顺序',
      { confirmButtonText: '应用', cancelButtonText: '取消', type: 'warning' }
    )
    const res = await applyDefaultMediaLibraryOrder()
    trackStatus(res.data)
  } catch (error) {
    if (isMessageBoxCancel(error)) return
    if (isConflictError(error)) await handleRunningConflict()
  } finally {
    applying.value = false
  }
}

/** 只对最近一次失败的用户重新应用。 */
const retryFailed = async () => {
  if (!canRetry.value || retrying.value || applying.value) return
  retrying.value = true
  try {
    const res = await retryFailedDefaultMediaLibraryOrderApply()
    trackStatus(res.data)
  } catch (error) {
    if (isConflictError(error)) await handleRunningConflict()
  } finally {
    retrying.value = false
  }
}

onMounted(async () => {
  void load()
  await pollStatus()
  if (running.value) startPolling()
})

onBeforeUnmount(() => {
  disposed = true
  stopPolling()
})
</script>

<template>
  <section class="rounded-2xl border border-gray-100 bg-white p-5 shadow-sm" data-test="default-library-order">
    <div class="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
      <div class="flex items-center gap-2">
        <h2 class="text-base font-semibold text-gray-900">默认媒体库顺序</h2>
        <span
          v-if="!loading && !loadFailed && !configured"
          class="rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-500"
        >
          未配置
        </span>
        <span v-if="dirty" class="text-xs font-medium text-amber-700" data-test="default-order-dirty">有未保存更改</span>
      </div>
      <div class="flex flex-wrap items-center justify-end gap-3">
        <button
          type="button"
          data-test="default-order-reset"
          class="h-10 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="!dirty || saving"
          @click="reset"
        >
          重置
        </button>
        <button
          type="button"
          data-test="default-order-apply"
          class="h-10 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="!canApply"
          @click="applyToExistingUsers"
        >
          应用到所有现有用户
        </button>
        <button
          type="button"
          data-test="default-order-save"
          class="btn-ember h-10 rounded-xl px-5 text-sm font-semibold cursor-pointer disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="!dirty || saving"
          @click="save"
        >
          {{ saving ? '保存中...' : '保存顺序' }}
        </button>
      </div>
    </div>

    <div class="mt-4">
      <div v-if="loading && libraries.length === 0" class="py-6 text-center text-sm text-gray-400">读取中...</div>
      <EmberEmptyStateCard v-else-if="loadFailed" compact tone="danger" title="媒体库读取失败">
        <template #actions>
          <button
            type="button"
            data-test="default-order-reload"
            class="inline-flex h-10 items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer"
            @click="load"
          >
            <el-icon><Refresh /></el-icon>
            重新读取
          </button>
        </template>
      </EmberEmptyStateCard>
      <EmberEmptyStateCard v-else-if="draft.length === 0" compact title="暂无媒体库" />
      <MediaLibrarySortGrid v-else :items="sortCards" :disabled="saving" @move="move" />
    </div>

    <div v-if="statusText" class="mt-4 border-t border-gray-100 pt-4" data-test="default-order-apply-status">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <span class="text-xs tabular-nums text-gray-600">{{ statusText }}</span>
        <button
          v-if="canRetry"
          type="button"
          data-test="default-order-retry"
          class="inline-flex h-9 items-center gap-1.5 self-start rounded-xl border border-gray-200 bg-white px-3 text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer disabled:cursor-not-allowed disabled:opacity-60 sm:self-auto"
          :disabled="retrying || applying"
          @click="retryFailed"
        >
          <el-icon><Refresh /></el-icon>
          {{ retrying ? '重试中...' : '重试失败' }}
        </button>
      </div>
      <div
        v-if="failures.length > 0"
        class="mt-3 space-y-1.5 rounded-xl border border-red-100 bg-red-50/60 p-3"
        data-test="default-order-failures"
      >
        <div
          v-for="item in failures"
          :key="item.userId"
          class="grid gap-1 text-xs md:grid-cols-[minmax(8rem,12rem)_1fr] md:gap-3"
        >
          <span class="min-w-0 truncate font-medium text-gray-800">{{ item.username || item.userId }}</span>
          <span class="text-red-600 md:text-right">{{ item.error }}</span>
        </div>
        <div v-if="hiddenFailureCount > 0" class="text-xs text-red-500">另有 {{ hiddenFailureCount }} 个失败用户</div>
      </div>
    </div>
  </section>
</template>
