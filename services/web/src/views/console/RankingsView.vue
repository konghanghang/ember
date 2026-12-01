<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Trophy, Film, VideoCamera, Timer, VideoPlay } from '@element-plus/icons-vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import { useAuthStore } from '@/store/auth'
import { getLatestRanking, getRankingHistory } from '@/api/console'
import { getRankingLibraryAllowlist, previewRanking, updateRankingLibraryAllowlist } from '@/api/admin'
import type { MediaLibraryOption, RankingItem, RankingPeriod, RankingResponse } from '@/types/api'
import { formatSlashedDateTime } from '@/utils/date'

const authStore = useAuthStore()

const period = ref<RankingPeriod>('daily')
const loading = ref(false)

const movies = ref<RankingItem[]>([])
const episodes = ref<RankingItem[]>([])
const mode = ref<'latest' | 'preview' | 'history'>('latest')
const snapshotAt = ref('')
const selectedDate = ref('')
const periodStart = ref('')
const periodEnd = ref('')
const allowlistDialogVisible = ref(false)
const allowlistLoaded = ref(!authStore.isAdmin)
const allowlistLoading = ref(false)
const allowlistLoadFailed = ref(false)
const allowlistSaving = ref(false)
const availableLibraries = ref<MediaLibraryOption[]>([])
const selectedLibraryIds = ref<string[]>([])
const invalidLibraryIds = ref<string[]>([])
const allowlistAppliesToAll = ref(true)
const canSaveAllowlist = computed(() => allowlistLoaded.value && !allowlistLoading.value && !allowlistLoadFailed.value && !allowlistSaving.value)

const rangeText = computed(() => {
  const start = periodStart.value || ''
  const end = periodEnd.value || ''
  if (start !== '' && start === end) return `${start}`
  if (start !== '' && end !== '') return `${start} ~ ${end}`
  return ''
})

// snapshotAt 已由 API 转为业务时区，按其字面分量展示，避免浏览器本地时区再次换算。
const rangeTextWithGeneration = computed(() => {
  if (!rangeText.value) return ''
  if (!snapshotAt.value) return rangeText.value
  return `${rangeText.value} · 生成于 ${formatSlashedDateTime(snapshotAt.value)}`
})

const periodTabs = computed(() => [
  { key: 'daily', label: '日榜' },
  { key: 'weekly', label: '周榜' }
])

const hasSelectedLibraries = computed(() => selectedLibraryIds.value.length > 0)
const selectedAllLibraries = computed(() => availableLibraries.value.length > 0 && selectedLibraryIds.value.length === availableLibraries.value.length)
const hasInvalidOnlyAllowlist = computed(() => !allowlistAppliesToAll.value && !hasSelectedLibraries.value && invalidLibraryIds.value.length > 0)
const selectedLibrarySet = computed(() => new Set(selectedLibraryIds.value))
const selectedLibraryNames = computed(() => {
  if (!hasSelectedLibraries.value) {
    return []
  }
  return availableLibraries.value
    .filter(item => selectedLibrarySet.value.has(item.id))
    .map(item => item.name)
})

const allowlistSummary = computed(() => {
  if (!allowlistLoaded.value) {
    if (allowlistLoading.value) {
      return '正在读取媒体库范围'
    }
    if (allowlistLoadFailed.value) {
      return '媒体库范围读取失败'
    }
    return '未读取媒体库范围'
  }
  if (hasInvalidOnlyAllowlist.value) {
    return '当前配置仅包含失效媒体库'
  }
  if (allowlistAppliesToAll.value && !hasSelectedLibraries.value) {
    return '当前按全部媒体库统计'
  }
  return `当前按 ${selectedLibraryIds.value.length} 个媒体库统计`
})

const isHistoryMode = computed(() => mode.value === 'history')
const isPreviewMode = computed(() => mode.value === 'preview')
const periodLabel = computed(() => (period.value === 'daily' ? '日榜' : '周榜'))
const modeLabel = computed(() => {
  if (isPreviewMode.value) return '预览结果'
  if (isHistoryMode.value) return '历史快照'
  return '最新榜单'
})

