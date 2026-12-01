import { defineStore } from 'pinia'
import { ref } from 'vue'
import * as consoleApi from '@/api/console'
import type {
  UserInfo
} from '@/types/api'

export const useUserStore = defineStore('user', () => {
  // P2-5：user store.profile 是 role/passwordResetRequired 的单一事实源，
  // auth store 的对应字段从 profile 派生，不再需要双向同步。
  const profile = ref<UserInfo | null>(null)
  const embyUrl = ref<string>('')
  const embyGatewayUrl = ref<string>('')
  // embyConfigured 表示系统级 Emby 集成是否齐全（URL + API Key）。
  // 默认 true，避免首次进入 dashboard 在探测请求返回前误显示"未配置"空态。
  const embyConfigured = ref<boolean>(true)

  const setProfile = (user: UserInfo | null) => {
    profile.value = user
  }

  const setEmbyUrl = (url: string) => {
    embyUrl.value = url
  }

  const setEmbyGatewayUrl = (url: string) => {
    embyGatewayUrl.value = url
  }

  const setEmbyConfigured = (configured: boolean) => {
    embyConfigured.value = configured
  }

  const clearEmbyUrl = () => {
    embyUrl.value = ''
    embyGatewayUrl.value = ''
  }

  const fetchProfile = async () => {
    const res = await consoleApi.getProfile()
    setProfile(res)
    return res
  }

  const updateEmail = async (newEmail: string, code: string) => {
    await consoleApi.updateEmail(newEmail, code)
    if (profile.value) {
      profile.value.email = newEmail
    }
  }

  /**
   * 修改密码：成功后清除 passwordResetRequired 标记。
   * P2-5 后只写 profile 这一事实源；auth store.passwordResetRequired 通过 computed 派生同步。
   */
  const updatePassword = async (oldPassword: string, newPassword: string) => {
    await consoleApi.updatePassword({ oldPassword, newPassword })
    if (profile.value) {
      profile.value.passwordResetRequired = false
    }
  }

  const fetchEmbyConfig = async () => {
    const res = await consoleApi.getEmbyConfig()
    // 兼容：老协议无 configured 字段时按 url / gatewayUrl 是否为空兜底，确保渐进升级期间行为一致。
    const configured = res.configured ?? Boolean(res.url || res.gatewayUrl)
    setEmbyConfigured(configured)
    setEmbyUrl(configured ? (res.url || '') : '')
    setEmbyGatewayUrl(configured ? (res.gatewayUrl || '') : '')
    return res
  }

  const clearUserData = () => {
    profile.value = null
    clearEmbyUrl()
    embyConfigured.value = true
  }

  return {
    profile,
    embyUrl,
    embyGatewayUrl,
    embyConfigured,
    setProfile,
    setEmbyUrl,
    setEmbyGatewayUrl,
    setEmbyConfigured,
    clearEmbyUrl,

    fetchProfile,
    updateEmail,
    updatePassword,
    fetchEmbyConfig,
    clearUserData
  }
})
