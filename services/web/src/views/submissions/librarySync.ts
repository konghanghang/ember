import type { LibrarySyncStatus } from '@/types/api'

/** 授权写入成功不代表已同步 Emby，未知回执不能展示为成功。 */
export function librarySyncLabel(status: LibrarySyncStatus) {
  switch (status) {
    case 'awaiting_expiry': return 'Emby 待回收'
    case 'synced': return 'Emby 已同步'
    case 'pending': return 'Emby 待同步'
    case 'processing': return 'Emby 同步中'
    case 'failed': return 'Emby 同步失败，请联系管理员'
    default: return 'Emby 同步状态待核对'
  }
}
