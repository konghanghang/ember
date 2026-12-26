<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { RefreshRight, VideoPlay, Monitor } from '@element-plus/icons-vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { formatTimeWithSeconds } from '@/utils/date'
import { useAuthStore } from '@/store/auth'
import { getActiveSessions } from '@/api/admin'
import type { ActiveNowPlayingItem, ActivePlaybackSource, ActiveSession } from '@/types/api'

withDefaults(defineProps<{ embedded?: boolean }>(), { embedded: false })

const authStore = useAuthStore()
const sessions = ref<ActiveSession[]>([])
const loading = ref(true)
const refreshing = ref(false)
const autoRefresh = ref(true)
const lastRefreshedAt = ref('')
const loadError = ref('')

const REFRESH_INTERVAL = 10000
let timer: ReturnType<typeof setInterval> | null = null

const sessionCount = computed(() => sessions.value.length)

function ticksToSeconds(ticks: number): number {
  if (!Number.isFinite(ticks) || ticks <= 0) return 0
  return Math.floor(ticks / 10000000)
}

function formatDuration(totalSeconds: number): string {
  if (!Number.isFinite(totalSeconds) || totalSeconds < 0) return '0:00'
  const hours = Math.floor(totalSeconds / 3600)
  const minutes = Math.floor((totalSeconds % 3600) / 60)
  const seconds = Math.floor(totalSeconds % 60)
  if (hours > 0) {
    return `${hours}:${String(minutes).padStart(2, '0')}:${String(seconds).padStart(2, '0')}`
  }
  return `${minutes}:${String(seconds).padStart(2, '0')}`
}

function formatMediaName(item: ActiveNowPlayingItem): string {
  if (item.seriesName && item.parentIndexNumber != null && item.indexNumber != null) {
    const season = String(item.parentIndexNumber).padStart(2, '0')
    const episode = String(item.indexNumber).padStart(2, '0')
    return `${item.seriesName} S${season}E${episode}`
  }
  const year = item.productionYear ? ` (${item.productionYear})` : ''
  return `${item.name}${year}`
}

function progressPercent(session: ActiveSession): number {
  const total = session.nowPlayingItem?.runTimeTicks || 0
  const pos = session.playState?.positionTicks || 0
  if (!Number.isFinite(total) || total <= 0) return 0
  if (!Number.isFinite(pos) || pos <= 0) return 0
  const pct = (pos / total) * 100
  if (!Number.isFinite(pct)) return 0
  return Math.max(0, Math.min(100, pct))
}

function playMethodClass(method: string | undefined): string {
  if (method === 'DirectPlay') return 'border border-emerald-200 bg-emerald-50 text-emerald-700'
  if (method === 'DirectStream') return 'border border-sky-200 bg-sky-50 text-sky-700'
  if (method === 'Transcode') return 'border border-amber-200 bg-amber-50 text-amber-700'
  return 'border border-gray-200 bg-gray-100 text-gray-700'
}

function playMethodLabel(method: string | undefined): string {
  if (method === 'DirectPlay') return '直接播放'
  if (method === 'DirectStream') return '直接串流'
  if (method === 'Transcode') return '转码'
  return method || '未知方式'
}

/** 映射播放来源主标签，区分 115 首次转存、115 复用、本地硬盘、STRM 与 Emby 原服。 */
function playbackSourceLabel(source: ActivePlaybackSource | undefined): string {
  switch (source?.type) {
    case 'p115_transfer':
      return '115 首次转存'
    case 'p115_reuse':
      return '115 复用'
    case 'local':
      return '本地硬盘'
    case 'emby_strm':
      return 'STRM'
    case 'emby_direct':
      return 'Emby 原服'
    default:
      return ''
  }
}

function playbackSourceClass(source: ActivePlaybackSource | undefined): string {
  switch (source?.type) {
    case 'p115_transfer':
      return 'border border-amber-200 bg-amber-50 text-amber-800'
    case 'p115_reuse':
      return 'border border-teal-200 bg-teal-50 text-teal-700'
    case 'local':
      return 'border border-indigo-200 bg-indigo-50 text-indigo-700'
    case 'emby_strm':
      return 'border border-violet-200 bg-violet-50 text-violet-700'
    default:
      return 'border border-gray-200 bg-gray-100 text-gray-600'
  }
}

