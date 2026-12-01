<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { Component } from 'vue'
import { useRouter } from 'vue-router'
import { Search } from '@element-plus/icons-vue'
import { useAuthStore } from '@/store/auth'
import { visibleNavSections, visibleShortcuts } from '@/constants/consoleNavigation'

/**
 * 控制台快速跳转（Ctrl / ⌘ + K）。
 * 候选项来自导航单一数据源：当前身份可见的导航条目 + 中心页子 tab；按标题或所属页面过滤。
 * 键盘：↑/↓ 移动，Enter 跳转，Esc 关闭；关闭后焦点交还给打开前的元素。
 */

interface PaletteEntry {
  id: string
  title: string
  context: string
  to: string
  icon: Component
}

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ (e: 'update:open', value: boolean): void }>()

const router = useRouter()
const authStore = useAuthStore()

const query = ref('')
const activeIndex = ref(0)
const inputRef = ref<HTMLInputElement | null>(null)
let returnFocusTo: HTMLElement | null = null

const entries = computed<PaletteEntry[]>(() => {
  const viewer = { isAdmin: authStore.isAdmin, role: authStore.role }
  const navEntries = visibleNavSections(viewer).flatMap((section) =>
    section.groups.flatMap((group) =>
      group.items.map((item) => ({
        id: item.path,
        title: item.title,
        context: section.title,
        to: item.path,
        icon: item.icon,
      })),
    ),
  )
  const shortcutEntries = visibleShortcuts(viewer).map((shortcut) => ({
    id: shortcut.to,
    title: shortcut.title,
    context: shortcut.parent,
    to: shortcut.to,
    icon: shortcut.icon,
  }))
  return [...navEntries, ...shortcutEntries]
})

const results = computed(() => {
  const keyword = query.value.trim().toLowerCase()
  if (!keyword) return entries.value
  return entries.value.filter(
    (entry) =>
      entry.title.toLowerCase().includes(keyword) ||
      entry.context.toLowerCase().includes(keyword) ||
      entry.to.toLowerCase().includes(keyword),
  )
})

watch(results, () => {
  activeIndex.value = 0
})

const handleWindowKeydown = (event: KeyboardEvent) => {
  if (!props.open) return
  if (event.isComposing || event.keyCode === 229) return
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    close()
  } else if (event.key === 'Tab') {
    event.preventDefault()
    inputRef.value?.focus()
  }
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      returnFocusTo = document.activeElement instanceof HTMLElement ? document.activeElement : null
      query.value = ''
      activeIndex.value = 0
      window.addEventListener('keydown', handleWindowKeydown, true)
      await nextTick()
      inputRef.value?.focus()
    } else {
      window.removeEventListener('keydown', handleWindowKeydown, true)
      returnFocusTo?.focus()
      returnFocusTo = null
    }
  },
)

onBeforeUnmount(() => {
  window.removeEventListener('keydown', handleWindowKeydown, true)
})

const close = () => emit('update:open', false)

const go = (entry: PaletteEntry | undefined) => {
  if (!entry) return
  // 选中跳转时把焦点交给新页面，不再归还给打开面板前的旧按钮
  returnFocusTo = null
  close()
  void router.push(entry.to)
}

const moveActive = (offset: number) => {
  const count = results.value.length
  if (count === 0) return
  activeIndex.value = (activeIndex.value + offset + count) % count
  void nextTick(() => {
    document.getElementById(`command-palette-option-${activeIndex.value}`)?.scrollIntoView?.({ block: 'nearest' })
  })
}

const handleKeydown = (event: KeyboardEvent) => {
  // 输入法组字中（如拼音按 Enter 上屏）query 尚未更新，不能把按键当作选择/跳转
  if (event.isComposing || event.keyCode === 229) return
  if (event.key === 'ArrowDown') {
    event.preventDefault()
    moveActive(1)
  } else if (event.key === 'ArrowUp') {
    event.preventDefault()
    moveActive(-1)
  } else if (event.key === 'Enter') {
    event.preventDefault()
    go(results.value[activeIndex.value])
  } else if (event.key === 'Escape') {
    event.preventDefault()
    // 阻止冒泡到 Layout 的全局监听，避免同时关掉移动端抽屉
    event.stopPropagation()
    close()
  } else if (event.key === 'Tab') {
    // 面板里只有输入框一个焦点位，阻止 Tab 把焦点带到遮罩后面的页面
    event.preventDefault()
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="palette">
      <div
        v-if="open"
        class="fixed inset-0 z-50 flex items-start justify-center bg-gray-900/40 px-4 pt-[12vh]"
        @mousedown.self="close"
      >
        <div
          class="w-full max-w-lg overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-2xl"
          role="dialog"
          aria-modal="true"
          aria-label="快速跳转"
        >
          <div class="flex items-center gap-3 border-b border-gray-100 px-4">
            <el-icon class="text-gray-400" :size="18"><Search /></el-icon>
            <input
              ref="inputRef"
              v-model="query"
              type="text"
              role="combobox"
              aria-expanded="true"
              aria-controls="command-palette-list"
              aria-autocomplete="list"
              :aria-activedescendant="results.length ? `command-palette-option-${activeIndex}` : undefined"
              placeholder="搜索页面"
              class="h-14 flex-1 bg-transparent text-base text-gray-900 outline-none placeholder:text-gray-400"
              @keydown="handleKeydown"
            />
            <kbd class="rounded-md border border-gray-200 px-1.5 py-0.5 text-xs text-gray-500">Esc</kbd>
          </div>

          <ul id="command-palette-list" role="listbox" aria-label="页面" class="max-h-[50vh] overflow-y-auto p-2">
            <li
              v-for="(entry, index) in results"
              :id="`command-palette-option-${index}`"
              :key="entry.id"
              role="option"
              :aria-selected="index === activeIndex"
              class="flex cursor-pointer items-center gap-3 rounded-xl px-3 py-2.5 text-sm"
              :class="index === activeIndex ? 'bg-ember/10 text-ember' : 'text-gray-700'"
              @mousemove="activeIndex = index"
              @click="go(entry)"
            >
              <el-icon :size="16" :class="index === activeIndex ? 'text-ember' : 'text-gray-400'">
                <component :is="entry.icon" />
              </el-icon>
              <span class="flex-1 font-medium">{{ entry.title }}</span>
              <span class="text-xs text-gray-400">{{ entry.context }}</span>
            </li>
            <li v-if="results.length === 0" class="px-3 py-8 text-center text-sm text-gray-500">
              没有匹配的页面
            </li>
          </ul>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.palette-enter-active,
.palette-leave-active {
  transition: opacity 0.12s ease;
}

.palette-enter-from,
.palette-leave-to {
  opacity: 0;
}
</style>
