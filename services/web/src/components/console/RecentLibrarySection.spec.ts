import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import RecentLibrarySection from './RecentLibrarySection.vue'
import { getLatestMedia, getMediaPoster } from '@/api/console'

vi.mock('@/api/console', () => ({
  getLatestMedia: vi.fn(),
  getMediaPoster: vi.fn(),
}))

const passthroughStub = defineComponent({
  setup(_, { slots }) {
    return () => h('div', slots.default?.())
  },
})

describe('RecentLibrarySection', () => {
  const originalCreateObjectURL = URL.createObjectURL
  const originalRevokeObjectURL = URL.revokeObjectURL

  beforeEach(() => {
    vi.clearAllMocks()
    URL.createObjectURL = vi.fn(() => 'blob:mock-poster')
    URL.revokeObjectURL = vi.fn()
  })

  afterEach(() => {
    URL.createObjectURL = originalCreateObjectURL
    URL.revokeObjectURL = originalRevokeObjectURL
  })

  it('以有限并发预加载海报，既不串行阻塞也不超过并发上限', async () => {
    const items = Array.from({ length: 6 }, (_, index) => ({
      id: `item-${index + 1}`,
      name: `影片 ${index + 1}`,
      type: 'Movie' as const,
      productionYear: 2026,
      dateCreated: '2026-10-01T00:00:00Z',
      childCount: 0,
      rating: 8.5,
    }))
    vi.mocked(getLatestMedia).mockResolvedValue({
      success: true,
      data: items,
    })

    let inFlight = 0
    let maxInFlight = 0
    const resolvers: Array<() => void> = []

    vi.mocked(getMediaPoster).mockImplementation(() => {
      inFlight += 1
      maxInFlight = Math.max(maxInFlight, inFlight)
      return new Promise<Blob>((resolve) => {
        resolvers.push(() => {
          inFlight -= 1
          resolve(new Blob(['img'], { type: 'image/jpeg' }))
        })
      })
    })

    const wrapper = mount(RecentLibrarySection, {
      props: {
        limit: 6,
      },
      global: {
        stubs: {
          EmberEmptyStateCard: passthroughStub,
          EmberSegmentTabs: passthroughStub,
          'el-icon': passthroughStub,
          'el-skeleton': passthroughStub,
          'el-skeleton-item': passthroughStub,
        },
      },
    })

    await flushPromises()
    expect(maxInFlight).toBe(4)
    expect(getMediaPoster).toHaveBeenCalledTimes(4)

    while (resolvers.length > 0) {
      const next = resolvers.shift()
      next?.()
      await flushPromises()
    }

    expect(getMediaPoster).toHaveBeenCalledTimes(6)
    expect(maxInFlight).toBe(4)
    wrapper.unmount()
  })
})
