import { expect, it, vi } from 'vitest'
import { updateUserMediaLibraries } from './console'
import { request } from './request'

vi.mock('./request', () => ({ request: vi.fn() }))

it('保存媒体库偏好时同时提交启用集合和完整可选范围', async () => {
  await updateUserMediaLibraries(['movie'], ['movie', 'series'])
  expect(request).toHaveBeenCalledWith({
    url: '/user/media-libraries',
    method: 'put',
    data: { enabledLibraryIds: ['movie'], availableLibraryIds: ['movie', 'series'] },
  })
})
