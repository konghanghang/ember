import type { Router } from 'vue-router'

export interface TelegramWebAppBackButton {
  show: () => void
  hide: () => void
  onClick: (cb: () => void) => void
  offClick: (cb: () => void) => void
}

export interface TelegramWebAppInstance {
  initData?: string
  initDataUnsafe?: {
    user?: {
      id?: number
      first_name?: string
      last_name?: string
      username?: string
    }
  }
  ready?: () => void
  expand?: () => void
  openLink?: (url: string) => void
  BackButton?: TelegramWebAppBackButton
}

declare global {
  interface Window {
    Telegram?: {
      WebApp?: TelegramWebAppInstance
    }
  }
}

const SESSION_INIT_DATA_KEY = 'ember_tg_webapp_init_data'
const SDK_SRC = 'https://telegram.org/js/telegram-web-app.js'

function readSessionInitData(): string {
  if (typeof window === 'undefined') {
    return ''
  }
  try {
    return window.sessionStorage.getItem(SESSION_INIT_DATA_KEY)?.trim() ?? ''
  } catch {
    return ''
  }
}

function writeSessionInitData(value: string) {
  if (typeof window === 'undefined' || !value) {
    return
  }
  try {
    window.sessionStorage.setItem(SESSION_INIT_DATA_KEY, value)
  } catch {
    // sessionStorage 不可用时退化为仅读运行时对象
  }
}

/**
 * 从 URL hash 的 `#tgWebAppData=...` 提取 Telegram Mini App 原始 initData。
 * Telegram 客户端在打开 Mini App 时会注入该参数，不依赖外部 telegram-web-app.js 完成加载。
 */
export function extractInitDataFromHash(hash: string): string {
  const cleaned = hash.startsWith('#') ? hash.slice(1) : hash
  if (!cleaned || !cleaned.includes('tgWebAppData=')) {
    return ''
  }
  const params = new URLSearchParams(cleaned)
  return params.get('tgWebAppData')?.trim() ?? ''
}

export function getTelegramWebApp(): TelegramWebAppInstance | null {
  if (typeof window === 'undefined') {
    return null
  }
  return window.Telegram?.WebApp ?? null
}

/**
 * 获取当前会话的 Telegram Mini App 原始 initData。
 * 优先读取 Telegram.WebApp.initData，其次解析 URL hash 并缓存至 sessionStorage 防止路由跳转丢失。
 */
export function getTelegramWebAppInitData(): string {
  const fromSdk = getTelegramWebApp()?.initData?.trim() ?? ''
  if (fromSdk) {
    writeSessionInitData(fromSdk)
    return fromSdk
  }

  if (typeof window !== 'undefined') {
    const fromHash = extractInitDataFromHash(window.location.hash)
    if (fromHash) {
      writeSessionInitData(fromHash)
      return fromHash
    }
  }

  return readSessionInitData()
}

export function isTelegramMiniApp(): boolean {
  return getTelegramWebAppInitData().length > 0
}

/**
 * 解析当前 Mini App initData 中的 Telegram 用户 ID（仅用于前端防串号对比，不可替代后端验签）。
 */
export function getTelegramWebAppUserId(): number | null {
  const unsafeId = getTelegramWebApp()?.initDataUnsafe?.user?.id
  if (typeof unsafeId === 'number' && unsafeId > 0) {
    return unsafeId
  }

  const raw = getTelegramWebAppInitData()
  if (!raw) {
    return null
  }
  try {
    const params = new URLSearchParams(raw)
    const userJson = params.get('user')
    if (!userJson) {
      return null
    }
    const parsed = JSON.parse(userJson) as { id?: unknown }
    return typeof parsed.id === 'number' && parsed.id > 0 ? parsed.id : null
  } catch {
    return null
  }
}

function initWebAppInstance(webApp: TelegramWebAppInstance) {
  try {
    webApp.ready?.()
    webApp.expand?.()
  } catch {
    // 宿主方法不可用时静默忽略
  }
}

/**
 * 仅在检测到 Telegram Mini App 环境时异步加载官方 SDK 并展开视口；
 * 普通浏览器完全不发起对 telegram.org 的请求，避免弱网/无代理环境阻塞首屏。
 */
export function ensureTelegramWebAppReady(): void {
  if (typeof window === 'undefined' || !isTelegramMiniApp()) {
    return
  }

  document.documentElement.classList.add('ember-tg-mini-app')

  const existing = getTelegramWebApp()
  if (existing) {
    initWebAppInstance(existing)
    return
  }

  if (document.querySelector(`script[src="${SDK_SRC}"]`)) {
    return
  }

  const script = document.createElement('script')
  script.src = SDK_SRC
  script.async = true
  script.onload = () => {
    const loaded = getTelegramWebApp()
    if (loaded) {
      initWebAppInstance(loaded)
    }
  }
  document.head.appendChild(script)
}

/**
 * 将 Telegram Mini App 原生返回按钮与 Vue Router 同步。
 */
export function syncTelegramBackButton(router: Router): void {
  if (typeof window === 'undefined' || !isTelegramMiniApp()) {
    return
  }

  const handleBack = () => {
    router.back()
  }

  let attached = false
  const updateVisibility = (path: string) => {
    const backButton = getTelegramWebApp()?.BackButton
    if (!backButton) {
      return
    }
    if (!attached) {
      backButton.onClick(handleBack)
      attached = true
    }
    const isRoot = path === '/' || path === '/login' || path === '/console/dashboard'
    if (isRoot) {
      backButton.hide()
    } else {
      backButton.show()
    }
  }

  router.afterEach((to) => {
    updateVisibility(to.path)
  })
  updateVisibility(router.currentRoute.value.path)
}

/**
 * 打开外部链接（如 Stripe 结账页）：在 Mini App 内优先使用 Telegram 原生 openLink 跳出内置 WebView。
 * 返回当前页面是否随之跳转离开；Mini App 内链接在外部打开，当前页面保留。
 */
export function openExternalLink(url: string): boolean {
  const webApp = getTelegramWebApp()
  if (isTelegramMiniApp() && webApp?.openLink) {
    webApp.openLink(url)
    return false
  }
  window.location.assign(url)
  return true
}
