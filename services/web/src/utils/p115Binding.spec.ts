import { beforeEach, expect, it, vi } from 'vitest'
import { withAccountChange, withDirectoryCreation } from './p115Binding'
import { request } from '@/api/request'
import { ElMessageBox } from 'element-plus'
import { replacePersonalP115Cookie } from '@/api/console'

vi.mock('@/api/request', () => ({ request: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessageBox: { confirm: vi.fn() }, ElMessage: { warning: vi.fn() } }))
const auth = vi.hoisted(() => ({ token: 'login' }))
vi.mock('@/store/auth', () => ({ useAuthStore: () => auth }))

beforeEach(() => { vi.resetAllMocks(); auth.token = 'login' })
const change = { response: { status: 409, data: { code: 'account_change_required', previous: '**01', next: '**02', confirmation: 'proof' } } }
it('手动换号只在明确同意后原样重提交', async () => {
  vi.mocked(request).mockRejectedValueOnce(change).mockResolvedValueOnce({ id: 'a' })
  vi.mocked(ElMessageBox.confirm).mockResolvedValueOnce('confirm' as never)
  await withAccountChange(value => replacePersonalP115Cookie('sample', value))
  expect(request).toHaveBeenLastCalledWith(expect.objectContaining({ data: { cookie: 'sample', confirmation: 'proof' } }))
})
it('换号确认期间登录变化不提交', async () => {
  const save = vi.fn().mockRejectedValue(change)
  vi.mocked(ElMessageBox.confirm).mockImplementationOnce(async () => { auth.token = 'other'; return 'confirm' as never })
  await expect(withAccountChange(save)).rejects.toBeDefined()
  expect(save).toHaveBeenCalledTimes(1)
})
it('明确缺少目录且确认后仅创建一次，再保存原配置', async () => {
  const save = vi.fn().mockRejectedValueOnce({ response: { status: 400, data: { code: 'directory_not_found' } } }).mockResolvedValueOnce('saved')
  vi.mocked(ElMessageBox.confirm).mockResolvedValueOnce('confirm' as never)
  vi.mocked(request).mockResolvedValueOnce({ created: true })
  await expect(withDirectoryCreation(false, { id: 'a', configVersion: 2 }, '/media', save)).resolves.toBe('saved')
  expect(request).toHaveBeenCalledWith(expect.objectContaining({ url: '/user/p115-account/directory/create', data: { accountId: 'a', configVersion: 2, confirmed: true, targetParentPath: '/media' } }))
  expect(save).toHaveBeenCalledTimes(2)
})
it('查询异常时不提示创建', async () => {
  const save = vi.fn().mockRejectedValue(new Error('offline'))
  await expect(withDirectoryCreation(true, { id: 'a', configVersion: 2 }, '/media', save)).rejects.toThrow()
  expect(request).not.toHaveBeenCalled()
  expect(ElMessageBox.confirm).not.toHaveBeenCalled()
})
