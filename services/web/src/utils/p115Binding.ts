import { ElMessage, ElMessageBox } from 'element-plus'
import { useAuthStore } from '@/store/auth'
import { createP115Directory } from '@/api/p115Binding'

interface BindingError {
  response?: { status?: number; data?: { code?: string; previous?: string; next?: string; confirmation?: string } }
}

/** 确认期间切换账号时禁止把原操作发到新登录会话。 */
function checkSession(token: ReturnType<typeof useAuthStore>['token']) {
  if (!token || token !== useAuthStore().token) {
    ElMessage.warning('登录状态已变化，请刷新后重试')
    throw new Error('session_changed')
  }
}

export async function withAccountChange<T>(submit: (confirmation?: string) => Promise<T>): Promise<T> {
  const token = useAuthStore().token
  try {
    return await submit()
  } catch (error) {
    const response = (error as BindingError)?.response
    const data = response?.data
    if (response?.status !== 409 || data?.code !== 'account_change_required' || !data.confirmation) throw error
    checkSession(token)
    await ElMessageBox.confirm(
      `将从 ${data.previous} 更换为 ${data.next}，需重新核实目录。`,
      '确认更换 115 账号？', { type: 'warning', confirmButtonText: '确认更换', cancelButtonText: '取消' },
    )
    checkSession(token)
    return submit(data.confirmation)
  }
}

export async function withDirectoryCreation<T>(
  admin: boolean, account: { id: string; configVersion?: number }, path: string, save: () => Promise<T>,
): Promise<T> {
  const token = useAuthStore().token
  const { id, configVersion } = account
  try {
    return await save()
  } catch (error) {
    const response = (error as BindingError)?.response
    if (response?.status !== 400 || response.data?.code !== 'directory_not_found' || !configVersion) throw error
    checkSession(token)
    await ElMessageBox.confirm(
      `未找到「${path}」。确认在当前 115 网盘创建最后一级目录并保存？`,
      '创建转存目录', { confirmButtonText: '确认创建', cancelButtonText: '重新选择' },
    )
    checkSession(token)
    const result = await createP115Directory(admin, id, configVersion, path)
    checkSession(token)
    if (!result.created || account.id !== id || account.configVersion !== configVersion) {
      ElMessage.warning('请刷新后重新核实目录')
      throw new Error('directory_changed')
    }
    return save()
  }
}
