import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import TelegramLoginWidget from './TelegramLoginWidget.vue'

describe('TelegramLoginWidget', () => {
  it('mounts official widget script, maps callback payload to camelCase, and cleans up on unmount', () => {
    const wrapper = mount(TelegramLoginWidget, {
      props: {
        botUsername: '@ember_test_bot',
      },
    })

    const script = wrapper.element.querySelector('script')
    expect(script).not.toBeNull()
    expect(script?.getAttribute('src')).toBe('https://telegram.org/js/telegram-widget.js?22')
    expect(script?.getAttribute('data-telegram-login')).toBe('ember_test_bot')

    const onauthAttr = script?.getAttribute('data-onauth') ?? ''
    const match = onauthAttr.match(/^([a-zA-Z0-9_]+)\(user\)$/)
    expect(match).not.toBeNull()
    const callbackName = match![1]
    const globalCallback = (window as unknown as Record<string, (u: unknown) => void>)[callbackName]
    expect(typeof globalCallback).toBe('function')

    globalCallback({
      id: 123456,
      first_name: 'Alice',
      last_name: 'Smith',
      username: 'alice_tg',
      photo_url: 'https://t.me/i/userpic/alice.jpg',
      auth_date: 1764600000,
      hash: 'abcdef123456',
    })

    const authEvents = wrapper.emitted('auth')
    expect(authEvents).toHaveLength(1)
    expect(authEvents![0][0]).toEqual({
      id: 123456,
      firstName: 'Alice',
      lastName: 'Smith',
      username: 'alice_tg',
      photoUrl: 'https://t.me/i/userpic/alice.jpg',
      authDate: 1764600000,
      hash: 'abcdef123456',
    })

    wrapper.unmount()
    expect((window as unknown as Record<string, unknown>)[callbackName]).toBeUndefined()
  })

  it('emits error when widget script fails to load', () => {
    const wrapper = mount(TelegramLoginWidget, {
      props: {
        botUsername: 'ember_test_bot',
      },
    })

    const script = wrapper.element.querySelector('script')
    expect(script).not.toBeNull()
    script!.dispatchEvent(new Event('error'))

    const errorEvents = wrapper.emitted('error')
    expect(errorEvents).toHaveLength(1)
    expect(String(errorEvents![0][0])).toContain('账号密码登录')
    wrapper.unmount()
  })
})
