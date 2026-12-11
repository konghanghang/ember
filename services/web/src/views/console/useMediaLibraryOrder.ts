import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { getUserMediaLibraryOrder, updateUserMediaLibraryOrder } from '@/api/console'
import type { UserMediaLibraryOrderItem } from '@/types/api'

/**
 * 首页媒体库顺序：以 Emby 实时返回为准，排序模式下维护草稿，保存成功后回到浏览态。
 * `active` 为真时才首次读取；`reloadKey` 变化（可见库保存后）重新读取。
 */
export function useMediaLibraryOrder(active: () => boolean, reloadKey: () => number) {
  const libraries = ref<UserMediaLibraryOrderItem[]>([])
  const draft = ref<UserMediaLibraryOrderItem[]>([])
  const sorting = ref(false)
  const loading = ref(false)
  const saving = ref(false)
  const loadFailed = ref(false)
  const loadedOnce = ref(false)

  /** 库 ID → 首页位置；未读取或读取失败时为空，调用方按原顺序展示。 */
  const orderIndex = computed(() => new Map(libraries.value.map((item, index) => [item.id, index])))

  const dirty = computed(() =>
    draft.value.map(item => item.id).join('\0') !== libraries.value.map(item => item.id).join('\0')
  )

  const load = async () => {
    loading.value = true
    try {
      const res = await getUserMediaLibraryOrder()
      libraries.value = [...res.data.libraries]
      loadFailed.value = false
    } catch {
      loadFailed.value = true
    } finally {
      loading.value = false
      loadedOnce.value = true
    }
  }

  /** 进入排序模式；顺序尚未读到时先读取，失败则提示并留在浏览态。 */
  const startSorting = async () => {
    if (!loadedOnce.value || loadFailed.value) {
      await load()
    }
    if (loadFailed.value) {
      ElMessage.warning('显示顺序暂时无法读取，请稍后重试')
      return
    }
    draft.value = [...libraries.value]
    sorting.value = true
  }

  const move = (from: number, to: number) => {
    if (from === to || from < 0 || to < 0 || from >= draft.value.length || to >= draft.value.length) return
    const next = [...draft.value]
    const [item] = next.splice(from, 1)
    next.splice(to, 0, item)
    draft.value = next
  }

  const cancelSorting = () => {
    sorting.value = false
    draft.value = []
  }

  /** 提交完整顺序；失败时留在排序模式保留草稿，便于刷新后重试。 */
  const saveSorting = async () => {
    saving.value = true
    try {
      const res = await updateUserMediaLibraryOrder(draft.value.map(item => item.id))
      libraries.value = [...res.data.libraries]
      cancelSorting()
      ElMessage.success('显示顺序已保存')
    } catch {
      ElMessage.warning('保存失败，请刷新后重试')
    } finally {
      saving.value = false
    }
  }

  // 切到媒体库页签时才首次读取，避免账户中心每次打开都请求 Emby。
  watch(
    active,
    (isActive) => {
      if (isActive && !loadedOnce.value && !loading.value) void load()
    },
    { immediate: true }
  )

  // 可见媒体库变化后重新读取，保证顺序与当前可见库一致。
  watch(reloadKey, () => {
    if (loadedOnce.value && !loading.value) void load()
  })

  return {
    libraries,
    draft,
    sorting,
    loading,
    saving,
    orderIndex,
    dirty,
    startSorting,
    move,
    cancelSorting,
    saveSorting
  }
}
