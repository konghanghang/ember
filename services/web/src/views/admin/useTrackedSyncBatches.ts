import { onBeforeUnmount, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { getEmbyPolicySyncBatch, retryFailedEmbyPolicySyncBatch } from '@/api/admin'
import { isConflictError, isNotFoundError } from '@/utils/api-error'
import type { EmbyPolicySyncBatchDetail, EmbyPolicySyncStatus } from '@/types/api'

const STORAGE_KEY = 'ember:plan-group-sync-batches'
// 轮询间隔与单个批次连续失败上限：瞬时错误继续轮询，连续失败达到上限才停止该批次。
const POLL_INTERVAL = 2500
const POLL_MAX_ERRORS = 5

export interface TrackedSyncBatch {
  id: string
  detail: EmbyPolicySyncBatchDetail | null
  pollErrors: number
  /** 本页是否见证过运行中状态；只有见证了运行→结束才弹结果提示。 */
  observedRunning: boolean
  retrying: boolean
}

export const isTerminalSyncStatus = (status: EmbyPolicySyncStatus) =>
  status === 'synced' || status === 'partial_failed' || status === 'failed' || status === 'out_of_sync'

const readStoredIds = (): string[] => {
  try {
    const parsed = JSON.parse(window.localStorage.getItem(STORAGE_KEY) ?? '[]')
    return Array.isArray(parsed) ? parsed.filter((id): id is string => typeof id === 'string' && id.trim() !== '') : []
  } catch {
    return []
  }
}

const writeStoredIds = (ids: string[]) => {
  try {
    if (ids.length === 0) {
      window.localStorage.removeItem(STORAGE_KEY)
    } else {
      window.localStorage.setItem(STORAGE_KEY, JSON.stringify(ids))
    }
  } catch {
    // localStorage 不可用时只在当前页面内跟踪。
  }
}

/**
 * 套餐分组页的 Emby Policy 同步批次跟踪：批次 ID 记在 localStorage，刷新后恢复并继续轮询。
 * 全部成功的批次自动移除；失败或部分失败的批次保留，供查看失败用户与重试，手动关闭后移除。
 * `onFinished` 在本页见证批次结束时调用，用于刷新分组摘要。
 */
export function useTrackedSyncBatches(onFinished: () => void | Promise<void>) {
  const batches = ref<TrackedSyncBatch[]>([])
  let timer: number | null = null
  let disposed = false

  const find = (id: string) => batches.value.find(batch => batch.id === id)

  const stopTimer = () => {
    if (timer !== null) {
      window.clearInterval(timer)
      timer = null
    }
  }

  /** 仍需轮询：尚未取得详情或未进入终态，且未达到连续失败上限。 */
  const needsPolling = (batch: TrackedSyncBatch) =>
    batch.pollErrors < POLL_MAX_ERRORS && (!batch.detail || !isTerminalSyncStatus(batch.detail.status))

  const remove = (id: string) => {
    batches.value = batches.value.filter(batch => batch.id !== id)
    writeStoredIds(readStoredIds().filter(storedId => storedId !== id))
    if (!batches.value.some(needsPolling)) stopTimer()
  }

  const notifyFinished = (detail: EmbyPolicySyncBatchDetail) => {
    if (detail.status === 'synced') {
      ElMessage.success('用户同步已完成')
    } else if (detail.status === 'partial_failed') {
      ElMessage.warning(`用户同步部分失败：${detail.failedCount} 个失败`)
    } else if (detail.status === 'failed') {
      ElMessage.error('用户同步失败')
    }
  }

  /** 拉取单个批次；404 视为批次已不存在并清理，其余错误累计计数，达到上限后停止该批次轮询。 */
  const poll = async (id: string) => {
    const batch = find(id)
    if (!batch) return
    try {
      const res = await getEmbyPolicySyncBatch(id, { silent: true })
      if (disposed || !find(id)) return
      const detail = res.data
      batch.detail = detail
      batch.pollErrors = 0
      if (!isTerminalSyncStatus(detail.status)) {
        batch.observedRunning = true
        return
      }
      const witnessed = batch.observedRunning
      batch.observedRunning = false
      if (detail.status === 'synced') remove(id)
      if (witnessed) {
        notifyFinished(detail)
        await onFinished()
      }
    } catch (error) {
      if (disposed) return
      if (isNotFoundError(error)) {
        remove(id)
        return
      }
      batch.pollErrors += 1
    } finally {
      if (!batches.value.some(needsPolling)) stopTimer()
    }
  }

  const ensureTimer = () => {
    if (timer !== null || disposed) return
    timer = window.setInterval(() => {
      for (const batch of batches.value) {
        if (needsPolling(batch)) void poll(batch.id)
      }
    }, POLL_INTERVAL)
  }

  /**
   * 开始跟踪批次：写入 localStorage、立即拉取一次并按需轮询；已跟踪的批次重新激活轮询。
   * `fresh` 表示本页刚发起的批次，即使首次拉取已结束也给出结果提示。
   */
  const track = async (id: string, options: { fresh?: boolean } = {}) => {
    const batchId = id.trim()
    if (!batchId || disposed) return
    const stored = readStoredIds()
    if (!stored.includes(batchId)) writeStoredIds([...stored, batchId])
    const existing = find(batchId)
    if (existing) {
      existing.pollErrors = 0
      if (options.fresh) existing.observedRunning = true
    } else {
      batches.value = [...batches.value, reactive({
        id: batchId,
        detail: null,
        pollErrors: 0,
        observedRunning: options.fresh === true,
        retrying: false
      })]
    }
    await poll(batchId)
    if (find(batchId) && needsPolling(find(batchId)!)) ensureTimer()
  }

  /** 页面打开时恢复 localStorage 中记录的批次。 */
  const restore = async () => {
    await Promise.all(readStoredIds().map(id => track(id)))
  }

  /** 重试失败项：后端复用同一批次 ID，把失败任务重新置为待处理，这里继续跟踪该批次。 */
  const retry = async (id: string) => {
    const batch = find(id)
    if (!batch || batch.retrying) return
    batch.retrying = true
    try {
      const res = await retryFailedEmbyPolicySyncBatch(id)
      if (res.data.affectedUserCount <= 0) {
        ElMessage.info('没有可重试的失败项')
        return
      }
      ElMessage.success(`已提交 ${res.data.affectedUserCount} 个失败项重试`)
      await track(res.data.batchId || id, { fresh: true })
    } catch (error) {
      if (isConflictError(error)) {
        ElMessage.warning('存在未完成同步任务，稍后再重试')
      }
    } finally {
      const current = find(id)
      if (current) current.retrying = false
    }
  }

  onBeforeUnmount(() => {
    disposed = true
    stopTimer()
  })

  return { batches, track, restore, retry, dismiss: remove, poll }
}
