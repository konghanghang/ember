import type { AdminConfigItem } from '@/types/api'

export type ConfigGroupKey =
  | 'business'
  | 'media'
  | 'email'
  | 'payment'
  | 'notification'
  | 'schedule'
  | 'deployment'

export interface ConfigSubSection {
  id: string
  title: string
  items: AdminConfigItem[]
}

interface SubSectionRule {
  id: string
  title: string
  keys: string[]
}

export const GROUP_ORDER: ConfigGroupKey[] = [
  'business',
  'media',
  'notification',
  'payment',
  'email',
  'schedule',
  'deployment'
]

const SUB_SECTION_RULES: Record<ConfigGroupKey, SubSectionRule[]> = {
  business: [
    {
      id: 'business-registration',
      title: '注册与账号',
      keys: ['registration_mode', 'default_trial_days', 'email_verification', 'registration_allowed_email_domains']
    },
    {
      id: 'business-security',
      title: '登录安全（Turnstile）',
      keys: ['turnstile_login_enabled', 'turnstile_site_key', 'turnstile_expected_hostname']
    },
    {
      id: 'business-console',
      title: '控制台入口',
      keys: ['console_account_links']
    }
  ],
  media: [
    {
      id: 'media-emby',
      title: 'Emby 服务',
      keys: ['EMBY_URL', 'EMBY_API_KEY', 'NEXT_PUBLIC_EMBY_URL']
    },
    {
      id: 'media-gateway',
      title: 'Playback Gateway 与 115 转存',
      keys: [
        'PLAYBACK_GATEWAY_URL',
        'PLAYBACK_GATEWAY_WEB_ENABLED',
        'P115_TRANSFER_TRIGGER_MODE',
        'P115_COMPAT_USER_HOURLY_LIMIT',
        'P115_COMPAT_USER_DAILY_LIMIT',
        'P115_COMPAT_ACCOUNT_HOURLY_LIMIT',
        'P115_COMPAT_ACCOUNT_DAILY_LIMIT',
        'P115_PROXY_URL'
      ]
    },
    {
      id: 'media-discovery',
      title: 'TMDB 与 MoviePilot',
      keys: ['TMDB_API_KEY', 'MOVIEPILOT_URL', 'MOVIEPILOT_API_KEY']
    }
  ],
  notification: [
    {
      id: 'notify-bot-core',
      title: 'Bot 连接与群组',
      keys: [
        'BOT_NOTIFY_URL',
        'TELEGRAM_ADMIN_CHAT_ID',
        'telegram_approval_admin_ids',
        'TELEGRAM_GROUP_CHAT_ID',
        'notify_group_link',
        'telegram_welcome_message_template'
      ]
    },
    {
      id: 'notify-login',
      title: '快捷绑定与一键登录',
      keys: ['TELEGRAM_BOT_USERNAME', 'TELEGRAM_LOGIN_ENABLED']
    },
    {
      id: 'notify-reminders',
      title: '主动预警提醒',
      keys: [
        'TELEGRAM_EXPIRY_REMINDER_ENABLED',
        'TELEGRAM_EXPIRY_REMINDER_DAYS',
        'TELEGRAM_RETENTION_REMINDER_ENABLED',
        'TELEGRAM_RETENTION_REMINDER_LEAD_DAYS',
        'TELEGRAM_REMINDER_SCHEDULE'
      ]
    }
  ],
  payment: [
    {
      id: 'payment-stripe',
      title: 'Stripe 密钥与回调',
      keys: ['STRIPE_SECRET_KEY', 'STRIPE_WEBHOOK_SECRET', 'STRIPE_SUCCESS_URL', 'STRIPE_CANCEL_URL']
    },
    {
      id: 'payment-methods',
      title: '支付方式',
      keys: ['stripe_allowed_payment_methods']
    }
  ],
  email: [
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
  ],
  schedule: [
    {
      id: 'schedule-global',
      title: '全局调度',
      keys: ['CRON_ENABLED', 'CRON_TIMEZONE']
    },
    {
      id: 'schedule-jobs',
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
  ],
  deployment: [
    {
      id: 'deployment-runtime',
      title: '运行期日志',
      keys: ['LOG_LEVEL']
    }
  ]
}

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
  TELEGRAM_RETENTION_REMINDER_LEAD_DAYS: { parentKey: 'TELEGRAM_RETENTION_REMINDER_ENABLED', expectedValue: true }
}

export const LOGIN_PROTECTION_AFFECTING_KEYS = new Set([
  'turnstile_login_enabled',
  'turnstile_site_key',
  'turnstile_expected_hostname',
  'TELEGRAM_LOGIN_ENABLED',
  'TELEGRAM_BOT_USERNAME'
])

/**
 * 将分组内配置按预定义子区块归类；未显式归类的新增配置自动进入「其他配置」兜底，不丢失任何项。
 */
export function buildGroupSubSections(groupKey: ConfigGroupKey, items: AdminConfigItem[]): ConfigSubSection[] {
  const rules = SUB_SECTION_RULES[groupKey] || []
  const itemByKey = new Map(items.map(item => [item.key, item]))
  const assigned = new Set<string>()
  const sections: ConfigSubSection[] = []

  for (const rule of rules) {
    const matched = rule.keys
      .map(key => itemByKey.get(key))
      .filter((item): item is AdminConfigItem => Boolean(item))
    if (matched.length === 0) continue
    for (const item of matched) {
      assigned.add(item.key)
    }
    sections.push({
      id: rule.id,
      title: rule.title,
      items: matched
    })
  }

  const remaining = items.filter(item => !assigned.has(item.key))
  if (remaining.length > 0) {
    sections.push({
      id: `${groupKey}-other`,
      title: sections.length === 0 ? '' : '其他配置',
      items: remaining
    })
  }

  return sections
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
