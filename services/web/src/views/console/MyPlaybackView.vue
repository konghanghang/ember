<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { Calendar, RefreshRight, Search } from '@element-plus/icons-vue'
import { getMyNowPlaying, getMyPlaybackHistory } from '@/api/console'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberDateRangeField from '@/components/ember/filters/EmberDateRangeField.vue'
import EmberSearchInput from '@/components/ember/filters/EmberSearchInput.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { emberRangePickerPopperClass, rangePickerDefaultTime } from '@/constants/datePicker'
import { formatPlaybackDate } from '@/utils/date'
import {
  formatNowPlayingTitle,
  formatPlaybackClock,
  hasKnownRuntime,
  nowPlayingProgressPercent,
  playMethodLabel,
  sourceTypeLabel,
  ticksToSeconds
} from '@/utils/now-playing'
import type { NowPlayingSession, UserPlaybackHistoryItem, UserPlaybackHistoryQuery } from '@/types/api'

const NOW_PLAYING_REFRESH_INTERVAL = 10000
const DEFAULT_PAGE_SIZE = 20

// ==================== 正在播放 ====================
const sessions = ref<NowPlayingSession[]>([])
const sessionsLoading = ref(true)
const sessionsRefreshing = ref(false)
const sessionsError = ref(false)
let nowPlayingTimer: ReturnType<typeof setInterval> | null = null
let nowPlayingRequestToken = 0

/**
 * 拉取正在播放会话。
 * mode=initial 显示区块 loading，mode=manual 只在刷新按钮上转圈，mode=silent 用于轮询，不产生任何加载反馈。
 * 只采纳最后一次发出的请求结果，避免轮询与手动刷新交错时旧结果覆盖新结果。
 */
async function fetchNowPlaying(mode: 'initial' | 'manual' | 'silent' = 'silent') {
  const requestToken = ++nowPlayingRequestToken
  if (mode === 'initial') sessionsLoading.value = true
  if (mode === 'manual') sessionsRefreshing.value = true

  try {
    const res = await getMyNowPlaying({ silent: true })
    if (requestToken !== nowPlayingRequestToken) return
    sessions.value = res.data || []
    sessionsError.value = false
  } catch {
    if (requestToken !== nowPlayingRequestToken) return
    // 失败时不保留旧会话，避免把已结束的播放当成仍在进行
    sessions.value = []
    sessionsError.value = true
  } finally {
    if (requestToken === nowPlayingRequestToken) {
      sessionsLoading.value = false
      sessionsRefreshing.value = false
    }
  }
}

/** 启动 10 秒静默轮询；重复调用会先清掉旧定时器 */
function startNowPlayingPolling() {
  stopNowPlayingPolling()
  nowPlayingTimer = setInterval(() => {
    fetchNowPlaying('silent')
  }, NOW_PLAYING_REFRESH_INTERVAL)
}

/** 停止轮询 */
function stopNowPlayingPolling() {
  if (nowPlayingTimer) {
    clearInterval(nowPlayingTimer)
    nowPlayingTimer = null
  }
}

/** 标签页隐藏时暂停轮询；重新可见时立即刷新一次并恢复轮询 */
function handleVisibilityChange() {
  if (document.visibilityState === 'hidden') {
    stopNowPlayingPolling()
    return
  }
  fetchNowPlaying('silent')
  startNowPlayingPolling()
}

/** 已播放时长文本；总时长已知时为「已播放 / 总时长」 */
function sessionProgressText(session: NowPlayingSession): string {
  const played = formatPlaybackClock(ticksToSeconds(session.positionTicks))
  if (!hasKnownRuntime(session)) return played
  return `${played} / ${formatPlaybackClock(ticksToSeconds(session.runTimeTicks))}`
}

/** 会话没有 ID，用位置与可见字段组合出稳定 key */
function sessionKey(session: NowPlayingSession, index: number): string {
  return `${index}-${session.deviceName}-${session.clientName}-${session.itemName}`
}

// ==================== 历史记录 ====================
const historyLoading = ref(false)
const historyRows = ref<UserPlaybackHistoryItem[]>([])
const historyTotal = ref(0)
const historyPage = ref(1)
const historyPageSize = ref(DEFAULT_PAGE_SIZE)
const historyKeyword = ref('')
const historyDateRange = ref<[string, string] | null>(null)
let historyRequestToken = 0

