import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  applyDefaultMediaLibraryOrder,
  getDefaultMediaLibraryOrderApplyPreview,
  getDefaultMediaLibraryOrderApplyStatus,
  retryFailedDefaultMediaLibraryOrderApply
} from '@/api/admin'
import { isConflictError, isMessageBoxCancel } from '@/utils/api-error'
import { formatDateTime } from '@/utils/date'
import type { DefaultMediaLibraryOrderApplyStatus } from '@/types/api'

// 批量进度轮询间隔与连续失败上限：瞬时错误继续轮询，连续失败达到上限才停止。
const APPLY_POLL_INTERVAL = 2000
const APPLY_POLL_MAX_ERRORS = 5
const FAILURE_PREVIEW_LIMIT = 5

/**
 * 默认媒体库顺序批量应用的状态与轮询，由页面持有：弹窗关闭后仍继续轮询并在结束时提示。
 * 挂载时读取一次状态，批量运行中则接着轮询；卸载时停止。
 */
export function useDefaultOrderApply() {
  const applyStatus = ref<DefaultMediaLibraryOrderApplyStatus | null>(null)
  const applying = ref(false)
  const retrying = ref(false)
  let pollTimer: number | null = null
  let pollErrorCount = 0
  let disposed = false

  const running = computed(() => applyStatus.value?.status === 'running')
  const busy = computed(() => running.value || applying.value || retrying.value)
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
  /** 运行中的简短进度，供页头入口按钮展示。 */
  const progressLabel = computed(() => {
    const status = applyStatus.value
    return status?.status === 'running' ? `应用中 ${status.completed}/${status.total}` : ''
  })

  const stopPolling = () => {
    if (pollTimer !== null) {
      window.clearInterval(pollTimer)
      pollTimer = null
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
      pollErrorCount = 0
      if (res.data.status === 'running') return
      stopPolling()
      if (wasRunning && res.data.status === 'completed') notifyFinished(res.data)
    } catch {
      pollErrorCount += 1
      if (pollErrorCount >= APPLY_POLL_MAX_ERRORS) stopPolling()
    }
  }

  const startPolling = () => {
    stopPolling()
    if (disposed) return
    pollErrorCount = 0
    pollTimer = window.setInterval(() => {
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
    if (running.value && pollTimer === null) startPolling()
  }

  /** 先取影响人数并二次确认，确认后启动批量应用并展示进度。 */
  const start = async () => {
    if (busy.value) return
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
    await pollStatus()
    if (running.value) startPolling()
  })

  onBeforeUnmount(() => {
    disposed = true
    stopPolling()
  })

  return reactive({
    applyStatus,
    applying,
    retrying,
    running,
    busy,
    failures,
    hiddenFailureCount,
    canRetry,
    statusText,
    progressLabel,
    start,
    retryFailed
  })
}

export type DefaultOrderApply = ReturnType<typeof useDefaultOrderApply>
