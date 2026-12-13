import { defineComponent, h, inject, provide, type PropType } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import P115TransferTasksPanel from './P115TransferTasksPanel.vue'
import { getP115TransferFailureSummary, getP115TransferTasks } from '@/api/admin'
import type { P115Account, P115TransferTask } from '@/types/api'

vi.mock('@/api/admin', () => ({
  getP115TransferTasks: vi.fn(),
  getP115TransferFailureSummary: vi.fn(),
}))

const ROW_KEY = Symbol('row')

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', [slots.titleSuffix?.(), slots.default?.(), slots.actions?.()])
  },
})

const emptyStateStub = defineComponent({
  props: { title: { type: String, default: '' } },
  setup(props) {
    return () => h('div', { 'data-test': 'empty-state' }, props.title)
  },
})

const selectFieldStub = defineComponent({
  props: {
    modelValue: { type: String, default: '' },
    label: { type: String, default: '' },
  },
  emits: ['update:modelValue'],
  setup(props, { emit, slots }) {
    return () => h('select', {
      'data-label': props.label,
      value: props.modelValue,
      onChange: (event: Event) => emit('update:modelValue', (event.target as HTMLSelectElement).value),
    }, [h('option', { value: '' }, '全部'), slots.default?.()])
  },
})

const optionStub = defineComponent({
  props: {
    label: { type: String, default: '' },
    value: { type: String, default: '' },
  },
  setup(props) {
    return () => h('option', { value: props.value }, props.label)
  },
})

const dateRangeStub = defineComponent({
  props: {
    modelValue: { type: Array as PropType<string[] | null>, default: null },
  },
  emits: ['update:modelValue'],
  setup(props, { emit }) {
    return () => h('input', {
      'data-test': 'date-range',
      value: props.modelValue?.join(',') ?? '',
      onInput: (event: Event) => {
        const value = (event.target as HTMLInputElement).value
        emit('update:modelValue', value ? value.split(',') : null)
      },
    })
  },
})

// 为每一行注入 row，再复用默认插槽渲染列，模拟 el-table 的作用域插槽。
const rowProvider = defineComponent({
  props: { row: { type: Object, required: true } },
  setup(props, { slots }) {
    provide(ROW_KEY, props.row)
    return () => h('tr', { 'data-test': 'task-row' }, slots.default?.())
  },
})

const tableCardStub = defineComponent({
  props: { data: { type: Array as PropType<Record<string, unknown>[]>, default: () => [] } },
  setup(props, { slots }) {
    return () => h('div', [
      h('table', props.data.map(row => h(rowProvider, { row }, () => slots.default?.()))),
      slots.pagination?.(),
    ])
  },
})

const tableColumnStub = defineComponent({
  props: {
    prop: { type: String, default: '' },
    label: { type: String, default: '' },
  },
  setup(props, { slots }) {
    const row = inject<Record<string, unknown>>(ROW_KEY, {})
    return () => h('td', { 'data-label': props.label }, slots.default
      ? slots.default({ row })
      : String(row[props.prop] ?? ''))
  },
})

const paginationStub = defineComponent({
  props: {
    currentPage: { type: Number, default: 1 },
    pageSize: { type: Number, default: 20 },
  },
  emits: ['current-change', 'size-change'],
  setup(props, { emit }) {
    return () => h('div', { 'data-test': 'pagination', 'data-page': String(props.currentPage), 'data-size': String(props.pageSize) }, [
      h('button', { type: 'button', 'data-test': 'page-3', onClick: () => emit('current-change', 3) }, 'page-3'),
      h('button', { type: 'button', 'data-test': 'size-50', onClick: () => emit('size-change', 50) }, 'size-50'),
    ])
  },
})

function account(overrides: Partial<P115Account>): P115Account {
  return {
    id: 'p115_source',
    role: 'source',
    alias: '源账号A',
    authMode: 'legacy_cookie',
    appType: 'web',
    userAgent: 'Ember Test',
    status: 'active',
    enabled: true,
    createdAt: '2026-08-18T00:00:00Z',
    updatedAt: '2026-08-18T00:00:00Z',
    ...overrides,
  }
}

function task(overrides: Partial<P115TransferTask> = {}): P115TransferTask {
  return {
    id: 'task-1',
    sourceAccountId: 'p115_source',
    sourceAccountAlias: '源账号A',
    playbackAccountId: 'p115_playback',
    playbackAccountAlias: '播放账号B',
    fileName: 'Movie.2026.mkv',
    size: 5.5 * 1024 ** 3,
    status: 'failed',
    attemptCount: 3,
    lastErrorCode: 'provider_rate_limited',
    startedAt: '2026-12-01T10:00:00Z',
    ...overrides,
  }
}