// 汇总当前榜单内的播放次数，避免在模板里重复遍历同一数组。
function sumPlayCount(items: RankingItem[]): number {
  return items.reduce((total, item) => total + item.playCount, 0)
}

const movieTotalPlays = computed(() => sumPlayCount(movies.value))
const episodeTotalPlays = computed(() => sumPlayCount(episodes.value))
const totalPlays = computed(() => movieTotalPlays.value + episodeTotalPlays.value)
const rankedItemCount = computed(() => movies.value.length + episodes.value.length)

function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '0m'
  const totalMinutes = Math.floor(seconds / 60)
  const hours = Math.floor(totalMinutes / 60)
  const minutes = totalMinutes % 60
  if (hours >= 24) {
    const days = Math.floor(hours / 24)
    const restHours = hours % 24
    return `${days}天${restHours}h${minutes}m`
  }
  if (hours > 0) return `${hours}h${minutes}m`
  return `${minutes}m`
}

function rankBadgeClass(rank: number): string {
  if (rank === 1) return 'border-amber-200 bg-amber-50 text-amber-800'
  if (rank === 2) return 'border-slate-200 bg-slate-100 text-slate-700'
  if (rank === 3) return 'border-orange-200 bg-orange-50 text-orange-700'
  return 'border-gray-200 bg-white text-gray-500'
}

/** 为榜单前三名提供克制的层级底色区分，强化头部条目的扫读辨识度。 */
function rankRowClass(rank: number): string {
  if (rank === 1) return 'border-amber-200/80 bg-gradient-to-r from-amber-50/50 via-white to-white hover:from-amber-50/80'
  if (rank === 2 || rank === 3) return 'border-gray-200/80 bg-gray-50/40 hover:bg-gray-50/80'
  return 'border-gray-100 bg-white hover:bg-stone-50/70'
}

function clearRankingState() {
  movies.value = []
  episodes.value = []
  snapshotAt.value = ''
  periodStart.value = ''
  periodEnd.value = ''
}

function applyAllowlistSettings(data?: {
  allowAll?: boolean
  libraryIds?: string[]
  libraries?: MediaLibraryOption[]
  invalidLibraryIds?: string[]
}) {
  allowlistAppliesToAll.value = data?.allowAll !== false
  availableLibraries.value = data?.libraries ?? []
  invalidLibraryIds.value = data?.invalidLibraryIds ?? []

  const validIds = new Set(availableLibraries.value.map(item => item.id))
  selectedLibraryIds.value = (data?.libraryIds ?? []).filter(id => validIds.has(id))
}

function applyRanking(source: 'latest' | 'preview' | 'history', res: RankingResponse) {
  mode.value = source
  snapshotAt.value = res.snapshotAt || ''
  periodStart.value = res.periodStart || ''
  periodEnd.value = res.periodEnd || ''
  movies.value = res.movies || []
  episodes.value = res.episodes || []
}