/** 按当前筛选与分页拉取播放历史；失败提示由全局请求拦截器负责 */
async function fetchHistory() {
  const requestToken = ++historyRequestToken
  historyLoading.value = true
  try {
    const params: UserPlaybackHistoryQuery = {
      page: historyPage.value,
      pageSize: historyPageSize.value,
      keyword: historyKeyword.value.trim() || undefined
    }
    if (historyDateRange.value && historyDateRange.value.length === 2) {
      params.startDate = historyDateRange.value[0]
      params.endDate = historyDateRange.value[1]
    }

    const res = await getMyPlaybackHistory(params)
    if (requestToken !== historyRequestToken) return
    historyRows.value = res.data || []
    historyTotal.value = res.total || 0
  } catch {
    // 全局错误拦截已提示，这里保留上一次结果
  } finally {
    if (requestToken === historyRequestToken) {
      historyLoading.value = false
    }
  }
}

/** 查询：回到第一页后按当前筛选重新加载 */
function handleHistorySearch() {
  historyPage.value = 1
  fetchHistory()
}

/** 重置筛选与分页后重新加载 */
function handleHistoryReset() {
  historyKeyword.value = ''
  historyDateRange.value = null
  historyPage.value = 1
  historyPageSize.value = DEFAULT_PAGE_SIZE
  fetchHistory()
}

/** 切换每页条数时回到第一页 */
function handleHistoryPageSizeChange(size: number) {
  historyPageSize.value = size
  historyPage.value = 1
  fetchHistory()
}

onMounted(() => {
  fetchNowPlaying('initial')
  fetchHistory()
  if (document.visibilityState !== 'hidden') {
    startNowPlayingPolling()
  }
  document.addEventListener('visibilitychange', handleVisibilityChange)
})

