<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { ArrowDown, ArrowUp } from '@element-plus/icons-vue'
import { getUserMediaLibraryOrder, updateUserMediaLibraryOrder } from '@/api/console'
import type { UserMediaLibraryOrderItem } from '@/types/api'

const props = withDefaults(defineProps<{ active: boolean; reloadKey?: number }>(), { reloadKey: 0 })

const libraries = ref<UserMediaLibraryOrderItem[]>([])
const savedIds = ref<string[]>([])
const loading = ref(false)
const saving = ref(false)
const loadFailed = ref(false)
const loadedOnce = ref(false)

const currentIds = computed(() => libraries.value.map(item => item.id))
const dirty = computed(() => currentIds.value.join('\0') !== savedIds.value.join('\0'))

const applyOrder = (items: UserMediaLibraryOrderItem[]) => {
  libraries.value = [...items]
  savedIds.value = items.map(item => item.id)
}

/** 顺序以 Emby 实时返回为准；读取失败保留重试入口，不影响页面其他区域。 */
const load = async () => {
  loading.value = true
  try {
    const res = await getUserMediaLibraryOrder()
    applyOrder(res.data.libraries)
    loadFailed.value = false
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
    loadedOnce.value = true
  }
}

const move = (index: number, delta: -1 | 1) => {
  const target = index + delta
  if (target < 0 || target >= libraries.value.length) return
  const next = [...libraries.value]
  ;[next[index], next[target]] = [next[target], next[index]]
  libraries.value = next
}

const revert = () => {
  const byId = new Map(libraries.value.map(item => [item.id, item]))
  libraries.value = savedIds.value
    .map(id => byId.get(id))
    .filter((item): item is UserMediaLibraryOrderItem => item !== undefined)
}

const save = async () => {
  saving.value = true
  try {
    const res = await updateUserMediaLibraryOrder(currentIds.value)
    applyOrder(res.data.libraries)
    ElMessage.success('显示顺序已保存')
  } catch {
    ElMessage.warning('保存失败，请刷新后重试')
  } finally {
    saving.value = false
  }
}

// 切到媒体库页签时才首次读取，避免账户中心每次打开都请求 Emby。
watch(
  () => props.active,
  (active) => {
    if (active && !loadedOnce.value && !loading.value) load()
  },
  { immediate: true }
)

// 可见媒体库变化后重新读取，保证列表与当前可见库一致。
watch(
  () => props.reloadKey,
  () => {
    if (loadedOnce.value && !loading.value) load()
  }
)
</script>

<template>
  <section
    class="space-y-3 border-t border-gray-100 pt-5"
    data-test="account-media-library-order"
    v-loading="loading"
  >
    <div class="flex items-center justify-between gap-3">
      <h3 class="text-sm font-semibold text-gray-900">显示顺序</h3>
      <p v-if="dirty" class="text-xs font-medium text-amber-700">有未保存更改</p>
    </div>

    <div
      v-if="loadFailed"
      class="flex items-center justify-between gap-3 rounded-xl border border-gray-200 bg-gray-50 px-4 py-3 text-sm text-gray-600"
    >
      <span>显示顺序暂时无法读取</span>
      <button
        type="button"
        data-test="library-order-retry"
        class="rounded-xl border border-gray-200 bg-white px-3 py-1.5 text-xs font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer"
        @click="load"
      >
        重新加载
      </button>
    </div>

    <template v-else-if="libraries.length > 0">
      <ol class="divide-y divide-gray-100 overflow-hidden rounded-2xl border border-gray-200 bg-white">
        <li
          v-for="(library, index) in libraries"
          :key="library.id"
          data-test="library-order-row"
          :data-library-id="library.id"
          class="flex items-center gap-3 px-4 py-3"
        >
          <span class="w-6 shrink-0 text-xs font-semibold tabular-nums text-gray-400">{{ index + 1 }}</span>
          <span class="min-w-0 flex-1 truncate text-sm font-semibold text-gray-900">{{ library.name }}</span>
          <button
            type="button"
            :aria-label="`上移 ${library.name}`"
            class="flex h-8 w-8 items-center justify-center rounded-xl text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 cursor-pointer disabled:cursor-not-allowed disabled:opacity-40"
            :disabled="index === 0 || saving"
            @click="move(index, -1)"
          >
            <el-icon><ArrowUp /></el-icon>
          </button>
          <button
            type="button"
            :aria-label="`下移 ${library.name}`"
            class="flex h-8 w-8 items-center justify-center rounded-xl text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 cursor-pointer disabled:cursor-not-allowed disabled:opacity-40"
            :disabled="index === libraries.length - 1 || saving"
            @click="move(index, 1)"
          >
            <el-icon><ArrowDown /></el-icon>
          </button>
        </li>
      </ol>

      <div class="flex flex-col-reverse gap-3 sm:flex-row sm:justify-end">
        <button
          type="button"
          data-test="library-order-revert"
          class="h-11 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 cursor-pointer disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="!dirty || saving"
          @click="revert"
        >
          撤销
        </button>
        <button
          type="button"
          data-test="library-order-save"
          class="btn-ember h-11 rounded-xl px-5 text-sm font-semibold cursor-pointer disabled:cursor-not-allowed disabled:opacity-60"
          :disabled="!dirty || saving"
          @click="save"
        >
          {{ saving ? '保存中...' : '保存顺序' }}
        </button>
      </div>
    </template>
  </section>
</template>
