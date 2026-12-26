import type { AdminConfigItem } from '@/types/api'

export type SettingsViewGroupKey =
  | 'registration'
  | 'auth-security'
  | 'media-core'
  | 'gateway-p115'
  | 'submissions'
  | 'telegram-bot'
  | 'reminders'
  | 'payment'
  | 'email'
  | 'schedule'
  | 'deployment'

export interface ConfigSubSection {
  id: string
  title: string
  items: AdminConfigItem[]
}

export interface SettingsViewGroup {
  key: SettingsViewGroupKey
  label: string
  testTarget?: 'media' | 'email'
  items: AdminConfigItem[]
  subSections: ConfigSubSection[]
}

interface SubSectionRule {
  id: string
  title: string
  keys: string[]
}

interface ViewGroupRule {
  key: SettingsViewGroupKey
  label: string
  testTarget?: 'media' | 'email'
  fallbackBackendGroups?: string[]
  subSections: SubSectionRule[]
}

const VIEW_GROUP_RULES: ViewGroupRule[] = [
  {
    key: 'registration',
    label: '注册与门户',
    fallbackBackendGroups: ['business'],
    subSections: [
      {
        id: 'reg-account',
        title: '注册与账号',
        keys: ['registration_mode', 'default_trial_days', 'email_verification', 'registration_allowed_email_domains']
      },
      {
        id: 'reg-portal',
        title: '控制台入口',
        keys: ['console_account_links']
      }
    ]
  },
  {
    key: 'auth-security',
    label: '登录安全',
    subSections: [
      {
        id: 'sec-turnstile',
        title: 'Turnstile 人机校验',
        keys: ['turnstile_login_enabled', 'turnstile_site_key', 'turnstile_expected_hostname']
      },
      {
        id: 'sec-telegram-login',
        title: 'Telegram 一键登录',
        keys: ['TELEGRAM_LOGIN_ENABLED']
      }
    ]
  },
  {
    key: 'media-core',
    label: 'Emby 与片源',
    testTarget: 'media',
    fallbackBackendGroups: ['media'],
    subSections: [
      {
        id: 'media-emby',
        title: 'Emby 服务',
        keys: ['EMBY_URL', 'EMBY_API_KEY', 'NEXT_PUBLIC_EMBY_URL']
      },
      {
        id: 'media-discovery',
        title: 'TMDB 与 MoviePilot',
        keys: ['TMDB_API_KEY', 'MOVIEPILOT_URL', 'MOVIEPILOT_API_KEY']
      }
    ]
  },
  {
    key: 'gateway-p115',
    label: 'Gateway 与 115',
    subSections: [
      {
        id: 'gw-core',
        title: 'Playback Gateway',
        keys: ['PLAYBACK_GATEWAY_URL', 'PLAYBACK_GATEWAY_WEB_ENABLED']
      },
      {
        id: 'gw-p115',
        title: '115 转存策略与代理',
        keys: [
          'P115_TRANSFER_TRIGGER_MODE',
          'P115_COMPAT_USER_HOURLY_LIMIT',
          'P115_COMPAT_USER_DAILY_LIMIT',
          'P115_COMPAT_ACCOUNT_HOURLY_LIMIT',
          'P115_COMPAT_ACCOUNT_DAILY_LIMIT',
          'P115_PROXY_URL'
        ]
      }
    ]
  },
  {
    key: 'submissions',
    label: '资源投稿',
    subSections: [
      {
        id: 'submission-rules',
        title: '投稿与转存',
        keys: [
          'RESOURCE_SUBMISSION_ENABLED',
          'RESOURCE_SUBMISSION_DAILY_LIMIT',
          'RESOURCE_SUBMISSION_DEFAULT_POINTS',
          'RESOURCE_SUBMISSION_BONUS_LIMIT',
          'RESOURCE_SUBMISSION_RECEIVE_DIR'
        ]
      },
      {
        id: 'hidden-library',
        title: '隐藏库兑换',
        keys: ['HIDDEN_LIBRARY_DURATION_DAYS', 'HIDDEN_LIBRARY_EXPIRY_REMIND_DAYS']
      }
    ]
  },
  {
    key: 'telegram-bot',
    label: 'Telegram 接入',
    fallbackBackendGroups: ['notification'],
    subSections: [
      {
        id: 'bot-connection',
        title: 'Bot 连接与身份',
        keys: ['BOT_NOTIFY_URL', 'TELEGRAM_BOT_USERNAME', 'TELEGRAM_ADMIN_CHAT_ID', 'telegram_approval_admin_ids']
      },
      {
        id: 'bot-group',
        title: '群组绑定',
        keys: ['TELEGRAM_GROUP_CHAT_ID']
      },
      {
        id: 'bot-mini-app',
        title: 'Telegram Mini App',
        keys: ['TELEGRAM_MINI_APP_ENABLED', 'TELEGRAM_MINI_APP_URL']
      }
    ]
  },
  {
    key: 'reminders',
    label: '主动预警',
    subSections: [
      {
        id: 'rem-expiry',
        title: '到期预警',
        keys: ['TELEGRAM_EXPIRY_REMINDER_ENABLED', 'TELEGRAM_EXPIRY_REMINDER_DAYS']
      },
      {
        id: 'rem-retention',
        title: '保号临检提醒',
        keys: ['TELEGRAM_RETENTION_REMINDER_ENABLED', 'TELEGRAM_RETENTION_REMINDER_LEAD_DAYS']
      },
      {
        id: 'rem-schedule',
        title: '推送计划',
        keys: ['TELEGRAM_REMINDER_SCHEDULE']
      }
    ]
  },
  {
    key: 'payment',
    label: '支付',
    fallbackBackendGroups: ['payment'],
    subSections: [
      {
        id: 'pay-stripe',
        title: 'Stripe 密钥与回调',
        keys: ['STRIPE_SECRET_KEY', 'STRIPE_WEBHOOK_SECRET', 'STRIPE_SUCCESS_URL', 'STRIPE_CANCEL_URL']
      },
      {
        id: 'pay-methods',
        title: '支付方式',
        keys: ['stripe_allowed_payment_methods']
      }
    ]
  },
  {
    key: 'email',
    label: '邮件服务',
    testTarget: 'email',
    fallbackBackendGroups: ['email'],
    subSections: [
      {
        id: 'email-smtp',
        title: 'SMTP 连接',
        keys: ['SMTP_HOST', 'SMTP_PORT', 'SMTP_USERNAME', 'SMTP_PASSWORD', 'SMTP_FROM']
      },
      {
        id: 'email-limits',
        title: '验证码与限流',
        keys: ['EMAIL_CODE_EXPIRY_MINUTES', 'EMAIL_CODE_DAILY_LIMIT', 'EMAIL_CODE_IP_DAILY_LIMIT']
      }
    ]
  },
  {
    key: 'schedule',
    label: '任务调度',
    fallbackBackendGroups: ['schedule'],
    subSections: [
      {
        id: 'sched-global',
        title: '全局调度',
        keys: ['CRON_ENABLED', 'CRON_TIMEZONE']
      },
      {
        id: 'sched-jobs',
        title: '定时任务计划',
        keys: [
          'CRON_SCHEDULE',
          'WATCH_RETENTION_SCHEDULE',
          'RANKING_CRON_ENABLED',
          'RANKING_DAILY_SCHEDULE',
          'RANKING_WEEKLY_SCHEDULE',
          'TV_CALENDAR_STARTUP_SYNC_ENABLED',
          'TV_CALENDAR_SYNC_SCHEDULE'
        ]
      }
    ]
  },
  {
    key: 'deployment',
    label: '部署与密钥',
    fallbackBackendGroups: ['deployment'],
    subSections: [
      {
        id: 'deploy-runtime',
        title: '运行期日志',
        keys: ['LOG_LEVEL']
      }
    ]
  }
]

