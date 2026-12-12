import { request } from './request'
import type {
  AdminInfo,
  LoginCredentials,
  LoginResponse,
  LoginProtectionConfig,
  RedemptionCodeValidation,
  RegistrationModeResponse,
  RegisterRequest,
  RegisterResponse,
  TelegramLoginPayload
} from '@/types/api'

// 统一登录
export function login(data: LoginCredentials): Promise<LoginResponse> {
  return request({
    url: '/login',
    method: 'post',
    data
  })
}

// Telegram Login Widget 一键登录
export function loginWithTelegram(data: TelegramLoginPayload): Promise<LoginResponse> {
  return request({
    url: '/login/telegram',
    method: 'post',
    data
  })
}

// Telegram Mini App initData 静默登录（静默模式，未绑定时交由登录页友好提示）
export function loginWithTelegramWebApp(initData: string): Promise<LoginResponse> {
  return request({
    url: '/login/telegram-webapp',
    method: 'post',
    data: { initData },
    silent: true
  })
}

// Telegram Mini App 登录后顺手绑定当前 Telegram 账号
export function bindTelegramByWebApp(initData: string): Promise<{ bound: boolean; userId: string; username: string; telegramId: string }> {
  return request({
    url: '/telegram/bind-webapp',
    method: 'post',
    data: { initData },
    silent: true
  })
}

export function getLoginProtectionConfig(): Promise<LoginProtectionConfig> {
  return request({
    url: '/login/protection-config',
    method: 'get'
  })
}

// 统一登出（不区分角色）
export function logout() {
  return request({ url: '/logout', method: 'post' })
}

// 用户注册
export function register(data: RegisterRequest): Promise<RegisterResponse> {
  return request({
    url: '/user/register',
    method: 'post',
    data
  })
}

export function getRegistrationMode(): Promise<RegistrationModeResponse> {
  return request({
    url: '/register/mode',
    method: 'get'
  })
}

// 发送邮箱验证码
export function sendEmailCode(email: string): Promise<{ message: string }> {
  return request({
    url: '/register/send-code',
    method: 'post',
    data: { email }
  })
}

// 发送密码重置验证码
export function sendResetCode(email: string): Promise<{ message: string }> {
  return request({
    url: '/forgot-password/send-code',
    method: 'post',
    data: { email }
  })
}

// 通过验证码重置密码
export function resetPasswordByCode(data: {
  email: string
  code: string
  newPassword: string
}): Promise<{ message: string }> {
  return request({
    url: '/forgot-password/reset',
    method: 'post',
    data
  })
}

export function validateRegistrationCode(code: string): Promise<RedemptionCodeValidation> {
  return request({
    url: `/register/code/${encodeURIComponent(code)}/validate`,
    method: 'get'
  })
}

// 获取当前管理员信息
export async function getCurrentAdmin(): Promise<AdminInfo> {
  const response = await request<{ user: AdminInfo }>({
    url: '/admin/current',
    method: 'get'
  })
  return response.user
}
