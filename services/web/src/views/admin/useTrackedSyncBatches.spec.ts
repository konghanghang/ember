import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { useTrackedSyncBatches } from './useTrackedSyncBatches'
import type { EmbyPolicySyncBatchDetail } from '@/types/api'
import { getEmbyPolicySyncBatch, retryFailedEmbyPolicySyncBatch } from '@/api/admin'
import { ElMessage } from 'element-plus'

vi.mock('@/api/admin', () => ({
  getEmbyPolicySyncBatch: vi.fn(),
  retryFailedEmbyPolicySyncBatch: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: { info: vi.fn(), success: vi.fn(), warning: vi.fn(), error: vi.fn() },
}))

const STORAGE_KEY = 'ember:plan-group-sync-batches'

function batch(id: string, overrides: Partial<EmbyPolicySyncBatchDetail> = {}) {
  return {
    data: {
      id,
      planGroupKey: 'vip',
      reason: 'plan_group_media_libraries',
      status: 'processing',
      totalCount: 2,
      pendingCount: 1,
      processingCount: 1,
      syncedCount: 0,
      failedCount: 0,
      failedUsers: [],
      createdAt: '2026-12-11T00:00:00Z',
      ...overrides,
    } as EmbyPolicySyncBatchDetail,
  } as never
}

const stored = () => JSON.parse(window.localStorage.getItem(STORAGE_KEY) ?? '[]') as string[]

function setup() {
  const onFinished = vi.fn()
  let api!: ReturnType<typeof useTrackedSyncBatches>
  const Host = defineComponent({
    setup() {
      api = useTrackedSyncBatches(onFinished)
      return () => h('div')
    },
  })
  const wrapper = mount(Host)
  const ids = () => api.batches.value.map(item => item.id)
  return { wrapper, api: () => api, ids, onFinished }
}

describe('useTrackedSyncBatches', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.useFakeTimers()
    window.localStorage.clear()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('新发起的批次写入 localStorage 并轮询，全部成功后移除并提示', async () => {
    vi.mocked(getEmbyPolicySyncBatch)
      .mockResolvedValueOnce(batch('b1'))
      .mockResolvedValueOnce(batch('b1', { status: 'synced', pendingCount: 0, processingCount: 0, syncedCount: 2 }))
    const { api, ids, onFinished, wrapper } = setup()

    await api().track('b1', { fresh: true })
    expect(stored()).toEqual(['b1'])
    expect(getEmbyPolicySyncBatch).toHaveBeenCalledWith('b1', { silent: true })

    await vi.advanceTimersByTimeAsync(2500)
    await flushPromises()

    expect(ids()).toEqual([])
    expect(stored()).toEqual([])
    expect(ElMessage.success).toHaveBeenCalledWith('用户同步已完成')
    expect(onFinished).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('刷新后恢复多个批次：已成功的静默移除，失败的保留且不重复提示', async () => {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(['done', 'failed', 'running']))
    vi.mocked(getEmbyPolicySyncBatch).mockImplementation(async (id: string) => {
      if (id === 'done') return batch('done', { status: 'synced', syncedCount: 2, pendingCount: 0, processingCount: 0 })
      if (id === 'failed') return batch('failed', { status: 'partial_failed', syncedCount: 1, failedCount: 1, pendingCount: 0, processingCount: 0 })
      return batch('running')
    })
    const { api, ids, onFinished, wrapper } = setup()

    await api().restore()

    expect(ids()).toEqual(['failed', 'running'])
    expect(stored()).toEqual(['failed', 'running'])
    expect(ElMessage.success).not.toHaveBeenCalled()
    expect(ElMessage.warning).not.toHaveBeenCalled()
    expect(onFinished).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('失败批次保留到手动关闭，关闭后从 localStorage 移除', async () => {
    vi.mocked(getEmbyPolicySyncBatch)
      .mockResolvedValueOnce(batch('b1'))
      .mockResolvedValueOnce(batch('b1', { status: 'failed', failedCount: 2, pendingCount: 0, processingCount: 0 }))
    const { api, ids, wrapper } = setup()

    await api().track('b1', { fresh: true })
    await vi.advanceTimersByTimeAsync(2500)
    await flushPromises()

    expect(ids()).toEqual(['b1'])
    expect(ElMessage.error).toHaveBeenCalledWith('用户同步失败')

    api().dismiss('b1')

    expect(ids()).toEqual([])
    expect(stored()).toEqual([])
    wrapper.unmount()
  })

  it('重试复用同一批次 ID，回到运行中后继续轮询直至成功移除', async () => {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(['b1']))
    vi.mocked(getEmbyPolicySyncBatch)
      .mockResolvedValueOnce(batch('b1', { status: 'failed', failedCount: 2, pendingCount: 0, processingCount: 0 }))
      .mockResolvedValueOnce(batch('b1', { status: 'pending', pendingCount: 2, processingCount: 0 }))
      .mockResolvedValueOnce(batch('b1', { status: 'synced', syncedCount: 2, pendingCount: 0, processingCount: 0 }))
    vi.mocked(retryFailedEmbyPolicySyncBatch).mockResolvedValue({
      data: { batchId: 'b1', affectedUserCount: 2, status: 'pending' },
    } as never)
    const { api, ids, wrapper } = setup()
    await api().restore()

    await api().retry('b1')
    expect(retryFailedEmbyPolicySyncBatch).toHaveBeenCalledWith('b1')
    expect(ElMessage.success).toHaveBeenCalledWith('已提交 2 个失败项重试')
    expect(ids()).toEqual(['b1'])

    await vi.advanceTimersByTimeAsync(2500)
    await flushPromises()

    expect(ids()).toEqual([])
    expect(stored()).toEqual([])
    expect(ElMessage.success).toHaveBeenCalledWith('用户同步已完成')
    wrapper.unmount()
  })

  it('批次已不存在（404）时从页面和 localStorage 清理', async () => {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(['gone']))
    vi.mocked(getEmbyPolicySyncBatch).mockRejectedValue({ response: { status: 404 } })
    const { api, ids, wrapper } = setup()

    await api().restore()

    expect(ids()).toEqual([])
    expect(stored()).toEqual([])
    wrapper.unmount()
  })

  it('瞬时错误继续轮询，连续失败达到上限后停止该批次但保留展示', async () => {
    vi.mocked(getEmbyPolicySyncBatch)
      .mockResolvedValueOnce(batch('b1'))
      .mockRejectedValue(new Error('network'))
    const { api, ids, wrapper } = setup()

    await api().track('b1', { fresh: true })
    await vi.advanceTimersByTimeAsync(2500 * 8)
    await flushPromises()

    expect(getEmbyPolicySyncBatch).toHaveBeenCalledTimes(6)
    expect(ids()).toEqual(['b1'])
    expect(stored()).toEqual(['b1'])
    wrapper.unmount()
  })

  it('卸载后停止轮询', async () => {
    vi.mocked(getEmbyPolicySyncBatch).mockResolvedValue(batch('b1'))
    const { api, wrapper } = setup()
    await api().track('b1', { fresh: true })

    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(2500 * 3)

    expect(getEmbyPolicySyncBatch).toHaveBeenCalledTimes(1)
  })
})
