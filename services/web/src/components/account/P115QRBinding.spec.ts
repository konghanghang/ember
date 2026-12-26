import { reactive } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import { expect, vi, it, beforeEach, afterEach } from 'vitest'
import { ElSelect, ElOption } from 'element-plus'
import type { P115QRInput } from '@/types/api'
import Panel from './P115QRBinding.vue'
import { request } from '@/api/request'

vi.mock('@/api/request', () => ({ request: vi.fn() }))
const auth = reactive({ token: 'login' })
vi.mock('@/store/auth', () => ({ useAuthStore: () => auth }))
const api = vi.mocked(request)
const start = { sessionId: 'one', status: 'waiting', png: 'cG5n', expiresAt: new Date(Date.now() + 120000).toISOString() }
const catalog = {
  defaultDevice: 'web',
  data: [{ value: 'web', label: 'Web' }, { value: 'android', label: 'Android' }, { value: 'ipad', label: 'iPad' }],
}

/** 使用真实 Ember 表单下拉组件，等待首屏列表加载。 */
async function render(props: { input: P115QRInput; admin?: boolean; device?: string } = { input: {} }) {
  const wrapper = mount(Panel, { props, global: { components: { ElSelect, ElOption } } })
  await flushPromises()
  return wrapper
}

beforeEach(() => { auth.token = 'login'; vi.useFakeTimers(); api.mockReset().mockResolvedValueOnce(catalog) })
afterEach(() => { vi.useRealTimers() })
it('主动发起后展示二维码，扫码同号成功后停止查询', async () => {
  api.mockResolvedValueOnce(start).mockResolvedValueOnce({ ...start, status: 'completed', accountId: 'a' })
  const w = await render()
  expect(api).toHaveBeenCalledTimes(1)
  expect(api).toHaveBeenCalledWith(expect.objectContaining({ method: 'get', url: '/user/p115-account/qr/devices' }))
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  expect(w.get('img').attributes('src')).toBe('data:image/png;base64,cG5n')
  expect(api).toHaveBeenCalledWith(expect.objectContaining({ url: '/user/p115-account/qr/start', data: { device: 'web' } }))
  await vi.advanceTimersByTimeAsync(5000)
  expect(w.emitted('completed')).toEqual([['a']])
  expect(w.find('img').exists()).toBe(false)
  w.unmount()
  expect(api).toHaveBeenCalledTimes(3)
})
it('管理端更新时沿用设备，换号须再次确认', async () => {
  api.mockResolvedValueOnce(start).mockResolvedValueOnce({ ...start, status: 'confirm_change', previous: '**01', next: '**02' }).mockResolvedValueOnce({ ...start, status: 'completed', accountId: 'a' })
  const w = await render({ admin: true, device: 'android', input: { accountId: 'a' } })
  expect(api).toHaveBeenCalledWith(expect.objectContaining({ method: 'get', url: '/admin/p115-accounts/qr/devices' }))
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  expect(api).toHaveBeenCalledWith(expect.objectContaining({ url: '/admin/p115-accounts/qr/start', data: { accountId: 'a', device: 'android' } }))
  await vi.advanceTimersByTimeAsync(5000)
  expect(w.text()).toContain('**02')
  expect(w.emitted('completed')).toBeUndefined()
  await w.get('[data-test="confirm-qr"]').trigger('click')
  await flushPromises()
  expect(w.emitted('completed')).toEqual([['a']])
  w.unmount()
})
it('取消时废弃在途响应并通知服务端', async () => {
  let reply!: (v: unknown) => void
  api.mockResolvedValueOnce(start).mockImplementationOnce(() => new Promise(resolve => { reply = resolve })).mockResolvedValueOnce({ ...start, status: 'cancelled' })
  const w = await render()
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  await vi.advanceTimersByTimeAsync(3000)
  await w.get('[data-test="cancel-qr"]').trigger('click')
  reply({ ...start, status: 'completed', accountId: 'old' })
  await flushPromises()
  expect(w.emitted('completed')).toBeUndefined()
  expect(api).toHaveBeenLastCalledWith(expect.objectContaining({ data: { action: 'cancel', sessionId: 'one' } }))
  w.unmount()
})

it('切后台停止轮询，恢复前台查询同一会话，过期后移除二维码', async () => {
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  api.mockResolvedValueOnce(start).mockResolvedValueOnce({ ...start, status: 'expired' })
  const w = await render()
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  expect(w.get('a').attributes('download')).toBe('115-login.png')
  hidden.mockReturnValue(true)
  await vi.advanceTimersByTimeAsync(5000)
  expect(api).toHaveBeenCalledTimes(2)
  hidden.mockReturnValue(false)
  document.dispatchEvent(new Event('visibilitychange'))
  await flushPromises()
  expect(api).toHaveBeenLastCalledWith(expect.objectContaining({ data: { sessionId: 'one', action: 'poll' } }))
  expect(w.find('img').exists()).toBe(false)
  expect(w.text()).toContain('过期')
  w.unmount()
  hidden.mockRestore()
})

it('取消时已开始提交，继续核对到完成后刷新账号', async () => {
  api.mockResolvedValueOnce(start).mockResolvedValueOnce({ ...start, status: 'committing' })
    .mockResolvedValueOnce({ ...start, status: 'completed', accountId: 'updated' })
  const w = await render()
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  await w.get('[data-test="cancel-qr"]').trigger('click')
  await flushPromises()
  await vi.advanceTimersByTimeAsync(4000)
  expect(w.emitted('completed')).toEqual([['updated']])
  w.unmount()
})

