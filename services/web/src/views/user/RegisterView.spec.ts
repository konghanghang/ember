import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createPinia, setActivePinia } from 'pinia'
import RegisterView from './RegisterView.vue'

vi.mock('@/api/auth', () => ({
  getRegistrationMode: vi.fn().mockResolvedValue({ mode: 'invite', emailVerification: false }),
  sendEmailCode: vi.fn(),
  validateRegistrationCode: vi.fn(),
  login: vi.fn(),
  logout: vi.fn(),
  register: vi.fn(),
}))

vi.mock('element-plus', () => ({
  ElMessage: { warning: vi.fn(), error: vi.fn(), success: vi.fn() },
}))

async function mountAt(path: string) {
  setActivePinia(createPinia())
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/login', component: { template: '<div />' } },
      { path: '/register', name: 'register', component: RegisterView },
    ],
  })
  await router.push(path)
  await router.isReady()
  const wrapper = mount(RegisterView, {
    global: {
      plugins: [router],
      directives: { loading: () => {} },
      stubs: {
        'el-form': { template: '<form><slot /></form>' },
        'el-input': {
          props: ['modelValue'],
          template: '<input class="stub-input" :value="modelValue" />',
        },
        'el-button': { template: '<button><slot /></button>' },
        'el-icon': { template: '<i><slot /></i>' },
      },
    },
  })
  await flushPromises()
  return wrapper
}

describe('RegisterView 兑换码预填', () => {
  it('从首页带 ?code= 进入时预填兑换码', async () => {
    const wrapper = await mountAt('/register?code=ABC-123')
    const inputs = wrapper.findAll('.stub-input')
    expect((inputs[0].element as HTMLInputElement).value).toBe('ABC-123')
  })

  it('没有 code 参数时兑换码为空', async () => {
    const wrapper = await mountAt('/register')
    const inputs = wrapper.findAll('.stub-input')
    expect((inputs[0].element as HTMLInputElement).value).toBe('')
  })
})
