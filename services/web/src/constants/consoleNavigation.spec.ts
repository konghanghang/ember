import { describe, expect, it } from 'vitest'
import { matchNavItem, visibleNavSections, visibleShortcuts } from './consoleNavigation'

const paths = (sections: ReturnType<typeof visibleNavSections>) =>
  sections.flatMap((section) => section.groups.flatMap((group) => group.items.map((item) => item.path)))

describe('consoleNavigation', () => {
  it('普通用户只看到“我的”分区，且包含续费中心', () => {
    const sections = visibleNavSections({ isAdmin: false, role: 'user' })
    expect(sections.map((section) => section.key)).toEqual(['personal'])
    expect(paths(sections)).toContain('/console/renewal')
    expect(paths(sections)).not.toContain('/console/billing')
  })

  it('管理员看到“我的 / 管理”两个分区，个人分区不含续费中心', () => {
    const sections = visibleNavSections({ isAdmin: true, role: 'admin' })
    expect(sections.map((section) => section.key)).toEqual(['personal', 'admin'])
    expect(paths(sections)).not.toContain('/console/renewal')
    expect(paths(sections)).toContain('/console/billing')
  })

  it.each([
    ['普通用户', { isAdmin: false, role: 'user' }],
    ['管理员', { isAdmin: true, role: 'admin' }],
  ] as const)('%s的“我的 → 观影”分组在播放排行榜之后包含播放记录', (_, viewer) => {
    const personal = visibleNavSections(viewer).find((section) => section.key === 'personal')
    const group = personal?.groups.find((item) => item.title === '观影')
    const titles = group?.items.map((item) => item.title) ?? []
    expect(titles).toContain('播放记录')
    expect(titles.indexOf('播放记录')).toBe(titles.indexOf('播放排行榜') + 1)
    expect(group?.items.find((item) => item.title === '播放记录')?.path).toBe('/console/my-playback')
  })

  it('播放记录页不会被旧的播放历史书签路径误匹配', () => {
    expect(matchNavItem('/console/my-playback')?.item.title).toBe('播放记录')
    expect(matchNavItem('/console/playback-history')).toBeNull()
  })

  it('运营保留个人续费并按权限显示管理菜单和快捷入口', () => {
    const viewer = { role: 'user', isAdmin: false, can: (p: string) => ['user.read', 'playback.sessions.read', 'playback.history.lookup', 'billing.payment.lookup', 'billing.plan.read', 'billing.code.read', 'billing.redemption.lookup'].includes(p) }
    const items = paths(visibleNavSections(viewer))
    expect(items).toEqual(expect.arrayContaining(['/console/renewal', '/console/users', '/console/billing']))
    expect(items).toContain('/console/my-playback')
    expect(items).not.toContain('/console/playback')
    expect(items).not.toContain('/console/settings')
    expect(items).not.toContain('/console/operation-logs')
    expect(visibleShortcuts(viewer).filter(item => item.section === 'admin').map(item => item.title)).toEqual(['付费方案', '兑换码', '兑换记录'])
  })

  it('投稿按会员与审核权限分开，管理员不显示个人投稿', () => {
    const user = { isAdmin: false, role: 'user' }
    expect(paths(visibleNavSections(user))).toContain('/console/resource-submissions')
    expect(paths(visibleNavSections(user))).not.toContain('/console/submission-review')
    const admin = paths(visibleNavSections({ isAdmin: true, role: 'admin' }))
    expect(admin).toContain('/console/submission-review')
    expect(admin).not.toContain('/console/resource-submissions')
    expect(paths(visibleNavSections({ ...user, can: p => p === 'submission.review' }))).toEqual(
      expect.arrayContaining(['/console/resource-submissions', '/console/submission-review'])
    )
  })

  it('积分明细与积分管理快捷入口按会员身份及审核权限分别过滤', () => {
    const user = { isAdmin: false, role: 'user' }
    const links = (viewer: Parameters<typeof visibleShortcuts>[0]) => visibleShortcuts(viewer).map(x => x.to)
    expect(links(user)).toContain('/console/resource-submissions?tab=points')
    expect(links(user)).not.toContain('/console/submission-review?tab=points')
    expect(links({ isAdmin: true, role: 'admin' })).not.toContain('/console/resource-submissions?tab=points')
    expect(links({ ...user, can: key => key === 'submission.review' })).toContain('/console/submission-review?tab=points')
  })

  it('隐藏库设置及授权只供超级管理员，运营仍能使用个人兑换', () => {
    const operator = visibleShortcuts({ isAdmin: false, role: 'user', can: key => key === 'submission.review' }).map(x => x.to)
    const admin = visibleShortcuts({ isAdmin: true, role: 'admin' }).map(x => x.to)
    expect(operator).toContain('/console/resource-submissions?tab=libraries')
    expect(admin).not.toContain('/console/resource-submissions?tab=libraries')
    expect(admin).toContain('/console/subscriptions/new')
    for (const tab of ['libraries', 'grants']) {
      const path = '/console/submission-review?tab=' + tab
      expect(admin).toContain(path)
      expect(operator).not.toContain(path)
    }
  })

  it('车队权限只开放车位管理，不能查看系统 115 账号', () => {
    const viewer = { role: 'user', isAdmin: false, can: (p: string) => p === 'p115Seat.read' }
    const items = paths(visibleNavSections(viewer))
    expect(items).toContain('/console/p115-seats')
    expect(items).not.toContain('/console/p115-accounts')
    expect(paths(visibleNavSections({ ...viewer, can: () => false }))).not.toContain('/console/p115-seats')
  })

  it('过滤后不留下空分组', () => {
    const sections = visibleNavSections({ isAdmin: true, role: 'admin' })
    for (const section of sections) {
      for (const group of section.groups) {
        expect(group.items.length).toBeGreaterThan(0)
      }
    }
  })

  it('详情页按最长前缀归到父级条目', () => {
    expect(matchNavItem('/console/playback/users/42')?.item.path).toBe('/console/playback')
    expect(matchNavItem('/console/subscriptions/new')?.item.path).toBe('/console/subscriptions')
    expect(matchNavItem('/console/media-gaps')?.section.key).toBe('admin')
  })

  it('前缀相同但不是子路径时不误匹配', () => {
    expect(matchNavItem('/console/users-extra')).toBeNull()
  })

  it('普通用户的快速跳转不包含后台子页', () => {
    const shortcuts = visibleShortcuts({ isAdmin: false, role: 'user' })
    expect(shortcuts.every((shortcut) => shortcut.section === 'personal')).toBe(true)
  })

  it('管理员快速跳转包含 115 转存任务子页', () => {
    const shortcut = visibleShortcuts({ isAdmin: true, role: 'admin' }).find((item) => item.title === '转存任务')
    expect(shortcut?.to).toBe('/console/p115-accounts?tab=transfers')
    expect(shortcut?.parent).toBe('115 账号')
  })
})
