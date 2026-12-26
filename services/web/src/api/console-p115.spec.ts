import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  createPersonalP115Account,
  getPersonalP115Account,
  getPersonalP115Usage,
  replacePersonalP115Cookie,
  revokePersonalP115Account,
  setPersonalP115Enabled,
  updatePersonalP115CleanupCapacity,
  updatePersonalP115Concurrency,
  updatePersonalP115Directory,
  validatePersonalP115Account,
} from './console'
import { request } from './request'

vi.mock('./request', () => ({
  request: vi.fn(),
}))

describe('personal 115 account API', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(request).mockResolvedValue({} as never)
  })

  it('所有操作只使用当前认证用户路由', async () => {
    await getPersonalP115Account()
    await getPersonalP115Usage()
    await createPersonalP115Account('UID=100_F1_1700000000')
    await replacePersonalP115Cookie('UID=200_Z9_1700000000')
    await updatePersonalP115Directory('/Ember/Playback')
    await updatePersonalP115Concurrency(3)
    await validatePersonalP115Account()
    await setPersonalP115Enabled(true)
    await revokePersonalP115Account()

    expect(vi.mocked(request).mock.calls).toEqual([
      [{ url: '/user/p115-account', method: 'get', silent: true }],
      [{ url: '/user/p115-usage', method: 'get', silent: true }],
      [{ url: '/user/p115-account', method: 'post', data: { cookie: 'UID=100_F1_1700000000' } }],
      [{ url: '/user/p115-account/cookie', method: 'put', data: { cookie: 'UID=200_Z9_1700000000' } }],
      [{ url: '/user/p115-account/directory', method: 'put', data: { targetParentPath: '/Ember/Playback' } }],
      [{ url: '/user/p115-account/concurrency', method: 'put', data: { maxConcurrentStreams: 3 } }],
      [{ url: '/user/p115-account/validate', method: 'post' }],
      [{ url: '/user/p115-account/enabled', method: 'put', data: { enabled: true } }],
      [{ url: '/user/p115-account', method: 'delete' }],
    ])
  })

  it('目录保存绑定当前账号和版本', async () => {
    await updatePersonalP115Directory('/media', { accountId: 'old', configVersion: 8 })
    expect(request).toHaveBeenCalledWith(expect.objectContaining({
      data: { accountId: 'old', configVersion: 8, targetParentPath: '/media' },
    }))
  })

  it('容量上限显式提交数值或 null', async () => {
    await updatePersonalP115CleanupCapacity(500)
    await updatePersonalP115CleanupCapacity(null)

    expect(vi.mocked(request).mock.calls).toEqual([
      [{ url: '/user/p115-account/cleanup-capacity', method: 'put', data: { cleanupCapacityGb: 500 } }],
      [{ url: '/user/p115-account/cleanup-capacity', method: 'put', data: { cleanupCapacityGb: null } }],
    ])
  })
})
