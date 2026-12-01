<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Refresh, VideoPlay } from '@element-plus/icons-vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { addDays, endOfMonthLocal, formatDateLocal, startOfMonthLocal, startOfWeekLocal } from '@/utils/date'
import { useAuthStore } from '@/store/auth'
import { getGlobalTVCalendar } from '@/api/console'
import { syncTVCalendar } from '@/api/admin'
import type { TVCalendarStatus, TVCalendarWeeklyData } from '@/types/api'

const authStore = useAuthStore()
const isAdmin = computed(() => authStore.isAdmin)

const loading = ref(false)
const refreshing = ref(false)
const calendarError = ref('')

const todayDate = formatDateLocal(new Date())
const calendarData = ref<TVCalendarWeeklyData>({ dateRange: '', days: [] })
const dayRowRefs = ref<Record<string, HTMLElement | null>>({})
const failedPosterKeys = ref<Record<string, boolean>>({})

const filters = reactive({
  weekDate: todayDate,
  status: '' as TVCalendarStatus | ''
})

/** 缓存当前周未按状态过滤时的各状态数量，切筛选时仍能直观看到本周分布。 */
const cachedWeekCounts = ref<{
  dateRange: string
  counts: Record<TVCalendarStatus | '', number>
} | null>(null)

const statusOptions: Array<{
  label: string
  value: TVCalendarStatus | ''
  dotClass: string
}> = [
  { label: '全部', value: '', dotClass: 'bg-gray-400' },
  { label: '今日播出', value: 'today', dotClass: 'bg-amber-500' },
  { label: '已入库', value: 'ready', dotClass: 'bg-emerald-500' },
  { label: '缺失', value: 'missing', dotClass: 'bg-red-500' },
  { label: '待播', value: 'upcoming', dotClass: 'bg-gray-400' }
]

const selectableRange = computed(() => {
  const now = new Date()
  const currentMonthStart = startOfMonthLocal(now)
  const previousMonthLastDay = addDays(currentMonthStart, -1)
  const min = startOfWeekLocal(previousMonthLastDay)
  const max = endOfMonthLocal(now)
  max.setHours(23, 59, 59, 999)
  return { min, max }
})

const dayColumns = computed(() => calendarData.value.days || [])
const totalItems = computed(() => dayColumns.value.reduce((sum, day) => sum + day.items.length, 0))
const activeDayCount = computed(() => dayColumns.value.filter((day) => day.items.length > 0).length)
const hasCalendarItems = computed(() => totalItems.value > 0)
const isViewingToday = computed(() => filters.weekDate === todayDate)

function countItemsByStatus(days: TVCalendarWeeklyData['days'], status: TVCalendarStatus): number {
  return days.reduce(
    (sum, day) => sum + day.items.filter((item) => item.status === status).length,
    0
  )
}

/** 获取某个状态胶囊的展示数量；跨周且处于单状态筛选态时仅展示当前激活态计数。 */
function getStatusCount(status: TVCalendarStatus | ''): number | null {
  if (cachedWeekCounts.value && cachedWeekCounts.value.dateRange === calendarData.value.dateRange) {
    return cachedWeekCounts.value.counts[status]
  }
  if (filters.status === '' || filters.status === status) {
    return status === '' ? totalItems.value : countItemsByStatus(dayColumns.value, status)
  }
  return null
}

function extractErrorMessage(error: unknown, fallback: string): string {
  const message = (error as { response?: { data?: { error?: string } } })?.response?.data?.error
  if (typeof message === 'string' && message.trim()) {
    return message.trim()
  }
  return fallback
}

function statusText(status: TVCalendarStatus): string {
  switch (status) {
    case 'ready':
      return '已入库'
    case 'today':
      return '今日播出'
    case 'missing':
      return '缺失'
    case 'upcoming':
      return '待播'
    default:
      return status
  }
}

function getPosterFallback(name: string): string {
  const value = name.trim()
  if (!value) {
    return 'TV'
  }
  return value.slice(0, 1).toUpperCase()
}

function posterKey(tmdbId: string, posterUrl?: string): string {
  return `${tmdbId}::${posterUrl || ''}`
}

function canRenderPoster(tmdbId: string, posterUrl?: string): boolean {
  if (!posterUrl) {
    return false
  }
  return !failedPosterKeys.value[posterKey(tmdbId, posterUrl)]
}

function handlePosterError(tmdbId: string, posterUrl?: string): void {
  if (!posterUrl) {
    return
  }
  failedPosterKeys.value[posterKey(tmdbId, posterUrl)] = true
}

