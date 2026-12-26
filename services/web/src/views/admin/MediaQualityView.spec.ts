import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import MediaQualityView from './MediaQualityView.vue'
import {
  getMediaQualityLibraries,
  getMediaQualityReport,
} from '@/api/admin'

const viewer = vi.hoisted(() => ({ isAdmin: true }))
vi.mock('@/store/auth', () => ({ useAuthStore: () => viewer }))

vi.mock('@/api/admin', () => ({
  getMediaQualityLibraries: vi.fn(),
  getMediaQualityReport: vi.fn(),
  getMediaQualityGroupDetails: vi.fn(),
  getMediaQualityPoster: vi.fn(),
  scanMediaQualityLibrary: vi.fn(),
}))

const tableColumnStub = defineComponent({
  setup() {
    return () => h('div')
  },
})

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', [slots.titleSuffix?.(), slots.actions?.(), slots.header?.(), slots.default?.(), slots.footer?.()])
  },
})

const selectFieldStub = defineComponent({
  name: 'EmberSelectField',
  props: {
    modelValue: String,
    label: String,
  },
  emits: ['update:modelValue', 'change'],
  setup(props, { emit, slots }) {
    return () => h('div', [
      h('select', {
        'data-test': 'library-select',
        value: props.modelValue,
        onChange: (event: Event) => {
          const value = (event.target as HTMLSelectElement).value
          emit('update:modelValue', value)
          emit('change', value)
        },
      }, slots.default?.()),
    ])
  },
})

const optionStub = defineComponent({
  props: {
    label: String,
    value: String,
  },
  setup(props) {
    return () => h('option', { value: props.value }, props.label)
  },
})

describe('MediaQualityView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(getMediaQualityLibraries).mockResolvedValue({
      data: [
        { id: 'lib-1', name: '电影', type: 'movies', itemCount: 120 },
      ],
    })
    vi.mocked(getMediaQualityReport).mockResolvedValue({
      libraryId: 'all',
      libraryName: '全部媒体库',
      scannedAt: '2026-10-20T10:00:00Z',
      totalLowQuality: 3,
      resolutionDistribution: [{ label: '1080p', count: 100 }],
      videoCodecDistribution: [{ label: 'h264', count: 80 }],
      audioCodecDistribution: [{ label: 'aac', count: 90 }],
      failedLibraries: [],
      lowQualityItems: [],
      lowQualityTotal: 3,
    } as never)
  })

  it.each([true, false])('管理员和运营均可查询媒体质量，仅管理员可重扫 isAdmin=%s', async (isAdmin) => {
    viewer.isAdmin = isAdmin
    const wrapper = mount(MediaQualityView, {
      global: {
        directives: {
          loading: { mounted() {}, updated() {} },
        },
        stubs: {
          EmberPageHeaderCard: passthroughStub,
          EmberFilterPanel: passthroughStub,
          EmberMetricCard: passthroughStub,
          EmberTableCard: passthroughStub,
          EmberSelectField: selectFieldStub,
          'el-option': optionStub,
          'el-icon': passthroughStub,
          'el-table-column': tableColumnStub,
          'el-pagination': passthroughStub,
          'el-drawer': passthroughStub,
          'el-tag': passthroughStub,
          'el-alert': passthroughStub,
        },
      },
    })

    await flushPromises()

    expect(wrapper.text()).toContain('查询')
    expect(wrapper.text().includes('手动重扫')).toBe(isAdmin)
    expect(wrapper.text().includes('强制刷新')).toBe(isAdmin)
    expect(getMediaQualityLibraries).toHaveBeenCalledTimes(1)
    expect(getMediaQualityReport).toHaveBeenCalledWith('lib-1', { force: false, page: 1, pageSize: 20 })

    await wrapper.get('[data-test="library-select"]').setValue('all')
    await flushPromises()

    expect(getMediaQualityReport).toHaveBeenLastCalledWith('all', { force: false, page: 1, pageSize: 20 })
    wrapper.unmount()
  })
})
