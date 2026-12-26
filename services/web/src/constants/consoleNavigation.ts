import type { Component } from 'vue'
import {
  Calendar,
  Files,
  Upload,
  Coin,
  Clock,
  CollectionTag,
  CreditCard,
  DataLine,
  Document,
  Film,
  Goods,
  Histogram,
  Iphone,
  Key,
  Monitor,
  Odometer,
  Setting,
  ShoppingCart,
  Ticket,
  Trophy,
  User,
  UserFilled,
  Van,
  VideoPlay,
  Warning,
} from '@element-plus/icons-vue'

/**
 * 控制台导航单一数据源：侧边栏、顶栏面包屑和 Ctrl+K 快速跳转共用。
 *
 * 分区规则：
 * - personal（我的）：所有登录用户可见；`exactRole: 'user'` 的条目只给普通用户（管理员没有个人续费）
 * - admin（管理）：超级管理员可见全部，运营按权限开放指定条目
 */

export type ConsoleSectionKey = 'personal' | 'admin'

export interface ConsoleNavItem {
  permission?: string
  title: string
  path: string
  icon: Component
  /** 仅该角色可见；不设置表示分区内所有人可见 */
  exactRole?: 'user'
}

export interface ConsoleNavGroup {
  /** 分组标题；为空表示不显示组标题 */
  title?: string
  items: ConsoleNavItem[]
}

export interface ConsoleNavSection {
  key: ConsoleSectionKey
  title: string
  adminOnly: boolean
  groups: ConsoleNavGroup[]
}

/** 只出现在快速跳转里的中心页子 tab，不占侧边栏位置 */
export interface ConsoleShortcut {
  exactRole?: 'user'
  permission?: string
  title: string
  /** 所属页面，用于在列表里区分同名条目 */
  parent: string
  to: string
  icon: Component
  section: ConsoleSectionKey
}

export const consoleNavSections: ConsoleNavSection[] = [
  {
    key: 'personal',
    title: '我的',
    adminOnly: false,
    groups: [
      {
        items: [
          { title: '概览', path: '/console/dashboard', icon: Odometer },
          { title: '账号中心', path: '/console/account', icon: UserFilled },
          { title: '我的画像', path: '/console/profile-analytics', icon: Histogram },
        ],
      },
      {
        title: '观影',
        items: [
          { title: '订阅管理', path: '/console/subscriptions', icon: VideoPlay },
          { title: '追剧日历', path: '/console/tv-calendar', icon: Calendar },
          { title: '播放排行榜', path: '/console/rankings', icon: Trophy },
          { title: '播放记录', path: '/console/my-playback', icon: Clock },
        ],
      },
      {
        items: [
          { title: '积分中心', path: '/console/resource-submissions', icon: Coin, exactRole: 'user' },
          { title: '续费中心', path: '/console/renewal', icon: ShoppingCart, exactRole: 'user' },
        ],
      },
    ],
  },
  {
    key: 'admin',
    title: '管理',
    adminOnly: true,
    groups: [
      {
        title: '运营',
        items: [
          { title: '用户中心', permission: 'user.read', path: '/console/users', icon: User },
          { title: '计费中心', permission: 'billing.plan.read', path: '/console/billing', icon: Ticket },
          { title: '播放中心', path: '/console/playback', icon: DataLine },
        ],
      },
      {
        title: '媒体',
        items: [
          { title: '投稿管理', permission: 'submission.review', path: '/console/submission-review', icon: Files },
          { title: '媒体质量', permission: 'mediaQuality.read', path: '/console/media-quality', icon: Film },
          { title: '缺集管理', permission: 'mediaGap.read', path: '/console/media-gaps', icon: Warning },
        ],
      },
      {
        title: '系统',
        items: [
          { title: '设备管理', permission: 'device.read', path: '/console/devices', icon: Iphone },
          { title: '115 车位', permission: 'p115Seat.read', path: '/console/p115-seats', icon: Van },
          { title: '115 账号', path: '/console/p115-accounts', icon: Key },
          { title: 'Telegram 群管', permission: 'telegram.verification.read', path: '/console/telegram-moderation', icon: Document },
          { title: '操作审计', path: '/console/operation-logs', icon: Document },
          { title: '系统设置', path: '/console/settings', icon: Setting },
        ],
      },
    ],
  },
]