/** 拼装播放来源悬停详情，补充个人/共享 115 与直链缓存命中信息。 */
function playbackSourceTitle(source: ActivePlaybackSource | undefined): string {
  if (!source) return ''
  if (source.type === 'p115_transfer' || source.type === 'p115_reuse') {
    const parts: string[] = []
    if (source.accountOwner === 'personal' || source.accountOwner === 'current_user') parts.push('个人 115')
    else if (source.accountOwner === 'seat_host') parts.push('车主 115')
    else if (source.accountOwner === 'system' || source.accountOwner === 'shared') parts.push('共享 115')
    if (source.type === 'p115_transfer') {
      parts.push(source.cacheHit ? '本次新转存 · 后续命中直链缓存' : '本次新转存')
    } else {
      parts.push(source.cacheHit ? '命中直链缓存' : '复用已有 115 文件')
    }
    return parts.join(' · ')
  }
  if (source.type === 'local') return 'Gateway 本地硬盘直出'
  if (source.type === 'emby_strm') return 'Emby STRM 播放'
  if (source.type === 'emby_direct') return 'Emby 原服播放'
  return ''
}

function userDisplayName(session: ActiveSession): string {
  return session.userName || '未知用户'
}

function mediaDisplayName(session: ActiveSession): string {
  return session.nowPlayingItem ? formatMediaName(session.nowPlayingItem) : '未知媒体'
}

function clientDisplayName(session: ActiveSession): string {
  return session.client || '未知客户端'
}

function deviceDisplayName(session: ActiveSession): string {
  return session.deviceName || '未知设备'
}

function progressAriaLabel(session: ActiveSession): string {
  return `${mediaDisplayName(session)} 播放进度 ${Math.round(progressPercent(session))}%`
}

/** 最近刷新时间精确到秒，让用户能判断轮询是否仍在推进。 */
function updateLastRefreshedAt() {
  lastRefreshedAt.value = formatTimeWithSeconds(new Date())
}

