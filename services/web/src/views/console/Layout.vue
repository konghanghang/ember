<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, provide, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { Close } from '@element-plus/icons-vue'
import CommandPalette from '@/components/console/CommandPalette.vue'
import HelpWidget from '@/components/console/HelpWidget.vue'
import Sidebar from '@/components/console/Sidebar.vue'
import TopBar from '@/components/console/TopBar.vue'
import { refreshConsoleProfileKey, type RefreshConsoleProfile } from '@/constants/consoleProfile'
import { useConsoleStore } from '@/store/console'
import { useUserStore } from '@/store/user'

const route = useRoute()
const consoleStore = useConsoleStore()
const userStore = useUserStore()

const sidebarOpen = ref(false)
const searchOpen = ref(false)
const drawerRef = ref<HTMLElement | null>(null)
const drawerCloseRef = ref<HTMLButtonElement | null>(null)
/** 抽屉关闭后把焦点还给打开它的按钮，键盘用户不会丢失位置 */
let drawerReturnFocus: HTMLElement | null = null
let desktopMediaQuery: MediaQueryList | null = null

const getDrawerFocusableElements = () => {
  if (!drawerRef.value) return []
  return Array.from(
    drawerRef.value.querySelectorAll<HTMLElement>(
      'a[href], button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])',
    ),
  )
}

const handleDesktopBreakpointChange = (event: MediaQueryListEvent) => {
  if (event.matches && sidebarOpen.value) {
    sidebarOpen.value = false
    drawerReturnFocus = null
  }
}

const openSidebar = async () => {
  drawerReturnFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
  sidebarOpen.value = true
  await nextTick()
  drawerCloseRef.value?.focus()
}

const closeSidebar = () => {
  if (!sidebarOpen.value) return
  sidebarOpen.value = false
  drawerReturnFocus?.focus()
  drawerReturnFocus = null
}

const refreshConsoleProfile: RefreshConsoleProfile = async () => {
  try {
    await userStore.fetchProfile()
    await consoleStore.fetchAccountLinks()
  } catch {
    // handled by request interceptor
  }
}

provide(refreshConsoleProfileKey, refreshConsoleProfile)

/** Element Plus 弹窗 / 确认框打开时，其遮罩层级高于快速跳转面板，此时不响应快捷键 */
const isElementOverlayOpen = () =>
  Array.from(document.querySelectorAll<HTMLElement>('.el-overlay')).some(
    (overlay) => getComputedStyle(overlay).display !== 'none'
  )

/**
 * 全局键盘：Ctrl/⌘ + K 打开快速跳转；Esc 关闭移动端抽屉。
 * 快速跳转面板自己处理 Esc 并阻止冒泡，这里只在面板关闭时处理抽屉。
 */
const handleGlobalKeydown = (event: KeyboardEvent) => {
  if (
    (event.metaKey || event.ctrlKey) &&
    !event.altKey &&
    !event.shiftKey &&
    !event.isComposing &&
    event.key.toLowerCase() === 'k'
  ) {
    if (isElementOverlayOpen()) return
    event.preventDefault()
    searchOpen.value = !searchOpen.value
    return
  }
  if (!sidebarOpen.value || searchOpen.value) return
  if (event.key === 'Escape') {
    closeSidebar()
    return
  }
  if (event.key === 'Tab') {
    const focusables = getDrawerFocusableElements()
    if (focusables.length === 0) return
    const first = focusables[0]
    const last = focusables[focusables.length - 1]
    const active = document.activeElement
    if (event.shiftKey && (active === first || !drawerRef.value?.contains(active))) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && (active === last || !drawerRef.value?.contains(active))) {
      event.preventDefault()
      first.focus()
    }
  }
}

onMounted(() => {
  void refreshConsoleProfile()
  window.addEventListener('keydown', handleGlobalKeydown)
  if (typeof window.matchMedia === 'function') {
    desktopMediaQuery = window.matchMedia('(min-width: 1024px)')
    desktopMediaQuery.addEventListener?.('change', handleDesktopBreakpointChange)
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleGlobalKeydown)
  desktopMediaQuery?.removeEventListener?.('change', handleDesktopBreakpointChange)
})

watch(
  () => route.fullPath,
  () => {
    // 路由变化说明已在抽屉里完成导航，焦点交给新页面，不再还给菜单按钮
    sidebarOpen.value = false
    drawerReturnFocus = null
  }
)
</script>

<template>
  <div class="flex h-screen overflow-hidden bg-cinema-bg">
    <!-- 桌面端固定侧边栏 -->
    <div class="hidden lg:fixed lg:inset-y-0 lg:flex lg:w-64">
      <Sidebar />
    </div>

    <!-- 移动端抽屉 -->
    <Transition name="drawer-fade">
      <div v-if="sidebarOpen" class="fixed inset-0 z-40 bg-gray-900/50 lg:hidden" aria-hidden="true" @click="closeSidebar"></div>
    </Transition>
    <Transition name="drawer-slide">
      <div
        v-if="sidebarOpen"
        ref="drawerRef"
        class="fixed inset-y-0 left-0 z-50 flex lg:hidden"
        role="dialog"
        aria-modal="true"
        aria-label="导航菜单"
      >
        <Sidebar />
        <button
          ref="drawerCloseRef"
          type="button"
          aria-label="关闭导航菜单"
          class="ml-2 mt-4 flex h-10 w-10 items-center justify-center rounded-full bg-white/10 text-white cursor-pointer focus:outline-none focus-visible:ring-2 focus-visible:ring-white"
          @click="closeSidebar"
        >
          <el-icon :size="20"><Close /></el-icon>
        </button>
      </div>
    </Transition>

    <div class="flex w-0 flex-1 flex-col overflow-hidden lg:pl-64">
      <TopBar :collapsed="!sidebarOpen" @toggle-sidebar="openSidebar" @open-search="searchOpen = true" />

      <main class="relative flex-1 overflow-y-auto focus:outline-none">
        <div class="mx-auto max-w-7xl px-4 py-6 sm:px-6 lg:px-8">
          <router-view v-slot="{ Component }">
            <transition name="page-fade" mode="out-in">
              <component :is="Component" />
            </transition>
          </router-view>
        </div>
      </main>

      <HelpWidget />
    </div>

    <CommandPalette v-model:open="searchOpen" />
  </div>
</template>

<style scoped>
/* 页面切换只做极短淡入淡出：out-in 模式下离开和进入串行，时长过长会拖慢后台高频切换 */
.page-fade-enter-active,
.page-fade-leave-active {
  transition: opacity 0.1s ease;
}

.page-fade-enter-from,
.page-fade-leave-to {
  opacity: 0;
}

.drawer-fade-enter-active,
.drawer-fade-leave-active {
  transition: opacity 0.2s ease;
}

.drawer-fade-enter-from,
.drawer-fade-leave-to {
  opacity: 0;
}

.drawer-slide-enter-active,
.drawer-slide-leave-active {
  transition: transform 0.2s ease;
}

.drawer-slide-enter-from,
.drawer-slide-leave-to {
  transform: translateX(-100%);
}
</style>