it('确认响应丢失后只查询原会话，不重复确认', async () => {
  api.mockResolvedValueOnce(start).mockResolvedValueOnce({ ...start, status: 'confirm_change' })
    .mockRejectedValueOnce(new Error('timeout')).mockResolvedValueOnce({ ...start, status: 'completed', accountId: 'updated' })
  const w = await render()
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  await vi.advanceTimersByTimeAsync(2000)
  await w.get('[data-test="confirm-qr"]').trigger('click')
  await flushPromises()
  await vi.advanceTimersByTimeAsync(5000)
  expect(w.emitted('completed')).toEqual([['updated']])
  expect(api.mock.calls.at(-1)?.[0].data).toEqual({ sessionId: 'one', action: 'poll' })
  w.unmount()
})

it('刷新时原请求进入提交状态，遇到 429 仍追踪原绑定', async () => {
  api.mockResolvedValueOnce(start).mockRejectedValueOnce({ response: { status: 429 } })
    .mockResolvedValueOnce({ ...start, status: 'completed', accountId: 'updated' })
  const w = await render()
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  await vi.advanceTimersByTimeAsync(5000)
  expect(api).toHaveBeenLastCalledWith(expect.objectContaining({ data: { sessionId: 'one', action: 'poll' } }))
  expect(w.emitted('completed')).toEqual([['updated']])
  w.unmount()
})

it('按服务端目录与默认项展示设备，支持列表动态扩展', async () => {
  api.mockReset().mockResolvedValueOnce({ defaultDevice: 'tv', data: [{ value: 'tv', label: '客厅电视' }] }).mockResolvedValueOnce(start)
    .mockResolvedValueOnce({ ...start, status: 'cancelled' })
  const w = await render()
  expect(w.find('select').exists()).toBe(false)
  expect(w.getComponent(ElSelect).classes()).toContain('form-select')
  expect(w.getComponent(ElSelect).props('modelValue')).toBe('tv')
  expect(w.text()).toContain('客厅电视')
  await w.get('[data-test="start-qr"]').trigger('click')
  expect(api).toHaveBeenLastCalledWith(expect.objectContaining({ data: { device: 'tv' } }))
  w.unmount()
})

it('原设备不受支持时要求重选，选择后才能生成', async () => {
  const w = await render({ device: 'unavailable', input: { accountId: 'a' } })
  expect(w.text()).toContain('请重新选择')
  expect(w.get<HTMLButtonElement>('[data-test="start-qr"]').element.disabled).toBe(true)
  w.getComponent(ElSelect).vm.$emit('update:modelValue', 'ipad')
  await flushPromises()
  expect(w.text()).not.toContain('请重新选择')
  expect(w.get<HTMLButtonElement>('[data-test="start-qr"]').element.disabled).toBe(false)
  w.unmount()
})

it('设备变更废弃原码及迟到轮询，使用新设备需主动发起', async () => {
  let reply!: (v: unknown) => void
  api.mockResolvedValueOnce(start).mockImplementationOnce(() => new Promise(resolve => { reply = resolve }))
    .mockResolvedValueOnce({ ...start, status: 'cancelled' }).mockResolvedValueOnce({ ...start, sessionId: 'two' })
    .mockResolvedValueOnce({ ...start, sessionId: 'two', status: 'cancelled' })
  const w = await render({ device: 'ipad', input: { accountId: 'a' } })
  expect(w.getComponent(ElSelect).props('modelValue')).toBe('ipad')
  await w.get('[data-test="start-qr"]').trigger('click')
  await flushPromises()
  await vi.advanceTimersByTimeAsync(2000)
  w.getComponent(ElSelect).vm.$emit('update:modelValue', 'android')
  await flushPromises()
  expect(api).toHaveBeenLastCalledWith(expect.objectContaining({ data: { action: 'cancel', sessionId: 'one' } }))
  reply({ ...start, status: 'completed', accountId: 'late' })
  await flushPromises()
  expect(w.emitted('completed')).toBeUndefined()
  expect(w.find('img').exists()).toBe(false)
  await w.get('[data-test="start-qr"]').trigger('click')
  expect(api).toHaveBeenLastCalledWith(expect.objectContaining({ data: { accountId: 'a', device: 'android' } }))
  w.unmount()
})

it('设备查询失败或空列表不可生成，允许重试和手动绑定', async () => {
  api.mockReset().mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({ data: [], defaultDevice: 'web' }).mockResolvedValueOnce(catalog)
  const w = await render()
  for (let attempt = 0; attempt < 2; attempt++) {
    expect(w.text()).toContain('手动绑定')
    expect(w.get<HTMLButtonElement>('[data-test="start-qr"]').element.disabled).toBe(true)
    await w.get('[data-test="retry-devices"]').trigger('click')
    await flushPromises()
  }
  expect(w.getComponent(ElSelect).props('modelValue')).toBe('web')
  expect(w.get<HTMLButtonElement>('[data-test="start-qr"]').element.disabled).toBe(false)
  expect(api.mock.calls.every(([c]) => c.method === 'get')).toBe(true)
  w.unmount()
})

it('退出登录不重新获取设备，新会话忽略旧的迟到列表', async () => {
  let resolve!: (value: unknown) => void
  api.mockReset().mockImplementationOnce(() => new Promise(done => { resolve = done }))
    .mockResolvedValueOnce({ ...catalog, defaultDevice: 'ipad' })
  const w = await render()
  expect(w.get<HTMLButtonElement>('[data-test="start-qr"]').element.disabled).toBe(true)
  auth.token = ''
  await flushPromises()
  expect(api).toHaveBeenCalledTimes(1)
  auth.token = 'next'
  await flushPromises()
  resolve(catalog)
  await flushPromises()
  expect(w.getComponent(ElSelect).props('modelValue')).toBe('ipad')
  w.unmount()
})
