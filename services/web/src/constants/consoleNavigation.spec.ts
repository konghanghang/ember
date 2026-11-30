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
})