/**
 * 群运营配置由「Telegram 群管 → 入群设置」维护，设置中心不再展示。
 */
const TELEGRAM_GROUP_SETTINGS_RULES: SubSectionRule[] = [
  {
    id: 'group-verify',
    title: '入群验证',
    keys: [
      'telegram_group_verify_enabled',
      'telegram_group_verify_timeout_seconds',
      'telegram_group_verify_timeout_action',
      'telegram_group_verify_ban_seconds',
      'telegram_group_verify_skip_premium'
    ]
  },
  {
    id: 'group-welcome',
    title: '欢迎语',
    keys: ['telegram_welcome_message_template', 'notify_group_link']
  }
]

const TELEGRAM_GROUP_SETTINGS_KEYS = new Set(TELEGRAM_GROUP_SETTINGS_RULES.flatMap(rule => rule.keys))

/**
 * 从属配置映射：声明依赖上游开关/模式的子项，用于在父开关关闭时弱化并缩进展示。
 */
const DEPENDENT_ITEM_RULES: Record<string, { parentKey: string; expectedValue: boolean | string }> = {
  turnstile_site_key: { parentKey: 'turnstile_login_enabled', expectedValue: true },
  turnstile_expected_hostname: { parentKey: 'turnstile_login_enabled', expectedValue: true },
  P115_COMPAT_USER_HOURLY_LIMIT: { parentKey: 'P115_TRANSFER_TRIGGER_MODE', expectedValue: 'compatible' },
  P115_COMPAT_USER_DAILY_LIMIT: { parentKey: 'P115_TRANSFER_TRIGGER_MODE', expectedValue: 'compatible' },
  P115_COMPAT_ACCOUNT_HOURLY_LIMIT: { parentKey: 'P115_TRANSFER_TRIGGER_MODE', expectedValue: 'compatible' },
  P115_COMPAT_ACCOUNT_DAILY_LIMIT: { parentKey: 'P115_TRANSFER_TRIGGER_MODE', expectedValue: 'compatible' },
  RANKING_DAILY_SCHEDULE: { parentKey: 'RANKING_CRON_ENABLED', expectedValue: true },
  RANKING_WEEKLY_SCHEDULE: { parentKey: 'RANKING_CRON_ENABLED', expectedValue: true },
  TELEGRAM_EXPIRY_REMINDER_DAYS: { parentKey: 'TELEGRAM_EXPIRY_REMINDER_ENABLED', expectedValue: true },
  TELEGRAM_RETENTION_REMINDER_LEAD_DAYS: { parentKey: 'TELEGRAM_RETENTION_REMINDER_ENABLED', expectedValue: true },
  telegram_group_verify_timeout_seconds: { parentKey: 'telegram_group_verify_enabled', expectedValue: true },
  telegram_group_verify_timeout_action: { parentKey: 'telegram_group_verify_enabled', expectedValue: true },
  telegram_group_verify_ban_seconds: { parentKey: 'telegram_group_verify_enabled', expectedValue: true },
  telegram_group_verify_skip_premium: { parentKey: 'telegram_group_verify_enabled', expectedValue: true }
}