onBeforeUnmount(() => {
  stopNowPlayingPolling()
  document.removeEventListener('visibilitychange', handleVisibilityChange)
})
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard title="正在播放">
      <template #titleSuffix>
        <span
          v-if="!sessionsLoading && !sessionsError"
          class="rounded-full bg-gray-100 px-2.5 py-1 text-xs font-normal text-gray-500"
        >
          {{ sessions.length }} 个会话
        </span>
      </template>

      <template #actions>
        <button
          type="button"
          data-test="now-playing-refresh"
          :disabled="sessionsLoading || sessionsRefreshing"
          class="inline-flex cursor-pointer items-center gap-2 rounded-xl border border-gray-200 bg-white px-4 py-2 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
          aria-label="刷新正在播放"
          @click="fetchNowPlaying('manual')"
        >
          <span v-if="sessionsRefreshing" class="h-4 w-4 animate-spin rounded-full border-2 border-gray-300 border-t-ember"></span>
          <el-icon v-else :size="16"><RefreshRight /></el-icon>
          刷新
        </button>
      </template>

      <div v-loading="sessionsLoading" class="mt-4 min-h-[2.5rem]">
        <div
          v-if="sessionsError"
          data-test="now-playing-error"
          class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-red-100 bg-red-50 px-4 py-3"
        >
          <span class="text-sm text-red-700">正在播放获取失败</span>
          <button
            type="button"
            data-test="now-playing-retry"
            class="cursor-pointer rounded-xl border border-red-200 bg-white px-3 py-1.5 text-sm font-semibold text-red-700 transition-colors hover:bg-red-50"
            @click="fetchNowPlaying('manual')"
          >
            重试
          </button>
        </div>

        <p
          v-else-if="!sessionsLoading && sessions.length === 0"
          data-test="now-playing-empty"
          class="text-sm text-gray-500"
        >
          当前没有正在播放的内容
        </p>

        <div v-else class="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <article
            v-for="(session, index) in sessions"
            :key="sessionKey(session, index)"
            data-test="now-playing-session"
            class="rounded-2xl border border-gray-100 bg-gray-50/70 px-4 py-4"
          >
            <div class="flex items-start justify-between gap-3">
              <p data-test="session-title" class="min-w-0 truncate font-semibold text-gray-900">
                {{ formatNowPlayingTitle(session) }}
              </p>
              <span
                v-if="session.isPaused"
                data-test="session-paused"
                class="shrink-0 rounded-full border border-gray-200 bg-gray-100 px-2 py-0.5 text-[11px] font-semibold text-gray-600"
              >
                已暂停
              </span>
            </div>

            <div class="mt-3">
              <div
                v-if="hasKnownRuntime(session)"
                data-test="session-progress"
                class="h-2 overflow-hidden rounded-full bg-gray-200/70"
                role="progressbar"
                :aria-label="`${formatNowPlayingTitle(session)} 播放进度`"
                :aria-valuenow="Math.round(nowPlayingProgressPercent(session))"
                aria-valuemin="0"
                aria-valuemax="100"
              >
                <div
                  class="h-full rounded-full bg-ember transition-all duration-700 ease-out"
                  :style="{ width: `${nowPlayingProgressPercent(session)}%` }"
                ></div>
              </div>
              <p data-test="session-progress-text" class="mt-1.5 font-mono text-xs text-gray-500">
                {{ sessionProgressText(session) }}
              </p>
            </div>

            <div class="mt-3 flex flex-wrap items-center gap-1.5 text-xs">
              <span
                v-if="playMethodLabel(session.playMethod)"
                data-test="session-play-method"
                class="rounded-full border border-gray-200 bg-white px-2.5 py-0.5 font-medium text-gray-700"
              >
                {{ playMethodLabel(session.playMethod) }}
              </span>
              <span
                v-if="sourceTypeLabel(session.sourceType)"
                data-test="session-source"
                class="rounded-full border border-sky-100 bg-sky-50 px-2.5 py-0.5 font-medium text-sky-700"
              >
                {{ sourceTypeLabel(session.sourceType) }}
              </span>
            </div>

            <dl class="mt-3 grid grid-cols-1 gap-1 text-xs text-gray-500 sm:grid-cols-3">
              <div class="min-w-0 truncate">
                <dt class="inline font-semibold text-gray-600">设备</dt>
                <dd data-test="session-device" class="ml-1 inline">{{ session.deviceName || '-' }}</dd>
              </div>
              <div class="min-w-0 truncate">
                <dt class="inline font-semibold text-gray-600">客户端</dt>
                <dd data-test="session-client" class="ml-1 inline">{{ session.clientName || '-' }}</dd>
              </div>
              <div class="min-w-0 break-all">
                <dt class="inline font-semibold text-gray-600">IP</dt>
                <dd data-test="session-ip" class="ml-1 inline font-mono">{{ session.remoteEndpoint || '-' }}</dd>
              </div>
            </dl>
          </article>
        </div>
      </div>
    </EmberPageHeaderCard>

    <EmberPageHeaderCard title="历史记录">
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">
          共 {{ historyTotal }} 条
        </span>
      </template>

      <EmberFilterPanel
        wrapper-class="grid grid-cols-1 gap-3 xl:grid-cols-[minmax(0,1fr)_auto]"
        content-class="grid grid-cols-1 gap-3 md:grid-cols-2"
        actions-class="flex items-end justify-end gap-2"
      >
        <EmberSearchInput
          v-model="historyKeyword"
          label="关键词"
          aria-label="按关键词筛选播放历史"
          placeholder="片名/设备/客户端"
          :icon="Search"
          type="text"
          inputmode="text"
          @enter="handleHistorySearch"
        />

        <EmberDateRangeField
          v-model="historyDateRange"
          label="日期范围"
          type="datetimerange"
          start-placeholder="开始日期时间"
          end-placeholder="结束日期时间"
          value-format="YYYY-MM-DD HH:mm:ss"
          :default-time="rangePickerDefaultTime"
          :popper-class="emberRangePickerPopperClass"
          unlink-panels
          :icon="Calendar"
        />

        <template #actions>
          <button
            type="button"
            data-test="history-reset"
            class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100"
            @click="handleHistoryReset"
          >
            <el-icon><RefreshRight /></el-icon>
            重置
          </button>
          <button
            type="button"
            data-test="history-search"
            class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
            @click="handleHistorySearch"
          >
            <el-icon><Search /></el-icon>
            查询
          </button>
        </template>
      </EmberFilterPanel>
    </EmberPageHeaderCard>

    <EmberTableCard :data="historyRows" :loading="historyLoading">
      <el-table-column prop="itemName" label="片名" min-width="220" />
      <el-table-column prop="itemType" label="类型" width="110" />
      <el-table-column prop="playedAt" label="播放时间" width="180">
        <template #default="{ row }">
          {{ row.playedAt ? formatPlaybackDate(row.playedAt) : '-' }}
        </template>
      </el-table-column>
      <el-table-column prop="deviceName" label="设备" min-width="140" />
      <el-table-column prop="clientName" label="客户端" min-width="140" />
      <el-table-column prop="playDurationFormatted" label="播放时长" width="110" />

      <template #pagination>
        <el-pagination
          v-model:current-page="historyPage"
          v-model:page-size="historyPageSize"
          :total="historyTotal"
          :page-sizes="[20, 50, 100]"
          layout="total, sizes, prev, pager, next, jumper"
          background
          @current-change="fetchHistory"
          @size-change="handleHistoryPageSizeChange"
        />
      </template>
    </EmberTableCard>
  </div>
</template>
