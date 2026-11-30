<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import type { Component, ComponentPublicInstance } from 'vue'

type SegmentTab = {
  key: string
  label: string
  icon?: Component
}

const props = withDefaults(defineProps<{
  modelValue: string
  tabs: SegmentTab[]
  fullWidth?: boolean
  /** 所有断点都撑满父容器并均分分段（如侧边栏分区切换）；默认只在 lg 以下撑满 */
  stretch?: boolean
  /** 与筛选输入框同高（--ember-field-height，42px），用于和日期 / 下拉字段并排放置 */
  fieldHeight?: boolean
  ariaLabel: string
}>(), {
  fullWidth: true,
  stretch: false,
  fieldHeight: false
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
  change: [value: string]
}>()

const rootRef = ref<HTMLDivElement | null>(null)
const tabRefs = ref<Array<HTMLButtonElement | null>>([])

const activeIndex = computed(() => {
  const index = props.tabs.findIndex((tab) => tab.key === props.modelValue)
  return index >= 0 ? index : 0
})

const handleSelect = (value: string) => {
  if (value === props.modelValue) return
  emit('update:modelValue', value)
  emit('change', value)
}

// 模板 ref 回调拿到的可能是元素或组件实例；只保留真实按钮元素，其余置空。
const setTabRef = (index: number, element: Element | ComponentPublicInstance | null) => {
  tabRefs.value[index] = element instanceof HTMLButtonElement ? element : null
}

const focusTab = (index: number) => {
  nextTick(() => {
    tabRefs.value[index]?.focus()
  })
}

const selectTabByIndex = (index: number, options?: { focus?: boolean }) => {
  const target = props.tabs[index]
  if (!target) return
  handleSelect(target.key)
  if (options?.focus) {
    focusTab(index)
  }
}

const moveFocus = (offset: number) => {
  if (props.tabs.length === 0) return
  const nextIndex = (activeIndex.value + offset + props.tabs.length) % props.tabs.length
  selectTabByIndex(nextIndex, { focus: true })
}

/**
 * 窄屏下分段条会横向滚动；把指定分段滚到可视区内，避免选中项停留在视口外。
 * 只调整容器自身的 scrollLeft，不用 scrollIntoView，防止带动页面纵向滚动。
 */
const scrollTabIntoView = (index: number) => {
  const root = rootRef.value
  const tab = tabRefs.value[index]
  if (!root || !tab) return

  const tabStart = tab.offsetLeft
  const tabEnd = tabStart + tab.offsetWidth
  const viewStart = root.scrollLeft
  const viewEnd = viewStart + root.clientWidth

  if (tabStart < viewStart) {
    root.scrollLeft = tabStart
  } else if (tabEnd > viewEnd) {
    root.scrollLeft = tabEnd - root.clientWidth
  }
}

// 选中项由外部路由或键盘切换驱动时，同步把它滚入可视区。
watch(activeIndex, (index) => scrollTabIntoView(index), { flush: 'post' })
onMounted(() => scrollTabIntoView(activeIndex.value))

const handleKeydown = (event: KeyboardEvent) => {
  switch (event.key) {
    case 'ArrowRight':
      event.preventDefault()
      moveFocus(1)
      break
    case 'ArrowLeft':
      event.preventDefault()
      moveFocus(-1)
      break
    case 'Home':
      event.preventDefault()
      selectTabByIndex(0, { focus: true })
      break
    case 'End':
      event.preventDefault()
      selectTabByIndex(props.tabs.length - 1, { focus: true })
      break
    default:
      break
  }
}
</script>

<template>
  <div
    ref="rootRef"
    :class="[
      'relative inline-flex max-w-full overflow-x-auto rounded-2xl bg-slate-100 p-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden',
      props.stretch ? 'w-full' : props.fullWidth ? 'w-full lg:w-auto' : 'w-auto',
      props.fieldHeight ? 'h-[var(--ember-field-height)] items-stretch' : ''
    ]"
    role="radiogroup"
    aria-orientation="horizontal"
    :aria-label="props.ariaLabel"
  >
    <button
      v-for="(tab, index) in props.tabs"
      :key="tab.key"
      :ref="(element) => setTabRef(index, element)"
      type="button"
      role="radio"
      :aria-checked="props.modelValue === tab.key"
      :tabindex="activeIndex === index ? 0 : -1"
      class="flex shrink-0 cursor-pointer items-center justify-center gap-2 rounded-xl px-4 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-4 focus-visible:ring-ember/10"
      :class="[
        props.fieldHeight ? 'py-0' : 'py-2.5',
        props.stretch ? 'flex-1' : props.fullWidth ? 'flex-1 lg:flex-none' : '',
        props.modelValue === tab.key ? 'bg-white text-slate-900 shadow-sm' : 'text-slate-500 hover:text-slate-700'
      ]"
      @click="handleSelect(tab.key)"
      @keydown="handleKeydown"
    >
      <el-icon v-if="tab.icon"><component :is="tab.icon" /></el-icon>
      <span class="whitespace-nowrap">{{ tab.label }}</span>
    </button>
  </div>
</template>
