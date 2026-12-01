import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import CommandPalette from './CommandPalette.vue'

const pushMock = vi.fn()
const authState = { isAdmin: false, role: 'user' as string }

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
}))

vi.mock('@/store/auth', () => ({
  useAuthStore: () => authState,
}))

const mountPalette = async () => {
  const wrapper = mount(CommandPalette, {
    props: { open: false },
    attachTo: document.body,
    global: { stubs: { 'el-icon': true, Teleport: true, Transition: false } },
  })
  await wrapper.setProps({ open: true })
  await flushPromises()
  return wrapper
}

describe('CommandPalette', () => {
  beforeEach(() => {
    pushMock.mockReset()
    authState.isAdmin = false
    authState.role = 'user'
  })

  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('打开后聚焦输入框', async () => {
    const wrapper = await mountPalette()
    expect(document.activeElement).toBe(wrapper.get('input').element)
  })

  it('按标题过滤并用回车跳转到第一项', async () => {
    const wrapper = await mountPalette()
    const input = wrapper.get('input')

    await input.setValue('排行')
    expect(wrapper.findAll('[role="option"]').map((option) => option.text())).toEqual([
      expect.stringContaining('播放排行榜'),
    ])

    await input.trigger('keydown', { key: 'Enter' })
    expect(pushMock).toHaveBeenCalledWith('/console/rankings')
    expect(wrapper.emitted('update:open')?.at(-1)).toEqual([false])
  })

  it('方向键移动选中项', async () => {
    const wrapper = await mountPalette()
    const input = wrapper.get('input')

    await input.trigger('keydown', { key: 'ArrowDown' })
    await input.trigger('keydown', { key: 'Enter' })

    expect(pushMock).toHaveBeenCalledWith('/console/account')
  })

  it('普通用户搜不到后台页面', async () => {
    const wrapper = await mountPalette()
    await wrapper.get('input').setValue('兑换码')
    expect(wrapper.findAll('[role="option"]')).toHaveLength(0)
    expect(wrapper.text()).toContain('没有匹配的页面')
  })

  it('管理员可以直接跳到计费中心子 tab', async () => {
    authState.isAdmin = true
    authState.role = 'admin'
    const wrapper = await mountPalette()

    await wrapper.get('input').setValue('兑换码')
    await wrapper.get('input').trigger('keydown', { key: 'Enter' })

    expect(pushMock).toHaveBeenCalledWith('/console/billing?tab=codes')
  })

  it('输入法组字中按 Enter 不跳转', async () => {
    const wrapper = await mountPalette()
    await wrapper.get('input').trigger('keydown', { key: 'Enter', isComposing: true })
    expect(pushMock).not.toHaveBeenCalled()
    expect(wrapper.emitted('update:open')).toBeUndefined()
  })

  it('Esc 关闭面板（含输入框失焦后的全局 Esc）', async () => {
    const wrapper = await mountPalette()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(wrapper.emitted('update:open')?.at(-1)).toEqual([false])
    expect(pushMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('支持按英文路由关键词搜索页面', async () => {
    authState.isAdmin = true
    authState.role = 'admin'
    const wrapper = await mountPalette()

    await wrapper.get('input').setValue('settings')
    await wrapper.get('input').trigger('keydown', { key: 'Enter' })

    expect(pushMock).toHaveBeenCalledWith('/console/settings')
    wrapper.unmount()
  })
})