export const LOGIN_PROTECTION_AFFECTING_KEYS = new Set([
  'turnstile_login_enabled',
  'turnstile_site_key',
  'turnstile_expected_hostname',
  'TELEGRAM_LOGIN_ENABLED',
  'TELEGRAM_BOT_USERNAME'
])

/**
 * 将后端返回的配置列表映射为展示分组及组内子区块；
 * 群管维护的配置先行排除，其余未显式列入子区块的新配置按后端 group 兜底归入对应视图组，保证不丢项。
 */
export function buildViewGroups(allItems: AdminConfigItem[]): SettingsViewGroup[] {
  const items = allItems.filter(item => !TELEGRAM_GROUP_SETTINGS_KEYS.has(item.key))
  const itemByKey = new Map(items.map(item => [item.key, item]))
  const assignedKeys = new Set<string>()
  const groups: SettingsViewGroup[] = []

  const groupBuckets = new Map<SettingsViewGroupKey, {
    rule: ViewGroupRule
    subSections: ConfigSubSection[]
    items: AdminConfigItem[]
  }>()

  for (const rule of VIEW_GROUP_RULES) {
    const subSections: ConfigSubSection[] = []
    const groupItems: AdminConfigItem[] = []
    for (const sub of rule.subSections) {
      const matched = sub.keys
        .map(key => itemByKey.get(key))
        .filter((item): item is AdminConfigItem => Boolean(item))
      if (matched.length === 0) continue
      for (const item of matched) {
        assignedKeys.add(item.key)
        groupItems.push(item)
      }
      subSections.push({ id: sub.id, title: sub.title, items: matched })
    }
    groupBuckets.set(rule.key, { rule, subSections, items: groupItems })
  }

  // 未显式列出的项（含 deployment 只读项与未来新增配置）按后端 group 归入兜底视图组
  const backendGroupToViewKey = new Map<string, SettingsViewGroupKey>()
  for (const rule of VIEW_GROUP_RULES) {
    for (const bg of rule.fallbackBackendGroups || []) {
      backendGroupToViewKey.set(bg, rule.key)
    }
  }

  for (const item of items) {
    if (assignedKeys.has(item.key)) continue
    const targetKey = backendGroupToViewKey.get(item.group) ?? 'registration'
    const bucket = groupBuckets.get(targetKey)
    if (!bucket) continue
    bucket.items.push(item)
    // deployment 只读项由 SettingsView 专门以紧凑双列卡片渲染，不混入普通表单子区块
    if (targetKey === 'deployment' && !item.editable) {
      continue
    }
    let otherSub = bucket.subSections.find(s => s.id === `${targetKey}-other`)
    if (!otherSub) {
      otherSub = { id: `${targetKey}-other`, title: bucket.subSections.length === 0 ? '' : '其他配置', items: [] }
      bucket.subSections.push(otherSub)
    }
    otherSub.items.push(item)
  }

  for (const rule of VIEW_GROUP_RULES) {
    const bucket = groupBuckets.get(rule.key)
    if (!bucket || bucket.items.length === 0) continue
    groups.push({
      key: rule.key,
      label: rule.label,
      testTarget: rule.testTarget,
      items: bucket.items,
      subSections: bucket.subSections
    })
  }

  return groups
}

/** 按群管入群设置的固定分区挑出对应配置，缺失项跳过，整区缺失时不返回该分区。 */
export function buildTelegramGroupSettingsSections(items: AdminConfigItem[]): ConfigSubSection[] {
  const itemByKey = new Map(items.map(item => [item.key, item]))
  return TELEGRAM_GROUP_SETTINGS_RULES
    .map(rule => ({
      id: rule.id,
      title: rule.title,
      items: rule.keys
        .map(key => itemByKey.get(key))
        .filter((item): item is AdminConfigItem => Boolean(item))
    }))
    .filter(section => section.items.length > 0)
}

export function isDependentConfigItem(key: string): boolean {
  return key in DEPENDENT_ITEM_RULES
}

export function isDependentConfigDimmed(key: string, draftValues: Record<string, unknown>): boolean {
  const rule = DEPENDENT_ITEM_RULES[key]
  if (!rule) return false
  if (!(rule.parentKey in draftValues)) return false
  return draftValues[rule.parentKey] !== rule.expectedValue
}