function statusChipClass(value: TVCalendarStatus | ''): string {
  return value === filters.status
    ? 'tv-status-chip tv-status-chip-active'
    : 'tv-status-chip'
}

function statusBadgeClass(status: TVCalendarStatus): string {
  switch (status) {
    case 'ready':
      return 'tv-status-badge tv-status-badge-ready'
    case 'today':
      return 'tv-status-badge tv-status-badge-today'
    case 'missing':
      return 'tv-status-badge tv-status-badge-missing'
    default:
      return 'tv-status-badge tv-status-badge-upcoming'
  }
}

function dayDateNumber(date: string): string {
  const [year, month, day] = date.split('-')
  if (!year || !month || !day) {
    return date
  }
  return day
}

function dayDateMonth(date: string): string {
  const [year, month] = date.split('-')
  if (!year || !month) {
    return ''
  }
  return `${Number(month)}月`
}

function isWeekDateDisabled(date: Date): boolean {
  const value = new Date(date)
  value.setHours(0, 0, 0, 0)
  return value < selectableRange.value.min || value > selectableRange.value.max
}

function setDayRowRef(date: string, element: HTMLElement | null): void {
  if (element) {
    dayRowRefs.value[date] = element
    return
  }
  delete dayRowRefs.value[date]
}

async function scrollToWeekDate(date: string): Promise<void> {
  await nextTick()
  const reduceMotion = typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
  requestAnimationFrame(() => {
    dayRowRefs.value[date]?.scrollIntoView({
      behavior: reduceMotion ? 'auto' : 'smooth',
      block: 'start'
    })
  })
}

async function fetchCalendar(targetDate?: string): Promise<void> {
  loading.value = true
  calendarError.value = ''
  let shouldScroll = false
  try {
    const params = {
      weekDate: filters.weekDate,
      status: filters.status || undefined
    }
    const res = await getGlobalTVCalendar(params)
    const nextData = res.data || { dateRange: '', days: [] }
    calendarData.value = nextData
    if (!filters.status) {
      const days = nextData.days || []
      cachedWeekCounts.value = {
        dateRange: nextData.dateRange,
        counts: {
          '': days.reduce((sum, day) => sum + day.items.length, 0),
          today: countItemsByStatus(days, 'today'),
          ready: countItemsByStatus(days, 'ready'),
          missing: countItemsByStatus(days, 'missing'),
          upcoming: countItemsByStatus(days, 'upcoming')
        }
      }
    }
    shouldScroll = Boolean(targetDate)
  } catch (error) {
    calendarData.value = { dateRange: '', days: [] }
    calendarError.value = extractErrorMessage(error, '读取追剧日历失败')
  } finally {
    loading.value = false
    if (shouldScroll && targetDate) {
      await scrollToWeekDate(targetDate)
    }
  }
}

async function loadAll(): Promise<void> {
  await fetchCalendar()
}

async function handleSync(): Promise<void> {
  if (!authStore.isAdmin) return

  refreshing.value = true
  try {
    const res = await syncTVCalendar({ force: false, weekOffsets: [0, 1] })
    ElMessage.success(`同步完成，处理 ${res.count} 条`)
    await fetchCalendar()
  } catch (error) {
    ElMessage.error(extractErrorMessage(error, '手动同步失败'))
  } finally {
    refreshing.value = false
  }
}

async function changeStatus(status: TVCalendarStatus | ''): Promise<void> {
  filters.status = status
  await fetchCalendar()
}

async function changeWeekDate(): Promise<void> {
  await fetchCalendar(filters.weekDate)
}

async function jumpToToday(): Promise<void> {
  filters.weekDate = todayDate
  await fetchCalendar(todayDate)
}

onMounted(() => {
  void loadAll()
})
</script>

