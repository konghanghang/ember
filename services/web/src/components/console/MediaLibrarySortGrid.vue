<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Sortable from 'sortablejs'
import { Rank } from '@element-plus/icons-vue'

export interface MediaLibrarySortCard {
  id: string
  name: string
  summary: string
}

const props = withDefaults(defineProps<{ items: MediaLibrarySortCard[]; disabled?: boolean }>(), { disabled: false })

const emit = defineEmits<{ move: [from: number, to: number] }>()

const gridRef = ref<HTMLElement | null>(null)
let sortable: Sortable | null = null
let dragOriginNext: Node | null = null

const focusHandle = (id: string) => {
  void nextTick(() => {
    const cards = gridRef.value?.querySelectorAll<HTMLElement>('[data-test="library-sort-card"]') ?? []
    const card = Array.from(cards).find(element => element.dataset.libraryId === id)
    card?.querySelector<HTMLButtonElement>('[data-test="library-sort-handle"]')?.focus()
  })
}

/** 手柄获得焦点时用方向键移动一位，保证无指针设备也能排序。 */
const handleKeydown = (event: KeyboardEvent, index: number) => {
  if (props.disabled) return
  const offset = event.key === 'ArrowUp' || event.key === 'ArrowLeft'
    ? -1
    : event.key === 'ArrowDown' || event.key === 'ArrowRight' ? 1 : 0
  if (offset === 0) return
  event.preventDefault()
  const target = index + offset
  if (target < 0 || target >= props.items.length) return
  const id = props.items[index].id
  emit('move', index, target)
  focusHandle(id)
}

onMounted(() => {
  if (!gridRef.value) return
  sortable = Sortable.create(gridRef.value, {
    handle: '[data-test="library-sort-handle"]',
    disabled: props.disabled,
    animation: 150,
    delayOnTouchOnly: true,
    delay: 120,
    ghostClass: 'opacity-40',
    onStart: (event) => {
      dragOriginNext = event.item.nextSibling
    },
    onEnd: (event) => {
      const { item, from, oldIndex, newIndex } = event
      if (oldIndex === undefined || newIndex === undefined || oldIndex === newIndex) return
      // 还原 Sortable 的 DOM 移动（含 Vue 片段锚点位置），由数据驱动重新渲染，避免与虚拟 DOM 不一致
      from.insertBefore(item, dragOriginNext)
      dragOriginNext = null
      emit('move', oldIndex, newIndex)
    }
  })
})

watch(
  () => props.disabled,
  (disabled) => sortable?.option('disabled', disabled)
)

onBeforeUnmount(() => {
  sortable?.destroy()
  sortable = null
})
</script>

<template>
  <ol ref="gridRef" class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3" data-test="library-sort-grid">
    <li
      v-for="(library, index) in items"
      :key="library.id"
      :data-library-id="library.id"
      data-test="library-sort-card"
      class="flex min-h-[4.75rem] items-start gap-3 rounded-2xl border border-gray-200 bg-white p-4 shadow-sm"
    >
      <button
        type="button"
        data-test="library-sort-handle"
        :aria-label="`拖动或用方向键调整 ${library.name} 的位置`"
        :disabled="disabled"
        class="flex h-8 w-8 shrink-0 touch-none items-center justify-center rounded-xl text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-700 cursor-grab active:cursor-grabbing disabled:cursor-not-allowed disabled:opacity-40"
        @keydown="handleKeydown($event, index)"
      >
        <el-icon><Rank /></el-icon>
      </button>
      <span class="min-w-0 flex-1">
        <span class="block truncate text-sm font-semibold text-gray-900">
          <span class="mr-1.5 text-xs font-semibold tabular-nums text-gray-400">{{ index + 1 }}</span>{{ library.name }}
        </span>
        <span v-if="library.summary" class="mt-1 block text-xs text-gray-500">{{ library.summary }}</span>
      </span>
    </li>
  </ol>
</template>
