<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import { getDefaultMediaLibraryOrder, updateDefaultMediaLibraryOrder } from '@/api/admin'
import MediaLibrarySortGrid, { type MediaLibrarySortCard } from '@/components/console/MediaLibrarySortGrid.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import { formatMediaLibrarySummary } from '@/utils/media-library'
import type { MediaLibraryOption } from '@/types/api'
import type { DefaultOrderApply } from './useDefaultOrderApply'

const props = defineProps<{ apply: DefaultOrderApply }>()

const libraries = ref<MediaLibraryOption[]>([])
const draft = ref<MediaLibraryOption[]>([])
const configured = ref(false)
const loading = ref(false)
const loadFailed = ref(false)
const saving = ref(false)

const dirty = computed(() =>
  draft.value.map(item => item.id).join('\0') !== libraries.value.map(item => item.id).join('\0')
)
const sortCards = computed<MediaLibrarySortCard[]>(() =>
  draft.value.map(item => ({ id: item.id, name: item.name, summary: formatMediaLibrarySummary(item) }))
)
const canApply = computed(() => configured.value && !dirty.value && !saving.value && !props.apply.busy)

/** 用接口返回覆盖已加载顺序与草稿。 */
const applyOrder = (order: { configured: boolean; libraries: MediaLibraryOption[] }) => {
  configured.value = order.configured
  libraries.value = [...order.libraries]
  draft.value = [...order.libraries]
}

const load = async () => {
  loading.value = true
  try {
    const res = await getDefaultMediaLibraryOrder()
    applyOrder(res.data)
    loadFailed.value = false
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

const move = (from: number, to: number) => {
  if (from === to || from < 0 || to < 0 || from >= draft.value.length || to >= draft.value.length) return
  const next = [...draft.value]
  const [item] = next.splice(from, 1)
  next.splice(to, 0, item)
  draft.value = next
}

const reset = () => {
  draft.value = [...libraries.value]
}

/** 提交完整顺序；失败时保留草稿，错误由请求拦截器提示（含库列表已变化的 400）。 */
const save = async () => {
  if (!dirty.value || saving.value) return
  saving.value = true
  try {
    const res = await updateDefaultMediaLibraryOrder(draft.value.map(item => item.id))
    applyOrder(res.data)
    ElMessage.success('默认顺序已保存')
  } catch {
    // 拦截器已提示，草稿保留供管理员刷新后重试。
  } finally {
    saving.value = false
  }
}

const applyToExistingUsers = () => {
  if (!canApply.value) return
  void props.apply.start()
}

onMounted(() => {
  void load()
})
</script>

<template>
  <div data-test="default-library-order">
    <div class="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
      <div class="flex min-h-[1.5rem] items-center gap-2">
        <span
          v-if="!loading && !loadFailed && !configured"
          class="rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-500"
        >
          未配置
        </span>
        <span v-if="dirty" class="text-xs font-medium text-amber-700" data-test="default-order-dirty">有未保存更改</span>
      </div>
      <div class="flex flex-wrap items-center justify-end gap-3">
        <button
          type="button"
          data-test="default-order-reset"
          class="h-10 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="!dirty || saving"
          @click="reset"
        >
          重置
        </button>
        <button
          type="button"
          data-test="default-order-apply"
          class="h-10 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="!canApply"
          @click="applyToExistingUsers"
        >
          应用到所有现有用户
        </button>
        <button
          type="button"
          data-test="default-order-save"
          class="btn-ember h-10 rounded-xl px-5 text-sm font-semibold cursor-pointer disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="!dirty || saving"
          @click="save"
        >
          {{ saving ? '保存中...' : '保存顺序' }}
        </button>
      </div>
    </div>

    <div class="mt-4">
      <div v-if="loading && libraries.length === 0" class="py-6 text-center text-sm text-gray-400">读取中...</div>
      <EmberEmptyStateCard v-else-if="loadFailed" compact tone="danger" title="媒体库读取失败">
        <template #actions>
          <button
            type="button"
            data-test="default-order-reload"
            class="inline-flex h-10 items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer"
            @click="load"
          >
            <el-icon><Refresh /></el-icon>
            重新读取
          </button>
        </template>
      </EmberEmptyStateCard>
      <EmberEmptyStateCard v-else-if="draft.length === 0" compact title="暂无媒体库" />
      <MediaLibrarySortGrid v-else :items="sortCards" :disabled="saving" @move="move" />
    </div>

    <div v-if="apply.statusText" class="mt-4 border-t border-gray-100 pt-4" data-test="default-order-apply-status">
      <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <span class="text-xs tabular-nums text-gray-600">{{ apply.statusText }}</span>
        <button
          v-if="apply.canRetry"
          type="button"
          data-test="default-order-retry"
          class="inline-flex h-9 items-center gap-1.5 self-start rounded-xl border border-gray-200 bg-white px-3 text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer disabled:cursor-not-allowed disabled:opacity-60 sm:self-auto"
          :disabled="apply.retrying || apply.applying"
          @click="apply.retryFailed"
        >
          <el-icon><Refresh /></el-icon>
          {{ apply.retrying ? '重试中...' : '重试失败' }}
        </button>
      </div>
      <div
        v-if="apply.failures.length > 0"
        class="mt-3 space-y-1.5 rounded-xl border border-red-100 bg-red-50/60 p-3"
        data-test="default-order-failures"
      >
        <div
          v-for="item in apply.failures"
          :key="item.userId"
          class="grid gap-1 text-xs md:grid-cols-[minmax(8rem,12rem)_1fr] md:gap-3"
        >
          <span class="min-w-0 truncate font-medium text-gray-800">{{ item.username || item.userId }}</span>
          <span class="text-red-600 md:text-right">{{ item.error }}</span>
        </div>
        <div v-if="apply.hiddenFailureCount > 0" class="text-xs text-red-500">另有 {{ apply.hiddenFailureCount }} 个失败用户</div>
      </div>
    </div>
  </div>
</template>