<template>
  <div class="tv-calendar-shell space-y-5">
    <EmberPageHeaderCard title="追剧日历">
      <template #titleSuffix>
        <span
          v-if="!loading"
          class="rounded-full bg-gray-100 px-2.5 py-1 text-xs font-medium tabular-nums text-gray-600"
        >
          本周 {{ totalItems }} 集 · {{ activeDayCount }} 天有更
        </span>
      </template>

      <template #actions>
        <div class="flex w-full flex-wrap items-center justify-end gap-2.5 sm:w-auto">
          <div class="w-full sm:w-[168px]">
            <el-date-picker
              v-model="filters.weekDate"
              type="date"
              value-format="YYYY-MM-DD"
              format="YYYY-MM-DD"
              placeholder="定位日期"
              aria-label="定位日期"
              :clearable="false"
              :disabled-date="isWeekDateDisabled"
              class="w-full input-ember form-date"
              @change="changeWeekDate"
            />
          </div>

          <button
            v-if="!isViewingToday"
            type="button"
            class="inline-flex h-[42px] cursor-pointer items-center rounded-xl border border-gray-200 bg-white px-3.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50"
            @click="jumpToToday"
          >
            回到今天
          </button>

          <button
            v-if="isAdmin"
            type="button"
            :disabled="refreshing"
            class="inline-flex h-[42px] cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            @click="handleSync"
          >
            <span v-if="refreshing" class="h-4 w-4 animate-spin rounded-full border-2 border-gray-300 border-t-ember"></span>
            <el-icon v-else :size="16"><Refresh /></el-icon>
            <span>{{ refreshing ? '同步中...' : '手动同步' }}</span>
          </button>
        </div>
      </template>

      <div class="mt-4 flex flex-wrap items-center gap-2">
        <button
          v-for="option in statusOptions"
          :key="option.value"
          type="button"
          :class="statusChipClass(option.value)"
          :aria-pressed="filters.status === option.value"
          @click="changeStatus(option.value)"
        >
          <span
            v-if="option.value"
            class="h-1.5 w-1.5 rounded-full"
            :class="filters.status === option.value ? 'bg-white' : option.dotClass"
            aria-hidden="true"
          ></span>
          <span>{{ option.label }}</span>
          <span
            v-if="getStatusCount(option.value) !== null"
            class="rounded-full px-1.5 py-0.5 text-[11px] font-semibold leading-none tabular-nums"
            :class="filters.status === option.value ? 'bg-white/20 text-white' : 'bg-gray-100 text-gray-600'"
          >
            {{ getStatusCount(option.value) }}
          </span>
        </button>
      </div>

      <el-alert
        v-if="calendarError"
        class="mt-4"
        type="warning"
        :closable="false"
        show-icon
        title="追剧日历暂时不可用"
        :description="calendarError"
      />
    </EmberPageHeaderCard>

    <div v-if="loading" class="space-y-3">
      <div v-for="index in 5" :key="index" class="tv-day-row animate-pulse">
        <div class="tv-day-row-head">
          <div class="h-3.5 w-10 rounded-full bg-gray-200/80"></div>
          <div class="mt-2 h-8 w-16 rounded-xl bg-gray-200/80"></div>
          <div class="mt-3 h-5 w-14 rounded-full bg-gray-200/70"></div>
        </div>
        <div class="tv-day-row-track">
          <div class="tv-day-row-strip">
            <div v-for="inner in 5" :key="inner" class="tv-mini-card overflow-hidden">
              <div class="aspect-[2/3] bg-gray-200/70"></div>
              <div class="space-y-2 p-2.5">
                <div class="h-3.5 w-4/5 rounded-full bg-gray-200/80"></div>
                <div class="h-3 w-3/5 rounded-full bg-gray-200/60"></div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <EmberEmptyStateCard
      v-else-if="!hasCalendarItems"
      :icon="VideoPlay"
      title="当前周历还没有可展示条目"
      description="切换其他状态筛选，或让管理员手动同步一次。"
    >
      <template v-if="isAdmin" #actions>
        <button
          type="button"
          :disabled="refreshing"
          class="inline-flex cursor-pointer items-center gap-2 rounded-xl border border-gray-200 bg-white px-4 py-2 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
          @click="handleSync"
        >
          <span v-if="refreshing" class="h-4 w-4 animate-spin rounded-full border-2 border-gray-300 border-t-ember"></span>
          <el-icon v-else :size="16"><Refresh /></el-icon>
          <span>{{ refreshing ? '同步中...' : '立即同步' }}</span>
        </button>
      </template>
    </EmberEmptyStateCard>

    <div v-else class="space-y-3">
      <article
        v-for="day in dayColumns"
        :key="day.date"
        :ref="element => setDayRowRef(day.date, element as HTMLElement | null)"
        class="tv-day-row"
        :class="{
          'tv-day-row-today': day.isToday,
          'tv-day-row-active': day.items.length > 0,
          'tv-day-row-compact': day.items.length === 0
        }"
      >
        <template v-if="day.items.length === 0">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="flex items-center gap-2.5">
              <span class="text-sm font-semibold tabular-nums text-gray-700">
                {{ dayDateMonth(day.date) }}{{ dayDateNumber(day.date) }}
              </span>
              <span class="text-xs text-gray-500">{{ day.weekdayCn }}</span>
              <span
                v-if="day.isToday"
                class="rounded-full bg-amber-100 px-2 py-0.5 text-[11px] font-semibold text-amber-800"
              >
                今天
              </span>
            </div>
            <span class="text-xs text-gray-400">当日无更新</span>
          </div>
        </template>

        <template v-else>
          <div class="tv-day-row-head">
            <div>
              <p class="text-xs font-medium tracking-wide text-gray-400">{{ dayDateMonth(day.date) }}</p>
              <div class="mt-1.5 flex items-end gap-1.5">
                <span class="text-[1.85rem] font-semibold leading-none tabular-nums text-gray-900">{{ dayDateNumber(day.date) }}</span>
                <span class="pb-0.5 text-sm text-gray-500">{{ day.weekdayCn }}</span>
              </div>
            </div>
            <span
              class="mt-3 inline-flex w-fit items-center rounded-full border px-2.5 py-0.5 text-[11px] font-medium tabular-nums"
              :class="day.isToday ? 'border-amber-200 bg-amber-50 text-amber-800' : 'border-gray-200 bg-gray-50 text-gray-600'"
            >
              {{ day.isToday ? `今天 · ${day.items.length} 集` : `${day.items.length} 集` }}
            </span>
          </div>

          <div class="tv-day-row-track">
            <div class="tv-day-row-strip">
              <div
                v-for="item in day.items"
                :key="`${day.date}-${item.tmdbId}-${item.season}-${item.episode}`"
                class="tv-mini-card"
              >
                <div class="tv-mini-poster-shell">
                  <div class="tv-mini-poster">
                    <img
                      v-if="canRenderPoster(item.tmdbId, item.posterUrl)"
                      :src="item.posterUrl"
                      :alt="item.showName"
                      class="h-full w-full object-cover"
                      loading="lazy"
                      @error="handlePosterError(item.tmdbId, item.posterUrl)"
                    />
                    <div v-else class="flex h-full w-full items-center justify-center text-lg font-semibold text-gray-700">
                      {{ getPosterFallback(item.showName) }}
                    </div>
                  </div>
                  <div class="tv-mini-overlay">
                    <span :class="statusBadgeClass(item.status)">{{ statusText(item.status) }}</span>
                    <span class="tv-mini-code">
                      S{{ String(item.season).padStart(2, '0') }} · E{{ item.episode }}
                    </span>
                  </div>
                </div>

                <div class="p-2.5">
                  <p class="truncate text-sm font-semibold text-gray-900" :title="item.showName">{{ item.showName }}</p>
                  <p
                    v-if="item.episodeName"
                    class="mt-0.5 truncate text-[11px] leading-4 text-gray-500"
                    :title="item.episodeName"
                  >
                    {{ item.episodeName }}
                  </p>
                </div>
              </div>
            </div>
          </div>
        </template>
      </article>
    </div>
  </div>