const accounts = [
  account({}),
  account({ id: 'p115_playback', role: 'playback', alias: '播放账号B' }),
]

function mountPanel() {
  return mount(P115TransferTasksPanel, {
    props: { accounts },
    global: {
      directives: {
        loading: { mounted() {}, updated() {} },
      },
      stubs: {
        EmberPageHeaderCard: passthroughStub,
        EmberFilterPanel: passthroughStub,
        EmberEmptyStateCard: emptyStateStub,
        EmberSelectField: selectFieldStub,
        EmberDateRangeField: dateRangeStub,
        EmberTableCard: tableCardStub,
        'el-option': optionStub,
        'el-table-column': tableColumnStub,
        'el-pagination': paginationStub,
        'el-icon': passthroughStub,
      },
    },
  })
}

function findButton(wrapper: ReturnType<typeof mountPanel>, label: string) {
  const button = wrapper.findAll('button').find(item => item.text().includes(label))
  expect(button, `未找到按钮: ${label}`).toBeTruthy()
  return button!
}

describe('P115TransferTasksPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getP115TransferTasks).mockResolvedValue({
      data: [
        task({ userId: 'user-1', username: 'viewer' }),
        task({
          id: 'task-2',
          userId: 'deleted-user',
          fileName: 'Episode.S01E01.mp4',
          size: 700 * 1024 ** 2,
          status: 'succeeded',
          attemptCount: 1,
          lastErrorCode: undefined,
          completedAt: '2026-12-01T10:05:00Z',
        }),
        task({ id: 'task-3', status: 'challenging', lastErrorCode: undefined }),
      ],
      total: 3,
      page: 1,
      pageSize: 20,
    })
    vi.mocked(getP115TransferFailureSummary).mockResolvedValue({
      data: [
        { code: 'provider_rate_limited', count: 8 },
        { code: 'credential_rejected', count: 2 },
      ],
    })
  })

  it('首次加载按默认分页请求列表和失败分布', async () => {
    mountPanel()
    await flushPromises()

    expect(getP115TransferTasks).toHaveBeenCalledWith({ page: 1, pageSize: 20 })
    expect(getP115TransferFailureSummary).toHaveBeenCalledWith({})
  })

  it('账号下拉按角色区分播放账号与源账号', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    const playbackOptions = wrapper.get('select[data-label="播放账号"]').findAll('option').map(item => item.text())
    const sourceOptions = wrapper.get('select[data-label="源账号"]').findAll('option').map(item => item.text())
    expect(playbackOptions).toEqual(['全部', '播放账号B'])
    expect(sourceOptions).toEqual(['全部', '源账号A'])
  })

  it('查询时透传用户名、状态、账号与日期，并让列表与失败分布使用同一筛选', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    await wrapper.get('select[data-label="状态"]').setValue('failed')
    await wrapper.get('input[aria-label="转存用户"]').setValue('  Viewer  ')
    await wrapper.get('select[data-label="播放账号"]').setValue('p115_playback')
    await wrapper.get('select[data-label="源账号"]').setValue('p115_source')
    await wrapper.get('[data-test="date-range"]').setValue('2026-12-01,2026-12-07')
    await findButton(wrapper, '查询').trigger('click')
    await flushPromises()

    const filter = {
      username: 'Viewer',
      status: 'failed',
      playbackAccountId: 'p115_playback',
      sourceAccountId: 'p115_source',
      startDate: '2026-12-01',
      endDate: '2026-12-07',
    }
    expect(getP115TransferTasks).toHaveBeenLastCalledWith({ ...filter, page: 1, pageSize: 20 })
    expect(getP115TransferFailureSummary).toHaveBeenLastCalledWith(filter)
  })

  it('翻页沿用已生效筛选且不重复请求失败分布，未点查询的改动不生效', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    await wrapper.get('select[data-label="状态"]').setValue('succeeded')
    await findButton(wrapper, '查询').trigger('click')
    await flushPromises()
    await wrapper.get('select[data-label="状态"]').setValue('failed')

    await wrapper.get('[data-test="page-3"]').trigger('click')
    await flushPromises()
    expect(getP115TransferTasks).toHaveBeenLastCalledWith({ status: 'succeeded', page: 3, pageSize: 20 })

    await wrapper.get('[data-test="size-50"]').trigger('click')
    await flushPromises()
    expect(getP115TransferTasks).toHaveBeenLastCalledWith({ status: 'succeeded', page: 1, pageSize: 50 })
    expect(getP115TransferFailureSummary).toHaveBeenCalledTimes(2)
  })

  it('重置清空筛选并回到第一页和默认每页条数', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    await wrapper.get('select[data-label="播放账号"]').setValue('p115_playback')
    await wrapper.get('input[aria-label="转存用户"]').setValue('viewer')
    await wrapper.get('[data-test="date-range"]').setValue('2026-12-01,2026-12-07')
    await findButton(wrapper, '查询').trigger('click')
    await wrapper.get('[data-test="size-50"]').trigger('click')
    await wrapper.get('[data-test="page-3"]').trigger('click')
    await flushPromises()

    await findButton(wrapper, '重置').trigger('click')
    await flushPromises()

    expect(getP115TransferTasks).toHaveBeenLastCalledWith({ page: 1, pageSize: 20 })
    expect(getP115TransferFailureSummary).toHaveBeenLastCalledWith({})
    expect((wrapper.get('select[data-label="播放账号"]').element as HTMLSelectElement).value).toBe('')
    expect((wrapper.get('input[aria-label="转存用户"]').element as HTMLInputElement).value).toBe('')
    expect((wrapper.get('[data-test="date-range"]').element as HTMLInputElement).value).toBe('')
    const pagination = wrapper.get('[data-test="pagination"]')
    expect(pagination.attributes('data-page')).toBe('1')
    expect(pagination.attributes('data-size')).toBe('20')
  })

  it('表格展示中文状态、可读大小、账号别名、错误码与时间占位', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    const rows = wrapper.findAll('[data-test="task-row"]')
    expect(rows).toHaveLength(3)

    const cell = (index: number, label: string) => rows[index].get(`td[data-label="${label}"]`).text()
    expect(cell(0, '文件名')).toBe('Movie.2026.mkv')
    expect(cell(0, '大小')).toBe('5.50 GB')
    expect(cell(0, '转存用户')).toBe('viewer')
    expect(cell(1, '转存用户')).toBe('用户已删除')
    expect(cell(2, '转存用户')).toBe('—')
    expect(cell(0, '源账号')).toBe('源账号A')
    expect(cell(0, '播放账号')).toBe('播放账号B')
    expect(cell(0, '状态')).toBe('失败')
    expect(cell(0, '尝试次数')).toBe('3')
    expect(cell(0, '错误码')).toBe('provider_rate_limited')
    expect(cell(0, '完成时间')).toBe('-')
    expect(cell(0, '最近访问')).toBe('-')
    expect(cell(0, '开始时间')).toMatch(/^2026-12-01 \d{2}:\d{2}$/)

    expect(cell(1, '大小')).toBe('700.0 MB')
    expect(cell(1, '状态')).toBe('成功')
    expect(cell(1, '错误码')).toBe('-')
    expect(cell(1, '完成时间')).not.toBe('-')
    expect(cell(2, '状态')).toBe('挑战验证')
  })

  it('状态下拉提供六种中文状态', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    const labels = wrapper.get('select[data-label="状态"]').findAll('option').map(item => item.text())
    expect(labels).toEqual(['全部', '等待中', '初始化中', '挑战验证', '验证中', '成功', '失败'])
  })

  it('失败分布按后端顺序展示错误码与次数', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    const items = wrapper.findAll('[data-test="failure-item"]')
    expect(items.map(item => item.text())).toEqual(['provider_rate_limited8', 'credential_rejected2'])
    expect(wrapper.text()).toContain('10 次')
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(false)
  })

  it('没有失败任务时展示空状态', async () => {
    vi.mocked(getP115TransferFailureSummary).mockResolvedValue({ data: [] })
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.findAll('[data-test="failure-item"]')).toHaveLength(0)
    expect(wrapper.get('[data-test="empty-state"]').text()).toBe('没有失败任务')
  })

  it('失败分布请求失败时与空结果区分展示', async () => {
    vi.mocked(getP115TransferFailureSummary).mockRejectedValue(new Error('503'))
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.get('[data-test="empty-state"]').text()).toBe('失败分布加载失败')
    expect(wrapper.findAll('[data-test="task-row"]')).toHaveLength(3)
  })
})