async function fetchSessions(opts?: { silent?: boolean }) {
  if (!authStore.isAdmin) return
  const silent = opts?.silent === true

  if (silent) {
    refreshing.value = true
  } else {
    loading.value = true
  }

  try {
    const res = await getActiveSessions({ silent: true })
    sessions.value = res.data || []
    loadError.value = ''
    updateLastRefreshedAt()
  } catch (err) {
    loadError.value = silent ? '自动刷新失败，当前展示的是上一次成功获取的数据。' : '获取活跃会话失败，请稍后重试。'
    console.error(err)
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function startAutoRefresh() {
  stopAutoRefresh()
  if (authStore.isAdmin && autoRefresh.value) {
    timer = setInterval(() => {
      fetchSessions({ silent: true })
    }, REFRESH_INTERVAL)
  }
}

function stopAutoRefresh() {
  if (timer) {
    clearInterval(timer)
    timer = null
  }
}

watch(autoRefresh, (val) => {
  if (val) startAutoRefresh()
  else stopAutoRefresh()
})

onMounted(async () => {
  await fetchSessions()
  startAutoRefresh()
})

onUnmounted(() => {
  stopAutoRefresh()
})
</script>

<template>
  <div v-if="authStore.isAdmin" class="space-y-6" v-loading="loading">
    <EmberPageHeaderCard :hide-title="embedded" title="活跃会话">
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2.5 py-1 text-xs font-normal text-gray-500">
          {{ sessionCount }} 个会话
        </span>
      </template>

      <template #actions>
        <div class="flex flex-wrap items-center gap-3">
          <div class="flex h-[42px] items-center gap-2 rounded-xl border border-gray-200 bg-gray-50 px-3">
            <span class="text-xs font-semibold text-gray-500">自动刷新</span>
            <el-switch v-model="autoRefresh" aria-label="切换活跃会话自动刷新" />
            <span class="text-xs text-gray-400">10s</span>
          </div>

          <button
            type="button"
            @click="fetchSessions()"
            :disabled="loading || refreshing"
            class="inline-flex h-[42px] cursor-pointer items-center gap-2 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            aria-label="刷新活跃会话列表"
          >
            <span v-if="refreshing" class="h-4 w-4 animate-spin rounded-full border-2 border-gray-300 border-t-ember"></span>
            <el-icon v-else :size="16"><RefreshRight /></el-icon>
            刷新
          </button>
        </div>
      </template>

      <div v-if="lastRefreshedAt || loadError" class="mt-4 flex flex-wrap items-center gap-2 text-xs text-gray-500">
        <span v-if="lastRefreshedAt" class="inline-flex items-center rounded-full bg-gray-100 px-2.5 py-1 text-gray-500">
          最近刷新 {{ lastRefreshedAt }}
        </span>
        <span
          v-if="loadError"
          class="inline-flex items-center rounded-full bg-red-50 px-2.5 py-1 text-red-600"
        >
          {{ loadError }}
        </span>
      </div>
    </EmberPageHeaderCard>

    <EmberEmptyStateCard
      v-if="!loading && loadError && sessions.length === 0"
      :icon="RefreshRight"
      tone="danger"
      title="活跃会话加载失败"
      description="当前无法获取 Emby 活跃会话，请稍后重试。"
    >
      <template #actions>
        <button
          type="button"
          @click="fetchSessions()"
          class="cursor-pointer rounded-xl border border-red-200 bg-white px-4 py-2 text-sm font-semibold text-red-700 transition-colors hover:bg-red-50"
        >
          重新获取
        </button>
      </template>
    </EmberEmptyStateCard>

    <EmberEmptyStateCard
      v-else-if="!loading && sessions.length === 0"
      :icon="VideoPlay"
      title="当前没有活跃的播放会话"
      description="当有人在 Emby 上开始播放时，这里会在 10 秒内自动更新。"
    />

    <div v-else class="grid grid-cols-1 gap-6 lg:grid-cols-2">
      <article
        v-for="session in sessions"
        :key="session.id"
        class="rounded-2xl border border-gray-100 bg-white p-6 shadow-sm transition-all hover:border-gray-200 hover:shadow-md"
      >
        <div class="flex items-start justify-between gap-4">
          <div>
            <div class="flex items-center gap-2">
              <span class="text-sm text-gray-500">用户</span>
              <span class="font-bold text-gray-900">{{ userDisplayName(session) }}</span>
            </div>
          </div>

          <div class="flex flex-wrap items-center justify-end gap-1.5">
            <span
              v-if="playbackSourceLabel(session.playbackSource)"
              data-test="playback-source-badge"
              class="rounded-full px-2.5 py-1 text-[11px] font-bold tracking-wide"
              :class="playbackSourceClass(session.playbackSource)"
              :title="playbackSourceTitle(session.playbackSource)"
            >
              {{ playbackSourceLabel(session.playbackSource) }}
            </span>
            <span
              class="rounded-full px-2.5 py-1 text-[11px] font-bold tracking-wide"
              :class="playMethodClass(session.playState?.playMethod)"
            >
              {{ playMethodLabel(session.playState?.playMethod) }}
            </span>
          </div>
        </div>

        <div class="mt-4">
          <div class="flex items-center justify-between gap-3">
            <div class="flex min-w-0 items-center gap-2">
              <div class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-gray-50 text-gray-500">
                <el-icon :size="18"><Monitor /></el-icon>
              </div>
              <div class="min-w-0">
                <p class="truncate font-bold text-gray-900">
                  {{ mediaDisplayName(session) }}
                </p>
                <p class="mt-0.5 truncate text-xs text-gray-500">
                  {{ clientDisplayName(session) }} · {{ deviceDisplayName(session) }}
                </p>
              </div>
            </div>

            <span
              v-if="session.playState?.isPaused"
              class="shrink-0 rounded-full border border-gray-200 bg-gray-100 px-2 py-0.5 text-[11px] font-semibold text-gray-600"
            >
              已暂停
            </span>
          </div>

          <div class="mt-5">
            <div
              class="h-2.5 overflow-hidden rounded-full bg-gray-100"
              role="progressbar"
              :aria-label="progressAriaLabel(session)"
              :aria-valuenow="Math.round(progressPercent(session))"
              aria-valuemin="0"
              aria-valuemax="100"
            >
              <div
                class="h-full rounded-full bg-gradient-to-r from-ember to-orange-500 transition-all duration-700 ease-out"
                :style="{ width: `${progressPercent(session)}%` }"
              ></div>
            </div>
            <div class="mt-2 flex items-center justify-between font-mono text-xs text-gray-500">
              <span>{{ formatDuration(ticksToSeconds(session.playState?.positionTicks || 0)) }}</span>
              <span>{{ formatDuration(ticksToSeconds(session.nowPlayingItem?.runTimeTicks || 0)) }}</span>
            </div>
          </div>

          <div class="mt-4 text-xs text-gray-500">
            <span class="font-semibold text-gray-600">IP</span>
            <span class="ml-1 font-mono">{{ session.remoteEndpoint || '-' }}</span>
            <span class="mx-2 text-gray-300">|</span>
            <span class="font-semibold text-gray-600">版本</span>
            <span class="ml-1 font-mono">{{ session.applicationVersion || '-' }}</span>
          </div>
        </div>
      </article>
    </div>
  </div>
</template>