function toYMD(d: Date): string {
  const year = d.getFullYear()
  const month = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

async function fetchLatestAll() {
  loading.value = true
  mode.value = 'latest'
  try {
    const res = await getLatestRanking(period.value)
    applyRanking('latest', res)
  } catch (err) {
    clearRankingState()
    // 错误文案已由 request 拦截器统一弹出，这里只复位本地状态。
    // eslint-disable-next-line no-console
    console.error(err)
  } finally {
    loading.value = false
  }
}

async function runPreview() {
  if (!authStore.isAdmin) return

  loading.value = true
  try {
    const res = await previewRanking(period.value)
    applyRanking('preview', res)

    ElMessage.success('预览生成完成（不入库、不推送）')
  } catch (err) {
    // 错误文案已由 request 拦截器统一弹出，这里只复位本地状态。
    // eslint-disable-next-line no-console
    console.error(err)
  } finally {
    loading.value = false
  }
}

// 读取失败保留既有选择，并阻止将未确认的空列表保存为全库统计。
async function fetchRankingAllowlist(force = false): Promise<boolean> {
  if (!authStore.isAdmin) return false
  if (allowlistLoaded.value && !force) {
    return true
  }

  allowlistLoading.value = true
  allowlistLoadFailed.value = false
  try {
    const res = await getRankingLibraryAllowlist()
    applyAllowlistSettings(res.data)
    allowlistLoaded.value = true
    return true
  } catch (err) {
    allowlistLoadFailed.value = true
    // eslint-disable-next-line no-console
    console.error(err)
    return false
  } finally {
    allowlistLoading.value = false
  }
}

function openAllowlistDialog() {
  allowlistDialogVisible.value = true
  void fetchRankingAllowlist()
}

async function runHistory() {
  if (!selectedDate.value) {
    ElMessage.warning('请选择日期')
    return
  }

  loading.value = true
  try {
    const res = await getRankingHistory(period.value, selectedDate.value)
    applyRanking('history', res)
    ElMessage.success('历史数据已加载')
  } catch (err) {
    // 错误文案已由 request 拦截器统一弹出，这里只复位本地状态。
    // eslint-disable-next-line no-console
    console.error(err)
  } finally {
    loading.value = false
  }
}

async function handlePeriodChange() {
  // 切换日榜/周榜时，保持当前模式的语义
  if (!selectedDate.value) {
    selectedDate.value = toYMD(new Date())
  }

  if (mode.value === 'preview') {
    await runPreview()
    return
  }
  if (mode.value === 'history') {
    await runHistory()
    return
  }
  await fetchLatestAll()
}

// 仅保存成功读取后的范围，失败重试不会隐式清空服务端配置。
async function saveRankingAllowlist() {
  if (!authStore.isAdmin || !canSaveAllowlist.value) return

  allowlistSaving.value = true
  try {
    const nextLibraryIDs = selectedAllLibraries.value ? [] : selectedLibraryIds.value
    const res = await updateRankingLibraryAllowlist(nextLibraryIDs)
    applyAllowlistSettings(res.data)
    ElMessage.success(
      nextLibraryIDs.length === 0
        ? '已恢复为全部媒体库参与统计'
        : '排行榜统计媒体库已保存'
    )
    allowlistDialogVisible.value = false

    if (mode.value === 'preview') {
      await runPreview()
    }
  } catch (err) {
    // 错误文案已由 request 拦截器统一弹出，这里只复位本地状态。
    // eslint-disable-next-line no-console
    console.error(err)
  } finally {
    allowlistSaving.value = false
  }
}

// 显式恢复全库；未读到配置时不允许提交，保存失败时还原选择。
async function resetRankingAllowlistToAll() {
  if (!authStore.isAdmin || !canSaveAllowlist.value) return

  const previousSelected = [...selectedLibraryIds.value]
  const previousAllowAll = allowlistAppliesToAll.value
  const previousInvalid = [...invalidLibraryIds.value]
  selectedLibraryIds.value = []
  allowlistAppliesToAll.value = true
  invalidLibraryIds.value = []
  allowlistSaving.value = true
  try {
    const res = await updateRankingLibraryAllowlist([])
    applyAllowlistSettings(res.data)
    ElMessage.success('已恢复为全部媒体库参与统计')

    if (mode.value === 'preview') {
      await runPreview()
    }
  } catch (err) {
    selectedLibraryIds.value = previousSelected
    allowlistAppliesToAll.value = previousAllowAll
    invalidLibraryIds.value = previousInvalid
    // 错误文案已由 request 拦截器统一弹出，这里只复位本地状态。
    // eslint-disable-next-line no-console
    console.error(err)
  } finally {
    allowlistSaving.value = false
  }
}

onMounted(() => {
  selectedDate.value = toYMD(new Date())
  fetchLatestAll()
})
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard title="播放排行榜">
      <template #actions>
        <div class="flex w-full flex-col gap-3 md:w-auto md:flex-wrap md:items-center md:justify-end lg:flex-row">
          <div class="max-w-full overflow-x-auto">
            <EmberSegmentTabs
              v-model="period"
              :tabs="periodTabs"
              :full-width="false"
              ariaLabel="排行周期切换"
              @change="handlePeriodChange"
            />
          </div>

          <div class="w-full md:w-[172px]">
            <el-date-picker
              v-model="selectedDate"
              :type="period === 'daily' ? 'date' : 'week'"
              value-format="YYYY-MM-DD"
              :placeholder="period === 'daily' ? '选择日期' : '选择周'"
              :aria-label="period === 'daily' ? '选择榜单日期' : '选择榜单周'"
              class="w-full input-ember form-date"
              :disabled="loading"
            />
          </div>

          <button
            type="button"
            :disabled="loading"
            class="inline-flex h-[42px] cursor-pointer items-center justify-center rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors duration-200 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            @click="runHistory"
          >
            查看历史
          </button>

          <button
            v-if="isHistoryMode"
            type="button"
            :disabled="loading"
            class="inline-flex h-[42px] cursor-pointer items-center justify-center rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors duration-200 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            @click="fetchLatestAll"
          >
            返回最新
          </button>

          <button
            v-if="authStore.isAdmin"
            type="button"
            data-test="open-allowlist-dialog"
            class="inline-flex h-[42px] cursor-pointer items-center justify-center rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors duration-200 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            @click="openAllowlistDialog"
          >
            {{ allowlistLoading ? '读取中...' : '媒体库范围' }}
          </button>

          <button
            v-if="authStore.isAdmin"
            type="button"
            :disabled="loading"
            class="btn-ember inline-flex h-[42px] cursor-pointer items-center justify-center rounded-xl px-4 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-60"
            @click="runPreview"
          >
            {{ loading && isPreviewMode ? '预览生成中...' : '预览生成' }}
          </button>

          <button
            v-if="authStore.isAdmin && isPreviewMode"
            type="button"
            :disabled="loading"
            class="inline-flex h-[42px] cursor-pointer items-center justify-center rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors duration-200 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            @click="fetchLatestAll"
          >
            恢复最新
          </button>
        </div>
      </template>

      <div class="mt-4 flex flex-wrap items-center gap-2">
        <span
          class="inline-flex items-center rounded-full border px-3 py-1 text-xs font-semibold"
          :class="isPreviewMode
            ? 'border-amber-200 bg-amber-50 text-amber-800'
            : isHistoryMode
              ? 'border-sky-200 bg-sky-50 text-sky-800'
              : 'border-emerald-200 bg-emerald-50 text-emerald-800'"
        >
          {{ periodLabel }} · {{ modeLabel }}
        </span>
        <span
          class="inline-flex items-center rounded-full bg-gray-100 px-3 py-1 text-xs font-medium text-gray-700"
        >
          统计日期：{{ rangeTextWithGeneration || `${periodLabel}等待生成` }}
        </span>
        <span
          class="inline-flex items-center rounded-full bg-gray-100 px-3 py-1 text-xs font-medium text-gray-700"
        >
          总播放：{{ totalPlays }}
        </span>
        <span
          class="inline-flex items-center rounded-full bg-gray-100 px-3 py-1 text-xs font-medium text-gray-700"
        >
          上榜条目：{{ rankedItemCount }}
        </span>
        <span
          v-if="authStore.isAdmin"
          class="inline-flex items-center rounded-full bg-gray-100 px-3 py-1 text-xs font-medium text-gray-700"
        >
          媒体库：{{ allowlistSummary }}
        </span>
        <span
          v-if="invalidLibraryIds.length > 0"
          class="inline-flex items-center rounded-full bg-amber-50 px-3 py-1 text-xs font-medium text-amber-800"
        >
          有 {{ invalidLibraryIds.length }} 个失效媒体库
        </span>
        <span
          v-if="isPreviewMode"
          class="inline-flex items-center rounded-full bg-white px-3 py-1 text-xs font-medium text-gray-500 ring-1 ring-inset ring-gray-200"
        >
          预览不会入库或推送
        </span>
      </div>
    </EmberPageHeaderCard>

    <EmberFormDialog
      v-if="authStore.isAdmin"
      v-model="allowlistDialogVisible"
      title="配置统计媒体库"
      width="920px"
    >
      <div class="space-y-4">
        <div class="grid gap-3 md:grid-cols-3">
          <div class="rounded-2xl border border-gray-200 bg-stone-50 px-4 py-4">
            <p class="text-xs font-semibold tracking-wide text-gray-400">当前设置</p>
            <p class="mt-2 text-base font-semibold text-gray-900">{{ allowlistSummary }}</p>
            <p class="mt-1 text-xs leading-5 text-gray-500">
              {{ hasInvalidOnlyAllowlist ? '当前配置已失效，保存后会清理失效媒体库。' : '不选任何媒体库时，默认统计全部媒体库。' }}
            </p>
          </div>

          <div class="rounded-2xl border border-gray-200 bg-stone-50 px-4 py-4">
            <p class="text-xs font-semibold tracking-wide text-gray-400">已选媒体库</p>
            <p class="mt-2 text-base font-semibold text-gray-900">
              {{ hasSelectedLibraries ? `${selectedLibraryIds.length} 个` : '全部媒体库' }}
            </p>
            <p class="mt-1 text-xs leading-5 text-gray-500">
              {{ hasSelectedLibraries ? '当前只统计勾选项。' : '未限制媒体库范围。' }}
            </p>
          </div>

          <div class="rounded-2xl border border-gray-200 bg-stone-50 px-4 py-4">
            <p class="text-xs font-semibold tracking-wide text-gray-400">影响范围</p>
            <p class="mt-2 text-base font-semibold text-gray-900">日榜、周榜、预览、推送</p>
            <p class="mt-1 text-xs leading-5 text-gray-500">
              配置会同步影响排行榜生成和 Telegram 推送范围。
            </p>
          </div>
        </div>

        <div
          v-if="invalidLibraryIds.length > 0"
          class="rounded-2xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800"
        >
          当前配置包含 {{ invalidLibraryIds.length }} 个已失效媒体库，保存后会自动清理。
        </div>

        <div class="rounded-3xl border border-gray-200 bg-white">
          <div class="flex flex-wrap items-start justify-between gap-3 border-b border-gray-100 px-5 py-4">
            <div>
              <h2 class="text-base font-semibold text-gray-900">参与统计的媒体库</h2>
            </div>
            <div class="flex flex-wrap gap-2">
              <span class="inline-flex items-center rounded-full bg-gray-100 px-3 py-1 text-xs font-medium text-gray-700">
                可选 {{ availableLibraries.length }} 个
              </span>
              <span
                v-if="hasSelectedLibraries"
                class="inline-flex items-center rounded-full bg-ember/10 px-3 py-1 text-xs font-medium text-ember"
              >
                已选 {{ selectedLibraryIds.length }} 个
              </span>
            </div>
          </div>

          <div v-if="allowlistLoading" class="px-5 py-4">
            <el-skeleton :rows="3" animated />
          </div>

          <EmberEmptyStateCard
            v-else-if="allowlistLoadFailed"
            :icon="Trophy"
            tone="danger"
            title="媒体库列表读取失败"
            description="请重试；持续失败时检查 Emby 连接和访问权限。"
          >
            <template #actions>
              <button
                type="button"
                class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold"
                data-test="retry-allowlist"
                @click="fetchRankingAllowlist(true)"
              >
                重新读取
              </button>
            </template>
          </EmberEmptyStateCard>

          <EmberEmptyStateCard
            v-else-if="availableLibraries.length === 0"
            :icon="Trophy"
            tone="warning"
            title="当前没有可选媒体库"
            description="请先确认 Emby 已配置且媒体库列表可正常读取。"
          >
            <template #actions>
              <button
                type="button"
                class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold"
                data-test="retry-allowlist"
                @click="fetchRankingAllowlist(true)"
              >
                重新读取
              </button>
            </template>
          </EmberEmptyStateCard>

          <template v-else-if="availableLibraries.length > 0">
            <div class="max-h-[420px] overflow-y-auto px-5 py-4">
              <el-checkbox-group
                v-model="selectedLibraryIds"
                class="grid gap-3 md:grid-cols-2"
              >
                <label
                  v-for="library in availableLibraries"
                  :key="library.id"
                  class="flex cursor-pointer items-start gap-3 rounded-2xl border px-4 py-4 transition-colors duration-200"
                  :class="selectedLibrarySet.has(library.id)
                    ? 'border-ember/30 bg-ember/5'
                    : 'border-gray-200 bg-white hover:border-gray-300 hover:bg-stone-50/60'"
                >
                  <el-checkbox
                    :value="library.id"
                    :aria-label="`选择媒体库 ${library.name}`"
                    class="mt-1 !mr-0 shrink-0"
                  >
                    <span class="sr-only">{{ library.name }}</span>
                  </el-checkbox>
                  <div class="min-w-0 flex-1">
                    <div class="flex flex-wrap items-start justify-between gap-2">
                      <div class="min-w-0">
                        <p class="truncate text-sm font-semibold text-gray-900">{{ library.name }}</p>
                        <p class="mt-1 text-xs text-gray-500">
                          {{
                            library.type === 'movies'
                              ? '电影库'
                              : library.type === 'tvshows'
                              ? '剧集库'
                                : library.type || 'Unknown'
                          }}<span v-if="library.itemCount !== undefined"> · {{ library.itemCount }} 项</span>
                          <span class="text-gray-300"> · </span>
                          <span class="font-mono text-[11px] text-gray-400">{{ library.id }}</span>
                        </p>
                      </div>
                      <span
                        class="inline-flex items-center rounded-full px-2.5 py-1 text-xs font-medium"
                        :class="selectedLibrarySet.has(library.id)
                          ? 'bg-ember/10 text-ember'
                          : 'bg-stone-100 text-gray-500'"
                      >
                        {{ selectedLibrarySet.has(library.id) ? '已选择' : '未选择' }}
                      </span>
                    </div>
                  </div>
                </label>
              </el-checkbox-group>
            </div>

            <div
              v-if="selectedLibraryNames.length > 0"
              class="border-t border-gray-100 px-5 py-4"
            >
              <p class="text-xs font-semibold tracking-wide text-gray-400">当前已选</p>
              <div class="mt-3 flex flex-wrap gap-2">
                <span
                  v-for="name in selectedLibraryNames"
                  :key="name"
                  class="inline-flex items-center rounded-full bg-ember/10 px-3 py-1 text-xs font-medium text-ember"
                >
                  {{ name }}
                </span>
              </div>
            </div>
          </template>
        </div>
      </div>
      <template #footer>
        <div class="flex flex-wrap justify-end gap-3">
          <button
            type="button"
            class="inline-flex h-[42px] cursor-pointer items-center justify-center rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors duration-200 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            @click="allowlistDialogVisible = false"
          >
            取消
          </button>
          <button
            type="button"
            class="inline-flex h-[42px] cursor-pointer items-center justify-center rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors duration-200 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            :disabled="!canSaveAllowlist || (allowlistAppliesToAll && invalidLibraryIds.length === 0 && !hasSelectedLibraries)"
            @click="resetRankingAllowlistToAll"
          >
            恢复全库统计
          </button>
          <button
            type="button"
            class="btn-ember inline-flex h-[42px] cursor-pointer items-center justify-center rounded-xl px-4 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-60"
            :disabled="!canSaveAllowlist"
            @click="saveRankingAllowlist"
          >
            {{ allowlistSaving ? '保存中...' : '保存媒体库范围' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <el-skeleton v-if="loading" :rows="6" animated />

    <template v-else>
      <EmberEmptyStateCard
        v-if="movies.length === 0 && episodes.length === 0"
        :icon="Trophy"
        title="暂无播放数据"
      />

      <div v-else class="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <section class="overflow-hidden rounded-2xl border border-gray-100 bg-white shadow-sm">
          <div class="border-b border-gray-100 px-6 py-5">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="flex min-w-0 items-center gap-3">
                <div class="flex h-10 w-10 items-center justify-center rounded-2xl bg-ember/10 text-ember">
                  <el-icon :size="18"><Film /></el-icon>
                </div>
                <div class="min-w-0">
                  <h2 class="text-xl font-semibold text-gray-950">电影 TOP 10</h2>
                </div>
              </div>
              <div class="text-right">
                <p class="text-xs font-semibold tracking-wide text-gray-400">榜内播放</p>
                <p class="text-lg font-semibold tabular-nums text-gray-950">{{ movieTotalPlays }}</p>
              </div>
            </div>
          </div>

          <div class="p-4 md:p-5">
            <EmberEmptyStateCard
              v-if="movies.length === 0"
              :icon="Film"
              compact
              title="暂无电影排行"
              description="当前时间窗口内还没有电影上榜。"
            />

            <div v-else class="space-y-2">
              <article
                v-for="item in movies"
                :key="`${item.itemKey || item.itemName}-${item.rank}`"
                class="grid items-center gap-3 rounded-2xl border px-4 py-3 transition-colors duration-200 md:grid-cols-[52px_minmax(0,1fr)]"
                :class="rankRowClass(item.rank)"
              >
                <div class="flex items-center justify-center md:justify-start">
                  <span
                    class="inline-flex h-9 min-w-9 items-center justify-center rounded-full border px-2 text-sm font-semibold tabular-nums"
                    :class="rankBadgeClass(item.rank)"
                  >
                    {{ String(item.rank).padStart(2, '0') }}
                  </span>
                </div>
                <div class="min-w-0">
                  <h3 class="truncate text-sm font-semibold text-gray-900">{{ item.itemName }}</h3>
                  <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs tabular-nums text-gray-500">
                    <span class="inline-flex items-center">
                      <el-icon :size="12" class="mr-1 text-gray-400"><Timer /></el-icon>
                      <span>{{ formatDuration(item.duration) }}</span>
                    </span>
                    <span class="inline-flex items-center">
                      <el-icon :size="12" class="mr-1 text-gray-400"><VideoPlay /></el-icon>
                      <span>{{ item.playCount }} 次</span>
                    </span>
                  </div>
                </div>
              </article>
            </div>
          </div>
        </section>

        <section class="overflow-hidden rounded-2xl border border-gray-100 bg-white shadow-sm">
          <div class="border-b border-gray-100 px-6 py-5">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <div class="flex min-w-0 items-center gap-3">
                <div class="flex h-10 w-10 items-center justify-center rounded-2xl bg-gray-100 text-gray-700">
                  <el-icon :size="18"><VideoCamera /></el-icon>
                </div>
                <div class="min-w-0">
                  <h2 class="text-xl font-semibold text-gray-950">剧集 TOP 10</h2>
                </div>
              </div>
              <div class="text-right">
                <p class="text-xs font-semibold tracking-wide text-gray-400">榜内播放</p>
                <p class="text-lg font-semibold tabular-nums text-gray-950">{{ episodeTotalPlays }}</p>
              </div>
            </div>
          </div>

          <div class="p-4 md:p-5">
            <EmberEmptyStateCard
              v-if="episodes.length === 0"
              :icon="VideoCamera"
              compact
              title="暂无剧集排行"
              description="当前时间窗口内还没有剧集上榜。"
            />

            <div v-else class="space-y-2">
              <article
                v-for="item in episodes"
                :key="`${item.itemKey || item.itemName}-${item.rank}`"
                class="grid items-center gap-3 rounded-2xl border px-4 py-3 transition-colors duration-200 md:grid-cols-[52px_minmax(0,1fr)]"
                :class="rankRowClass(item.rank)"
              >
                <div class="flex items-center justify-center md:justify-start">
                  <span
                    class="inline-flex h-9 min-w-9 items-center justify-center rounded-full border px-2 text-sm font-semibold tabular-nums"
                    :class="rankBadgeClass(item.rank)"
                  >
                    {{ String(item.rank).padStart(2, '0') }}
                  </span>
                </div>
                <div class="min-w-0">
                  <h3 class="truncate text-sm font-semibold text-gray-900">{{ item.itemName }}</h3>
                  <div class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs tabular-nums text-gray-500">
                    <span class="inline-flex items-center">
                      <el-icon :size="12" class="mr-1 text-gray-400"><Timer /></el-icon>
                      <span>{{ formatDuration(item.duration) }}</span>
                    </span>
                    <span class="inline-flex items-center">
                      <el-icon :size="12" class="mr-1 text-gray-400"><VideoPlay /></el-icon>
                      <span>{{ item.playCount }} 次</span>
                    </span>
                  </div>
                </div>
              </article>
            </div>
          </div>
        </section>
      </div>
    </template>
  </div>
</template>
