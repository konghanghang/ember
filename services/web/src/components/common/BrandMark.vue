<script setup lang="ts">
/**
 * Ember 品牌标识：票根轮廓图形 + 字标。
 * 首页导航、控制台侧边栏共用，避免两处各画一套 logo。
 */
withDefaults(defineProps<{
  /** 是否显示 "Ember" 字标；收起状态或空间不足时只保留图形 */
  showWordmark?: boolean
  /** 尺寸档位：默认 md 用于顶栏/侧边栏，sm 用于页脚收口 */
  size?: 'sm' | 'md'
}>(), {
  showWordmark: true,
  size: 'md',
})
</script>

<template>
  <span class="inline-flex items-center text-gray-900" :class="size === 'sm' ? 'gap-2' : 'gap-2.5'">
    <svg class="shrink-0" :class="size === 'sm' ? 'h-5 w-5' : 'h-7 w-7'" viewBox="0 0 28 28" aria-hidden="true">
      <!-- 两侧半圆缺口表示票根打孔 -->
      <path
        d="M6 3h16a3 3 0 0 1 3 3v5.2a2.8 2.8 0 0 0 0 5.6V22a3 3 0 0 1-3 3H6a3 3 0 0 1-3-3v-5.2a2.8 2.8 0 0 0 0-5.6V6a3 3 0 0 1 3-3Z"
        fill="#B3141D"
      />
      <path d="M10.5 9h7M10.5 14h5.5M10.5 19h7M10.5 9v10" stroke="#fff" stroke-width="2.2" stroke-linecap="round" fill="none" />
    </svg>
    <span v-if="showWordmark" class="font-black tracking-tight" :class="size === 'sm' ? 'text-base' : 'text-xl'">Ember</span>
  </span>
</template>