</template>

<style scoped>
.tv-calendar-shell {
  --tv-shadow-soft: 0 8px 18px rgba(31, 26, 26, 0.035);
}

.tv-status-chip {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.4rem;
  border-radius: 999px;
  border: 1px solid rgba(215, 205, 199, 0.95);
  background: #ffffff;
  padding: 0.375rem 0.75rem;
  font-size: 0.78rem;
  font-weight: 600;
  color: #605550;
  transition: transform 180ms ease, border-color 180ms ease, background 180ms ease, color 180ms ease;
  cursor: pointer;
}

.tv-status-chip:not(.tv-status-chip-active):hover {
  transform: translateY(-1px);
  border-color: rgba(166, 154, 148, 0.95);
  color: #1f1a1a;
}

.tv-status-chip-active {
  border-color: var(--ember-red);
  background: var(--ember-red);
  color: #ffffff;
}

.tv-status-chip-active:hover {
  transform: translateY(-1px);
  border-color: var(--ember-red);
  color: #ffffff;
}

.tv-status-chip:focus-visible {
  outline: 2px solid rgba(31, 26, 26, 0.85);
  outline-offset: 2px;
}

.tv-day-row {
  display: grid;
  grid-template-columns: 108px minmax(0, 1fr);
  gap: 1rem;
  border-radius: 20px;
  border: 1px solid rgba(232, 224, 219, 0.9);
  background: #ffffff;
  padding: 0.9rem;
  box-shadow: var(--tv-shadow-soft);
}

