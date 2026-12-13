import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  extractInitDataFromHash,
  getTelegramWebAppInitData,
  getTelegramWebAppUserId,
  isTelegramMiniApp,
  openExternalLink
} from './telegram-webapp'

describe('telegram-webapp utils', () => {
  beforeEach(() => {
    window.sessionStorage.clear()
    delete window.Telegram
    window.history.replaceState(null, '', '/login')
  })

  afterEach(() => {
    window.sessionStorage.clear()
    delete window.Telegram
    vi.restoreAllMocks()
  })

  it('普通浏览器不识别为 Mini App', () => {
    expect(isTelegramMiniApp()).toBe(false)
    expect(getTelegramWebAppInitData()).toBe('')
    expect(getTelegramWebAppUserId()).toBeNull()
  })

  it('从 URL hash 提取 initData 并持久化到 sessionStorage', () => {
    const raw = 'auth_date=1760000000&user=%7B%22id%22%3A949616049%2C%22username%22%3A%22ember%22%7D&hash=abc'
    expect(extractInitDataFromHash(`#tgWebAppData=${encodeURIComponent(raw)}&tgWebAppVersion=7.0`)).toBe(raw)

    window.history.replaceState(null, '', `/login#tgWebAppData=${encodeURIComponent(raw)}`)
    expect(isTelegramMiniApp()).toBe(true)
    expect(getTelegramWebAppInitData()).toBe(raw)
    expect(getTelegramWebAppUserId()).toBe(949616049)

    // 路由跳转清掉 hash 后仍能从 sessionStorage 读取
    window.history.replaceState(null, '', '/console/dashboard')
    expect(getTelegramWebAppInitData()).toBe(raw)
  })

  it('Mini App 内优先使用 Telegram.WebApp.openLink 打开外链', () => {
    const openLink = vi.fn()
    window.Telegram = {
      WebApp: {
        initData: 'auth_date=1760000000&user=%7B%22id%22%3A1001%7D&hash=xyz',
        openLink
      }
    }
    const leftPage = openExternalLink('https://checkout.stripe.com/c/pay/cs_test_123')
    expect(openLink).toHaveBeenCalledWith('https://checkout.stripe.com/c/pay/cs_test_123')
    expect(leftPage).toBe(false)
  })
})
