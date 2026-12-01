import { defineComponent, h, reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import TVCalendarView from './TVCalendarView.vue'
import type { TVCalendarWeeklyData } from '@/types/api'
import { getGlobalTVCalendar } from '@/api/console'
import { syncTVCalendar } from '@/api/admin'

vi.mock('@/api/console', () => ({
  getGlobalTVCalendar: vi.fn(),
}))

vi.mock('@/api/admin', () => ({
  syncTVCalendar: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: {
    info: vi.fn(),
    success: vi.fn(),
    warning: vi.fn(),
    error: vi.fn(),
  },
}))

const authStoreState = reactive({
  isAdmin: true,
})

vi.mock('@/store/auth', () => ({
  useAuthStore: vi.fn(() => ({
    get isAdmin() {
      return authStoreState.isAdmin
    },
  })),
}))

const ElDatePickerStub = defineComponent({
  props: {
    modelValue: { type: String, default: '' },
  },
  emits: ['update:modelValue', 'change'],
  setup(props, { emit }) {
    return () =>
      h('input', {
        'data-test': 'week-date-picker',
        value: props.modelValue,
        onInput: (event: Event) => {
          const next = (event.target as HTMLInputElement).value
          emit('update:modelValue', next)
          emit('change', next)
        },
      })
  },
})

const ElAlertStub = defineComponent({
  props: {
    title: { type: String, default: '' },
    description: { type: String, default: '' },
  },
  setup(props) {
    return () => h('div', { 'data-test': 'calendar-alert' }, `${props.title} ${props.description}`)
  },
})

const ElIconStub = defineComponent({
  setup(_, { slots }) {
    return () => h('span', slots.default?.())
  },
})

function buildWeeklyCalendarData(): TVCalendarWeeklyData {
  return {
    dateRange: '2026-12-01 ~ 2026-12-07',
    days: [
      {
        date: '2026-12-01',
        weekdayCn: '周二',
        isToday: true,
        items: [
          {
            tmdbId: '101',
            showName: '三体',
            season: 1,
            episode: '3',
            episodeName: '射手与农场主',
            airDate: '2026-12-01',
            posterUrl: '',
            status: 'today',
          },
          {
            tmdbId: '102',
            showName: '漫长的季节',
            season: 1,
            episode: '6',
            episodeName: '响亮',
            airDate: '2026-12-01',
            posterUrl: '',
            status: 'ready',
          },
        ],
      },
      {
        date: '2026-12-02',
        weekdayCn: '周三',
        isToday: false,
        items: [],
      },
      {
        date: '2026-12-03',
        weekdayCn: '周四',
        isToday: false,
        items: [
          {
            tmdbId: '103',
            showName: '繁花',
            season: 1,
            episode: '8',
            episodeName: '',
            airDate: '2026-12-03',
            posterUrl: '',
            status: 'missing',
          },
        ],
      },
    ],
  }
}

function mountView() {
  return mount(TVCalendarView, {
    global: {
      stubs: {
        'el-date-picker': ElDatePickerStub,
        'el-alert': ElAlertStub,
        'el-icon': ElIconStub,
      },
    },
  })
}

describe('TVCalendarView', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    authStoreState.isAdmin = true
  })

  it('紧凑页头展示本周汇总与状态筛选计数，并在同周切换筛选时保留全量状态分布', async () => {
    const fullData = buildWeeklyCalendarData()
    const readyOnlyData: TVCalendarWeeklyData = {
      dateRange: fullData.dateRange,
      days: fullData.days.map((day) => ({
        ...day,
        items: day.items.filter((item) => item.status === 'ready'),
      })),
    }

    vi.mocked(getGlobalTVCalendar)
      .mockResolvedValueOnce({ data: fullData } as any)
      .mockResolvedValueOnce({ data: readyOnlyData } as any)

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('本周 3 集 · 2 天有更')

    const chips = wrapper.findAll('.tv-status-chip')
    expect(chips.map((chip) => chip.text().replace(/\s+/g, ''))).toEqual([
      '全部3',
      '今日播出1',
      '已入库1',
      '缺失1',
      '待播0',
    ])

    await chips[2].trigger('click')
    await flushPromises()

    expect(vi.mocked(getGlobalTVCalendar)).toHaveBeenLastCalledWith(
      expect.objectContaining({ status: 'ready' }),
    )
    expect(wrapper.findAll('.tv-status-chip').map((chip) => chip.text().replace(/\s+/g, ''))).toEqual([
      '全部3',
      '今日播出1',
      '已入库1',
      '缺失1',
      '待播0',
    ])
  })

  it('无更新日折叠为紧凑单行，今天有更行显示今天与集数且卡片底部不再重复日期', async () => {
    vi.mocked(getGlobalTVCalendar).mockResolvedValueOnce({
      data: buildWeeklyCalendarData(),
    } as any)

    const wrapper = mountView()
    await flushPromises()

    const rows = wrapper.findAll('article.tv-day-row')
    expect(rows).toHaveLength(3)

    expect(rows[0].classes()).toContain('tv-day-row-today')
    expect(rows[0].text()).toContain('今天 · 2 集')

    expect(rows[1].classes()).toContain('tv-day-row-compact')
    expect(rows[1].text()).toContain('当日无更新')

    const cards = wrapper.findAll('.tv-mini-card')
    expect(cards).toHaveLength(3)
    expect(cards[0].text()).toContain('三体')
    expect(cards[0].text()).toContain('射手与农场主')
    expect(cards[0].text()).not.toContain('2026-12-01')
  })

  it('仅管理员显示手动同步按钮', async () => {
    vi.mocked(getGlobalTVCalendar).mockResolvedValue({
      data: buildWeeklyCalendarData(),
    } as any)
    vi.mocked(syncTVCalendar).mockResolvedValue({ data: { message: 'ok' } } as any)

    authStoreState.isAdmin = true
    const adminWrapper = mountView()
    await flushPromises()
    expect(adminWrapper.text()).toContain('手动同步')

    authStoreState.isAdmin = false
    const userWrapper = mountView()
    await flushPromises()
    expect(userWrapper.text()).not.toContain('手动同步')
  })
})
