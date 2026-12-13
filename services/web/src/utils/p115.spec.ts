import { describe, expect, it } from 'vitest'

import type { P115Account } from '@/types/api'
import {
  buildP115PlaybackAccountOptions,
  cleanupCapacityInputValue,
  detectP115CookieAppType,
  formatCleanupCapacityUsage,
  formatLastCleanup,
  parseCleanupCapacityInput,
} from './p115'

describe('detectP115CookieAppType', () => {
  it.each([
    ['UID=100_A1_1700000000; CID=fake', 'web'],
    ['UID=100_D1_1700000000', 'ios'],
    ['UID=100_D2_1700000000', 'bios'],
    ['UID=100_D3_1700000000', '115ios'],
    ['CID=fake; UID=100_F1_1700000000; SEID=fake', 'android'],
    ['UID=100_F2_1700000000', 'bandroid'],
    ['UID=100_F3_1700000000', '115android'],
    ['UID=100_H1_1700000000', 'ipad'],
    ['UID=100_H2_1700000000', 'bipad'],
    ['UID=100_H3_1700000000', '115ipad'],
    ['UID=100_I1_1700000000', 'tv'],
    ['UID=100_I2_1700000000', 'apple_tv'],
    ['UID=100_M1_1700000000', 'qandroid'],
    ['UID=100_N1_1700000000', 'qios'],
    ['UID=100_O1_1700000000', 'qipad'],
    ['UID=100_P1_1700000000', 'os_windows'],
    ['UID=100_P2_1700000000', 'os_mac'],
    ['UID=100_P3_1700000000', 'os_linux'],
    ['UID=100_R1_1700000000', 'wechatmini'],
    ['UID=100_R2_1700000000', 'alipaymini'],
    ['UID=100_S1_1700000000', 'harmony'],
    ['UID=100_f1_1700000000', 'android'],
  ])('从 UID 的 ssoent 识别客户端类型', (cookie, expected) => {
    expect(detectP115CookieAppType(cookie)).toBe(expected)
  })

  it.each([
    'UID=100_A2_1700000000',
    'UID=100',
    'UID=100__1700000000',
    'UID=100_A1_1700000000; UID=200_F1_1700000000',
    'CID=fake; SEID=fake',
  ])('未知或不完整 Cookie 不伪造客户端类型', (cookie) => {
    expect(detectP115CookieAppType(cookie)).toBeNull()
  })
})

describe('parseCleanupCapacityInput', () => {
  it('留空（含空白）表示清除上限', () => {
    expect(parseCleanupCapacityInput('')).toEqual({ ok: true, value: null })
    expect(parseCleanupCapacityInput('  ')).toEqual({ ok: true, value: null })
  })

  it('接受 200 到 1000000 之间的整数', () => {
    expect(parseCleanupCapacityInput('200')).toEqual({ ok: true, value: 200 })
    expect(parseCleanupCapacityInput(' 1000000 ')).toEqual({ ok: true, value: 1000000 })
  })

  it.each(['199', '0', '-300', '200.5', '2e3', 'abc'])('拒绝非法值 %s', (raw) => {
    expect(parseCleanupCapacityInput(raw)).toEqual({ ok: false, message: '容量上限必须留空或不小于 200GB' })
  })

  it('拒绝超过后端上限的值', () => {
    expect(parseCleanupCapacityInput('1000001')).toEqual({ ok: false, message: '容量上限不能超过 1000000GB' })
  })
})

describe('容量展示', () => {
  it('回填输入值，未设置时为空串', () => {
    expect(cleanupCapacityInputValue(500)).toBe('500')
    expect(cleanupCapacityInputValue(undefined)).toBe('')
  })

  it('按 1024 进制展示占用，区分未设置上限与占用缺失', () => {
    expect(formatCleanupCapacityUsage(150 * 1024 ** 3, 500)).toBe('转存占用 150.00 GB / 上限 500 GB')
    expect(formatCleanupCapacityUsage(0, undefined)).toBe('转存占用 0 B / 上限 不清理')
    expect(formatCleanupCapacityUsage(undefined, 300)).toBe('转存占用 - / 上限 300 GB')
  })

  it('从未清理时不生成上次清理摘要', () => {
    expect(formatLastCleanup(undefined, undefined)).toBe('')
    expect(formatLastCleanup('2026-12-09T04:00:00+08:00', 3)).toMatch(/^上次清理 .+ · 删除 3 个文件$/)
    expect(formatLastCleanup('2026-12-09T04:00:00+08:00', undefined)).toMatch(/删除 0 个文件$/)
  })
})

describe('buildP115PlaybackAccountOptions', () => {
  const account = (overrides: Partial<P115Account>): P115Account => ({
    id: 'p115_a',
    role: 'playback',
    alias: '播放小号 A',
    authMode: 'legacy_cookie',
    appType: 'web',
    userAgent: 'Ember Test',
    status: 'active',
    enabled: true,
    createdAt: '2026-08-18T00:00:00Z',
    updatedAt: '2026-08-18T00:00:00Z',
    ...overrides,
  })

  it('只列已启用的播放账号，非有效状态在别名后标注', () => {
    expect(buildP115PlaybackAccountOptions([
      account({}),
      account({ id: 'p115_b', alias: '播放小号 B', status: 'expired' }),
      account({ id: 'p115_off', alias: '停用小号', enabled: false }),
      account({ id: 'p115_source', role: 'source' }),
    ])).toEqual([
      { id: 'p115_a', label: '播放小号 A' },
      { id: 'p115_b', label: '播放小号 B（已失效）' },
    ])
  })

  it('同名账号附加尾号，尾号也相同时显示完整 ID，停用标记仍可见', () => {
    expect(buildP115PlaybackAccountOptions([
      account({ id: 'a_123456' }),
      account({ id: 'b_123456' }),
      account({ id: 'c_654321', enabled: false }),
    ], { id: 'c_654321', alias: '播放小号 A' })).toEqual([
      { id: 'a_123456', label: '播放小号 A · a_123456' },
      { id: 'b_123456', label: '播放小号 A · b_123456' },
      { id: 'c_654321', label: '播放小号 A · 654321（已停用）' },
    ])
  })

  it('当前绑定已在选项中时不重复追加', () => {
    expect(buildP115PlaybackAccountOptions([account({})], { id: 'p115_a', alias: '播放小号 A' }))
      .toEqual([{ id: 'p115_a', label: '播放小号 A' }])
  })

  it('当前绑定不在列表中时用别名补一项，缺少别名时退回账号 ID', () => {
    expect(buildP115PlaybackAccountOptions([], { id: 'p115_gone', alias: '旧小号' }))
      .toEqual([{ id: 'p115_gone', label: '旧小号' }])
    expect(buildP115PlaybackAccountOptions([], { id: 'p115_gone' }))
      .toEqual([{ id: 'p115_gone', label: 'p115_gone' }])
    expect(buildP115PlaybackAccountOptions([], { id: '', alias: '' })).toEqual([])
  })
})