.tv-day-row-active {
  background: linear-gradient(180deg, rgba(255, 255, 255, 1), rgba(255, 252, 247, 0.96));
}

.tv-day-row-compact {
  display: block;
  min-height: 52px;
  padding: 0.8rem 1rem;
  background: rgba(255, 255, 255, 0.86);
}

.tv-day-row-today {
  border-color: rgba(251, 146, 60, 0.45);
  background:
    radial-gradient(circle at top right, rgba(251, 146, 60, 0.08), transparent 32%),
    linear-gradient(180deg, rgba(255, 250, 242, 0.98), rgba(255, 255, 255, 0.98));
}

.tv-day-row-head {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  min-height: 100%;
  padding-right: 0.25rem;
  border-right: 1px solid rgba(232, 224, 219, 0.85);
}

.tv-day-row-track {
  overflow-x: auto;
  overflow-y: hidden;
  padding-bottom: 0.25rem;
}

.tv-day-row-track::-webkit-scrollbar {
  height: 6px;
}

.tv-day-row-track::-webkit-scrollbar-thumb {
  border-radius: 999px;
  background: rgba(215, 205, 199, 0.9);
}

.tv-day-row-track::-webkit-scrollbar-track {
  background: transparent;
}

.tv-day-row-strip {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: 148px;
  gap: 0.75rem;
}

.tv-mini-card {
  overflow: hidden;
  border-radius: 16px;
  border: 1px solid rgba(232, 224, 219, 0.88);
  background: rgba(255, 255, 255, 0.98);
  padding: 0;
  box-shadow: 0 6px 14px rgba(31, 26, 26, 0.04);
  transition: transform 180ms ease, box-shadow 180ms ease, border-color 180ms ease;
}

.tv-mini-card:hover {
  transform: translateY(-2px);
  border-color: rgba(166, 154, 148, 0.55);
  box-shadow: 0 12px 24px rgba(31, 26, 26, 0.08);
}

.tv-mini-poster-shell {
  position: relative;
  overflow: hidden;
  border-radius: 0;
  background: linear-gradient(180deg, rgba(31, 26, 26, 0.08), rgba(31, 26, 26, 0.32));
}

.tv-mini-poster {
  width: 100%;
  aspect-ratio: 2 / 3;
  overflow: hidden;
  border-radius: 0;
  flex-shrink: 0;
  background: linear-gradient(145deg, #f8d7a3 0%, #fff3db 100%);
}

.tv-mini-overlay {
  position: absolute;
  inset: auto 0 0 0;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.4rem;
  padding: 0.55rem;
  background: linear-gradient(180deg, transparent 0%, rgba(20, 16, 16, 0.78) 100%);
}

.tv-mini-code {
  display: inline-flex;
  align-items: center;
  border-radius: 999px;
  background: rgba(20, 16, 16, 0.52);
  padding: 0.22rem 0.5rem;
  font-size: 0.58rem;
  font-weight: 700;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: rgba(255, 255, 255, 0.92);
}

.tv-status-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 24px;
  border-radius: 999px;
  padding: 0.24rem 0.62rem;
  font-size: 0.64rem;
  font-weight: 700;
  letter-spacing: 0.08em;
  text-transform: uppercase;
}

.tv-status-badge-ready {
  background: rgba(220, 252, 231, 0.95);
  color: #166534;
}

.tv-status-badge-today {
  background: rgba(255, 237, 213, 0.95);
  color: #c2410c;
}

.tv-status-badge-missing {
  background: rgba(254, 226, 226, 0.95);
  color: #b91c1c;
}

.tv-status-badge-upcoming {
  background: rgba(243, 238, 235, 0.95);
  color: #605550;
}

@media (max-width: 1279px) {
  .tv-day-row {
    grid-template-columns: 96px minmax(0, 1fr);
  }

  .tv-day-row-strip {
    grid-auto-columns: 138px;
  }
}

@media (max-width: 767px) {
  .tv-day-row {
    border-radius: 18px;
    grid-template-columns: 1fr;
  }

  .tv-day-row-head {
    border-right: 0;
    border-bottom: 1px solid rgba(232, 224, 219, 0.85);
    padding-right: 0;
    padding-bottom: 0.75rem;
  }

  .tv-day-row-strip {
    grid-auto-columns: 136px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .tv-status-chip,
  .tv-mini-card {
    transition: none;
  }
}
</style>
