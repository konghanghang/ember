import { describe, expect, it } from 'vitest'

import type { AdminConfigItem } from '../../types/api.js'
import { buildTelegramGroupSettingsSections, buildViewGroups } from './settings-center.layout.js'

function createItem(key: string, overrides: Partial<AdminConfigItem> = {}): AdminConfigItem {
  return {
    key,
    group: 'notification',
    groupLabel: '通知与 Bot',
    label: key,
    description: '',
    type: 'string',
    multiline: false,
    editable: true,
    sensitive: false,
    restartRequired: false,
    allowEmpty: false,
    emptyValueMode: 'not_allowed',
    missingValueLevel: 'none',
    source: 'default',
    hasValue: true,
    value: '',
    ...overrides,
  }
}

const GROUP_SETTING_KEYS = [
  'telegram_group_verify_enabled',
  'telegram_group_verify_timeout_seconds',
  'telegram_group_verify_timeout_action',
  'telegram_group_verify_ban_seconds',
  'telegram_group_verify_skip_premium',
  'telegram_welcome_message_template',
  'notify_group_link',
]

const ACCESS_KEYS = [
  'BOT_NOTIFY_URL',
  'TELEGRAM_BOT_USERNAME',
  'TELEGRAM_ADMIN_CHAT_ID',
  'telegram_approval_admin_ids',
  'TELEGRAM_GROUP_CHAT_ID',
  'TELEGRAM_MINI_APP_ENABLED',
  'TELEGRAM_MINI_APP_URL',
]

describe('settings-center layout', () => {
  it('投稿参数独立于注册设置，仅在配置可见时显示', () => {
    const keys = ['RESOURCE_SUBMISSION_ENABLED', 'RESOURCE_SUBMISSION_DAILY_LIMIT', 'RESOURCE_SUBMISSION_DEFAULT_POINTS', 'RESOURCE_SUBMISSION_BONUS_LIMIT', 'RESOURCE_SUBMISSION_RECEIVE_DIR', 'HIDDEN_LIBRARY_DURATION_DAYS', 'HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS']
    const registration = createItem('registration_mode', { group: 'business' })
    const groups = buildViewGroups([registration, ...keys.map(key => createItem(key, { group: 'business' }))])
    expect(groups.find(g => g.label === '资源投稿')?.items.map(i => i.key)).toEqual(keys)
    expect(groups.find(g => g.key === 'registration')?.items).toEqual([registration])
    expect(buildViewGroups([registration]).some(g => g.label === '资源投稿')).toBe(false)
  })

  it('设置中心 Telegram 接入只保留接入类配置，群运营配置不会按 notification 兜底回落', () => {
    const items = [...ACCESS_KEYS, ...GROUP_SETTING_KEYS].map(key => createItem(key))

    const groups = buildViewGroups(items)
    const telegram = groups.find(group => group.key === 'telegram-bot')

    expect(telegram?.label).toBe('Telegram 接入')
    expect(telegram?.subSections.map(section => section.title)).toEqual([
      'Bot 连接与身份',
      '群组绑定',
      'Telegram Mini App',
    ])
    const visibleKeys = groups.flatMap(group => group.items.map(item => item.key))
    expect(visibleKeys.sort()).toEqual([...ACCESS_KEYS].sort())
  })

  it('群管入群设置按验证与欢迎语分区，缺失项跳过、整区缺失不返回', () => {
    const items = [...ACCESS_KEYS, ...GROUP_SETTING_KEYS].map(key => createItem(key))

    const sections = buildTelegramGroupSettingsSections(items)

    expect(sections.map(section => [section.title, section.items.map(item => item.key)])).toEqual([
      ['入群验证', GROUP_SETTING_KEYS.slice(0, 5)],
      ['欢迎语', ['telegram_welcome_message_template', 'notify_group_link']],
    ])

    const verifyOnly = buildTelegramGroupSettingsSections([createItem('telegram_group_verify_enabled')])
    expect(verifyOnly.map(section => section.id)).toEqual(['group-verify'])
    expect(buildTelegramGroupSettingsSections([])).toEqual([])
  })
})
