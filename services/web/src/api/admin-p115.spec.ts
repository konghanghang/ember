import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  createP115Account,
  getP115Account,
  getP115Accounts,
  getP115TransferFailureSummary,
  getP115TransferTasks,
  replaceP115AccountCookie,
  setP115AccountEnabled,
  updateP115AccountCleanupCapacity,
  updateP115AccountPlaybackConfig,
  updateP115AccountSourceLocation,
  validateP115Account,
} from './admin'
import { request } from './request'

vi.mock('./request', () => ({
  request: vi.fn(),
}))

describe('admin 115 account API', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(request).mockResolvedValue({} as never)
  })

  it('使用独立账号管理路由，并保持 Cookie 只出现在写请求中', async () => {
    await getP115Accounts()
    await getP115Account('account/1')
    await createP115Account({
      role: 'playback',
      alias: '播放小号',
      cookie: 'UID=100_A1_1700000000',
      userAgent: 'Ember Test',
      targetParentId: 'target-1',
    })
    await replaceP115AccountCookie('account/1', {
      cookie: 'UID=200_A2_1700000000',
      appType: 'custom_client',
    })
    await updateP115AccountSourceLocation('account/1', {
      embyPathPrefix: '/mnt/cloudNAS/115lifetime',
      sourceRootId: '0',
    })
    await updateP115AccountPlaybackConfig('account/1', {
      targetParentPath: '/Ember/Playback',
      maxConcurrentStreams: 3,
    })
    await validateP115Account('account/1')
    await setP115AccountEnabled('account/1', true)

    expect(vi.mocked(request).mock.calls).toEqual([
      [{ url: '/admin/p115-accounts', method: 'get' }],
      [{ url: '/admin/p115-accounts/account%2F1', method: 'get' }],
      [{
        url: '/admin/p115-accounts',
        method: 'post',
        data: {
          role: 'playback',
          alias: '播放小号',
          cookie: 'UID=100_A1_1700000000',
          userAgent: 'Ember Test',
          targetParentId: 'target-1',
        },
      }],
      [{
        url: '/admin/p115-accounts/account%2F1/cookie',
        method: 'put',
        data: {
          cookie: 'UID=200_A2_1700000000',
          appType: 'custom_client',
        },
      }],
      [{
        url: '/admin/p115-accounts/account%2F1/source-location',
        method: 'put',
        data: {
          embyPathPrefix: '/mnt/cloudNAS/115lifetime',
          sourceRootId: '0',
        },
      }],
      [{
        url: '/admin/p115-accounts/account%2F1/playback-config',
        method: 'put',
        data: {
          targetParentPath: '/Ember/Playback',
          maxConcurrentStreams: 3,
        },
      }],
      [{ url: '/admin/p115-accounts/account%2F1/validate', method: 'post' }],
      [{
        url: '/admin/p115-accounts/account%2F1/enabled',
        method: 'put',
        data: { enabled: true },
      }],
    ])
  })

  it('容量上限显式提交数值或 null', async () => {
    await updateP115AccountCleanupCapacity('account/1', { cleanupCapacityGb: 500 })
    await updateP115AccountCleanupCapacity('account/1', { cleanupCapacityGb: null })

    expect(vi.mocked(request).mock.calls).toEqual([
      [{ url: '/admin/p115-accounts/account%2F1/cleanup-capacity', method: 'put', data: { cleanupCapacityGb: 500 } }],
      [{ url: '/admin/p115-accounts/account%2F1/cleanup-capacity', method: 'put', data: { cleanupCapacityGb: null } }],
    ])
  })

  it('转存任务列表与失败分布透传筛选参数', async () => {
    const filter = {
      username: 'viewer',
      status: 'failed' as const,
      playbackAccountId: 'p115_playback',
      sourceAccountId: 'p115_source',
      startDate: '2026-12-01',
      endDate: '2026-12-07',
    }
    await getP115TransferTasks({ ...filter, page: 2, pageSize: 50 })
    await getP115TransferFailureSummary(filter)

    expect(vi.mocked(request).mock.calls).toEqual([
      [{ url: '/admin/p115/transfer-tasks', method: 'get', params: { ...filter, page: 2, pageSize: 50 } }],
      [{ url: '/admin/p115/transfer-tasks/failure-summary', method: 'get', params: filter }],
    ])
  })
})