export const consoleShortcuts: ConsoleShortcut[] = [
  { title: '资源投稿', exactRole: 'user', parent: '积分中心', to: '/console/resource-submissions?tab=submissions', icon: Upload, section: 'personal' },
  { title: '隐藏库兑换', exactRole: 'user', parent: '积分中心', to: '/console/resource-submissions?tab=libraries', icon: Ticket, section: 'personal' },
  { title: '隐藏库管理', parent: '投稿管理', to: '/console/submission-review?tab=libraries', icon: Film, section: 'admin' },
  { title: '兑换记录', parent: '投稿管理', to: '/console/submission-review?tab=grants', icon: Document, section: 'admin' },
  { title: '积分明细', exactRole: 'user', parent: '积分中心', to: '/console/resource-submissions?tab=points', icon: Coin, section: 'personal' },
  { title: '积分管理', permission: 'submission.review', parent: '投稿管理', to: '/console/submission-review?tab=points', icon: Coin, section: 'admin' },
  { title: '付费方案', permission: 'billing.plan.read', parent: '计费中心', to: '/console/billing?tab=plans', icon: Goods, section: 'admin' },
  { title: '支付记录', parent: '计费中心', to: '/console/billing?tab=payments', icon: CreditCard, section: 'admin' },
  { title: '兑换码', permission: 'billing.code.read', parent: '计费中心', to: '/console/billing?tab=codes', icon: Ticket, section: 'admin' },
  { title: '兑换记录', permission: 'billing.redemption.lookup', parent: '计费中心', to: '/console/billing?tab=history', icon: Document, section: 'admin' },
  { title: '套餐分组', permission: 'billing.group.read', parent: '计费中心', to: '/console/billing?tab=groups', icon: CollectionTag, section: 'admin' },
  { title: '实时会话', parent: '播放中心', to: '/console/playback?tab=sessions', icon: Monitor, section: 'admin' },
  { title: '用户画像', parent: '播放中心', to: '/console/playback?tab=profiles', icon: DataLine, section: 'admin' },
  { title: '播放历史', parent: '播放中心', to: '/console/playback?tab=history', icon: Document, section: 'admin' },
  { title: '转存任务', parent: '115 账号', to: '/console/p115-accounts?tab=transfers', icon: Document, section: 'admin' },
  { title: '入群设置', parent: 'Telegram 群管', to: '/console/telegram-moderation?tab=settings', icon: Setting, section: 'admin' },
  { title: '关键词回复', permission: 'telegram.keyword.manage', parent: 'Telegram 群管', to: '/console/telegram-moderation?tab=keywords', icon: Document, section: 'admin' },
  { title: '验证记录', permission: 'telegram.verification.read', parent: 'Telegram 群管', to: '/console/telegram-moderation?tab=verifications', icon: Document, section: 'admin' },
  { title: '封禁名单', permission: 'telegram.ban.manage', parent: 'Telegram 群管', to: '/console/telegram-moderation?tab=bans', icon: Warning, section: 'admin' },
  { title: '新建订阅', parent: '订阅管理', to: '/console/subscriptions/new', icon: VideoPlay, section: 'personal' },
]

export interface NavViewer {
  can?: (permission: string) => boolean
  isAdmin: boolean
  role: string | null | undefined
}

const canManage = (viewer: NavViewer, permission?: string) =>
  viewer.isAdmin || (!!permission && viewer.can?.(permission) === true)

/** 按当前身份过滤后的导航分区：去掉无权限分区、无权限条目和变空的分组 */
export function visibleNavSections(viewer: NavViewer): ConsoleNavSection[] {
  return consoleNavSections
    .map((section) => ({
      ...section,
      groups: section.groups
        .map((group) => ({
          ...group,
          items: group.items.filter((item) => section.adminOnly
            ? canManage(viewer, item.permission)
            : !item.exactRole || viewer.role === item.exactRole),
        }))
        .filter((group) => group.items.length > 0),
    }))
    .filter((section) => section.groups.length > 0)
}

/** 按身份过滤后的快速跳转附加条目 */
export function visibleShortcuts(viewer: NavViewer): ConsoleShortcut[] {
  return consoleShortcuts.filter((shortcut) => shortcut.section === 'personal'
    ? !shortcut.exactRole || viewer.role === shortcut.exactRole
    : canManage(viewer, shortcut.permission))
}

/** 路径是否落在导航条目下（自身或子路径） */
export const isNavPathActive = (currentPath: string, itemPath: string) =>
  currentPath === itemPath || currentPath.startsWith(`${itemPath}/`)

export interface NavMatch {
  section: ConsoleNavSection
  item: ConsoleNavItem
}

/**
 * 找到当前路径所属的导航条目，用于高亮、面包屑和默认分区。
 * 详情页（如 /console/playback/users/:id）按最长前缀归到父级条目。
 */
export function matchNavItem(currentPath: string): NavMatch | null {
  let best: NavMatch | null = null
  for (const section of consoleNavSections) {
    for (const group of section.groups) {
      for (const item of group.items) {
        if (!isNavPathActive(currentPath, item.path)) continue
        if (!best || item.path.length > best.item.path.length) {
          best = { section, item }
        }
      }
    }
  }
  return best
}
