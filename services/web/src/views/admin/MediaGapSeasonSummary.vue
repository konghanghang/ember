<script lang="ts">
import type { MediaGapCategory } from '@/types/api'

export const gapCategoryLabels: Record<MediaGapCategory, string> = {
  MIDDLE: '中间缺集',
  TAIL: '末尾缺集',
  COMPILATION: '疑似合集',
  NUMBERING: '疑似编号异常',
  REVIEW: '待复核',
  UNKNOWN: '未分类'
}
</script>

<script setup lang="ts">
import { computed } from 'vue'
import type { MediaGapItem, MediaGapReviewRequest } from '@/types/api'

const props = defineProps<{
  gaps: MediaGapItem[]
  busy: boolean
  reviewScope: 'season' | 'episode' | null
  detail?: boolean
  selectedId?: string
}>()
defineEmits<{ review: [gap: MediaGapItem, decision: MediaGapReviewRequest['decision']] }>()

// 统一使用集号，避免将最大编号与库存数量混淆。
const episodeCode = (episode: number) => `E${String(episode).padStart(2, '0')}`

// 只合并连续的缺失集号，过长的列表由原有集号按钮展开。
function episodeRanges(gaps: MediaGapItem[]) {
  const numbers = gaps.map(gap => gap.episode).sort((a, b) => a - b)
  const ranges: string[] = []
  for (let i = 0; i < numbers.length; i++) {
    if (ranges.length === 4) return ranges.join('、') + '…'
    const start = numbers[i]
    while (numbers[i + 1] === numbers[i] + 1) i++
    ranges.push(start === numbers[i] ? episodeCode(start) : `${episodeCode(start)}–${episodeCode(numbers[i])}`)
  }
  return ranges.join('、')
}

// 仅汇总本次查询返回的开放工单，历史记录的旧库存不能代表当前季。
const openGaps = computed(() => props.gaps.filter(gap => gap.status !== 'INGESTED' && gap.status !== 'IGNORED'))
const inventory = computed(() => {
  const gap = openGaps.value.find(item => item.category !== 'REVIEW')
  if (!gap) return ''
  return [
    gap.inventoryCount && `已收录 ${gap.inventoryCount} 集`,
    gap.maxEpisode && `最大集号 ${episodeCode(gap.maxEpisode)}`,
    gap.airedThrough && `已播至 ${episodeCode(gap.airedThrough)}`,
    gap.runtimeMinutes && `${gap.runtimeMinutes} 分钟`
  ].filter(Boolean).join(' · ')
})

// 同季可能只有部分工单异常，复核操作必须绑定对应分类的记录。
const groups = computed(() => {
  const categories = Object.keys(gapCategoryLabels) as MediaGapCategory[]
  return categories.flatMap(category => {
    const items = openGaps.value.filter(gap => (gap.category || 'UNKNOWN') === category)
    if (!items.length) return []
    // 编号冲突的映射位置属于单集，按选中项展示。
    const gap = items.find(item => item.id === props.selectedId) ?? items[0]
    const reviewable = category === 'COMPILATION' || category === 'NUMBERING'
    const label = gapCategoryLabels[category]
    const summary = props.detail ? label : `${label} ${items.length} 集 · ${episodeRanges(items)}`
    return [{ category, gap, summary, reviewable }]
  })
})
</script>

<template>
  <div v-if="groups.length" class="space-y-1 break-words text-xs leading-5 text-gray-600">
    <div v-if="inventory" class="text-gray-500">{{ inventory }}</div>
    <div v-for="{ category, gap, summary, reviewable } in groups" :key="category">
      <span class="font-medium" :class="{ 'text-amber-700': reviewable || category === 'REVIEW' }">{{ summary }}</span>
      <template v-if="category !== 'REVIEW'">
        <span v-if="gap.reviewDecision === 'CONFIRM'"> · 已确认</span>
        <span v-else-if="gap.reviewDecision === 'RESTORE'"> · 已恢复待补</span>
      </template>
      <div v-if="gap.categoryReason">
        <span v-if="category === 'NUMBERING' && !detail">{{ episodeCode(gap.episode) }} · </span>{{ gap.categoryReason }}
      </div>
      <div v-if="reviewScope && reviewable && gap.tmdbId" class="flex flex-wrap gap-x-4">
        <button
          v-if="reviewScope === 'season' && gap.reviewDecision !== 'CONFIRM'"
          type="button"
          class="cursor-pointer py-1 font-medium text-ember hover:underline disabled:opacity-50"
          :disabled="busy"
          @click="$emit('review', gap, 'CONFIRM')"
        >确认本季异常</button>
        <button
          type="button"
          class="cursor-pointer py-1 font-medium text-gray-700 hover:underline disabled:opacity-50"
          :disabled="busy"
          @click="$emit('review', gap, 'RESTORE')"
        >{{ reviewScope === 'season' ? '恢复本季待补' : `恢复 ${episodeCode(gap.episode)} 待补` }}</button>
      </div>
    </div>
  </div>
</template>
