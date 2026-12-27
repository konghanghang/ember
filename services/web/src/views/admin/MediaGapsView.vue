<script setup lang="ts">
import { useAuthStore } from '@/store/auth'
import { isAxiosError } from 'axios'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Component } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { MessageBoxInputData } from 'element-plus'
import {
  Calendar,
  CircleCheck,
  CircleCheckFilled,
  CircleClose,
  Clock,
  Collection,
  Download,
  Grid,
  InfoFilled,
  Loading,
  RefreshRight,
  Remove,
  Search,
  Upload,
  Warning
} from '@element-plus/icons-vue'
import {
  dispatchMediaGap,
  deleteMediaGap,
  batchDeleteMediaGaps,
  getMediaGapScanStatus,
  getMediaGaps,
  getGroupedMediaGaps,
  ignoreMediaGap,
  reviewMediaGap,
  scanMediaGaps,
  searchMediaGap
} from '@/api/admin'
import MediaGapSeasonSummary, { gapCategoryLabels } from './MediaGapSeasonSummary.vue'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberDateRangeField from '@/components/ember/filters/EmberDateRangeField.vue'
import EmberSearchInput from '@/components/ember/filters/EmberSearchInput.vue'
import EmberSelectField from '@/components/ember/filters/EmberSelectField.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import type { Tone } from '@/components/ember/tokens'
import { formatSlashedDate, formatSlashedDateTime } from '@/utils/date'
import { isMessageBoxCancel } from '@/utils/api-error'
import { formatGapCandidateSize } from '@/utils/format'
import type {
  MediaGapCategoryCounts,
  MediaGapCategoryFilter,
  MediaGapReviewRequest,
  MediaGapGroupedQuery,
  MediaGapGroupedResponse,
  MediaGapIgnoreReasonCode,
  MediaGapGroupedSeries,
  MediaGapGroupedSortMode,
  MediaGapItem,
  MediaGapListQuery,
  MediaGapScanRequest,
  MediaGapScanStatus,
  MediaGapSearchCandidate,
  MediaGapSearchResult,
  MediaGapStatus
} from '@/types/api'

type MediaGapViewMode = 'grouped' | 'table'
type MediaGapSortMode = MediaGapGroupedSortMode
type ScanDialog =
  | { mode: 'all' }
  | { mode: 'input' }
  | { mode: 'rescan'; tmdbId?: string; seriesName: string; stockOnly?: boolean }

const authStore = useAuthStore()
const reviewScope = computed(() => {
  if (authStore.isAdmin) return 'season'
  return authStore.can('mediaGap.review') ? 'episode' : null
})
const loading = ref(false)
const loadError = ref('')
const deleting = ref(false)
const selectedDeleteGaps = ref<MediaGapItem[]>([])
// 扫描按钮态只由 scanStatus.running 单一事实源驱动（P1-2），不再保留独立的 scanning 标志，
// 避免扫描接口抛错时本地标志无复位路径导致按钮永久禁用。
const scanStatus = ref<MediaGapScanStatus>({
  status: 'idle',
  running: false,
  message: '暂无扫描任务'
})
// 扫描启动请求提交中标志：scanStatus.running 只在服务端响应后才置位，请求在途期间用它锁住按钮，
// 防止用户重复确认触发并发扫描（后端会把后续请求映射为 409）。finally 复位保证抛错后不卡死。
const scanSubmitting = ref(false)
const scanBusy = computed(() => scanSubmitting.value || scanStatus.value.running)
const scanDialog = ref<ScanDialog | null>(null)
const scanInput = ref('')
const scanTitles = { all: '触发全库扫描', input: '指定剧集扫描', rescan: '重新扫描' }
const tableData = ref<MediaGapItem[]>([])
const groupedData = ref<MediaGapGroupedSeries[]>([])
const total = ref(0)
const itemTotal = ref(0)
const groupedSummary = ref<MediaGapGroupedResponse['summary']>({
  missingCount: 0,
  searchedCount: 0,
  requestedCount: 0,
  ingestedCount: 0,
  ignoredCount: 0
})
const airDateRange = ref<[string, string] | null>(null)
const dialogVisible = ref(false)
const dialogLoading = ref(false)
const dispatching = ref(false)
const currentGap = ref<MediaGapItem | null>(null)
const candidateResult = ref<MediaGapSearchResult>({
  candidates: []
})
const selectedCandidateId = ref('')
const selectedGapId = ref('')
const viewMode = ref<MediaGapViewMode>('grouped')
const sortMode = ref<MediaGapSortMode>('priority')
const category = ref<MediaGapCategoryFilter | 'ALL'>('ACTIONABLE')
const categoryCounts = ref<MediaGapCategoryCounts>({})
const reviewing = ref(false)
const expandedSeasonKeys = ref<string[]>([])
const expandedSeriesKeys = ref<string[]>([])
let scanStatusPollTimer: ReturnType<typeof setTimeout> | null = null
// fetchData 竞态守卫（P2-7）：每次请求自增令牌，响应落地前校验令牌，
// 先发请求的迟到响应直接丢弃，避免 grouped/table 乱序渲染空页或旧数据。
let fetchRequestToken = 0

const queryParams = ref<MediaGapListQuery>({
  page: 1,
  pageSize: 9,
  keyword: '',
  status: 'OPEN'
})

const groupedPageSizes = [9, 18, 36]
const tablePageSizes = [20, 50, 100]

// 分类只筛选开放工单，历史查询保留全部终态记录。
const showCategories = computed(() => {
  const status = queryParams.value.status
  return status && status !== 'ALL' && status !== 'INGESTED' && status !== 'IGNORED'
})

// 每一项都使用后端应用分类筛选前的总数，不从当前分页反推。
const categoryTabs = computed(() => {
  const labels = { ACTIONABLE: '待补', ...gapCategoryLabels }
  const tabs = Object.entries(labels).map(([key, label]) => {
    const count = categoryCounts.value[key as MediaGapCategoryFilter]
    return { key, label: count == null ? label : `${label} ${count}` }
  })
  return [...tabs, { key: 'ALL', label: '全部分类' }]
})

const statusOptions: Array<{ label: string; value: MediaGapStatus }> = [
  { label: '待处理', value: 'MISSING' },
  { label: '已搜索', value: 'SEARCHED' },
  { label: '已下发', value: 'REQUESTED' },
  { label: '下发失败', value: 'DISPATCH_FAILED' },
  { label: '已入库', value: 'INGESTED' },
  { label: '已忽略', value: 'IGNORED' }
]

const statusMeta: Record<MediaGapStatus, { label: string; type: '' | 'success' | 'info' | 'warning' | 'danger' | 'primary' }> = {
  MISSING: { label: '待处理', type: 'danger' },
  SEARCHED: { label: '已搜索', type: 'warning' },
  REQUESTED: { label: '已下发', type: 'primary' },
  DISPATCH_FAILED: { label: '下发失败', type: 'danger' },
  INGESTED: { label: '已入库', type: 'success' },
  IGNORED: { label: '已忽略', type: 'info' }
}

const viewModeTabs: Array<{ key: MediaGapViewMode; label: string; icon: Component }> = [
  { key: 'grouped', label: '聚合视图', icon: Grid },
  { key: 'table', label: '明细视图', icon: Collection }
]

const sortTabs: Array<{ key: MediaGapSortMode; label: string }> = [
  { key: 'priority', label: '中间优先' },
  { key: 'missing', label: '缺口优先' },
  { key: 'updated', label: '最近变化' },
  { key: 'requested', label: '已下发优先' },
  { key: 'name', label: '剧名字母' }
]

// 搜索弹窗标题沿用原固定文案；剧名/集号已在弹窗内独立卡片展示，不在标题里重复。
const dialogTitle = '搜索候选并下发'

const selectedCandidate = computed(() => {
  return candidateResult.value.candidates.find((candidate) => candidate.id === selectedCandidateId.value) ?? null
})

const canDispatch = computed(() => {
  return Boolean(currentGap.value && selectedCandidate.value && !dispatching.value)
})

const seriesCount = computed(() => {
  return viewMode.value === 'grouped' ? total.value : tableData.value.length
})
const missingCount = computed(() => {
  return viewMode.value === 'grouped'
    ? groupedSummary.value.missingCount
    : tableData.value.filter((item) => item.status === 'MISSING').length
})
const requestedCount = computed(() => {
  return viewMode.value === 'grouped'
    ? groupedSummary.value.requestedCount
    : tableData.value.filter((item) => item.status === 'REQUESTED').length
})
const ingestedCount = computed(() => {
  return viewMode.value === 'grouped'
    ? groupedSummary.value.ingestedCount
    : tableData.value.filter((item) => item.status === 'INGESTED').length
})
const ignoredCount = computed(() => {
  return viewMode.value === 'grouped'
    ? groupedSummary.value.ignoredCount
    : tableData.value.filter((item) => item.status === 'IGNORED').length
})
const dispatchFailedCount = computed(() => {
  return viewMode.value === 'grouped'
    ? (groupedSummary.value.dispatchFailedCount ?? 0)
    : tableData.value.filter((item) => item.status === 'DISPATCH_FAILED').length
})

// 统计徽章 tone 只允许 tokens.ts 的五值（§3.5）：
// 待处理/下发失败 → danger，已下发 → info，已完成 → success，工单/剧集/已忽略 → neutral。
// 工单数始终来自后端全量总数；明细模式没有服务端状态汇总，其余统计只能基于本页，标签统一加「本页」前缀。
const compactStats = computed<Array<{ label: string; value: number; tone: Tone }>>(() => {
  const grouped = viewMode.value === 'grouped'
  const pageScoped = (label: string) => (grouped ? label : `本页${label}`)
  return [
    { label: '工单', value: itemTotal.value, tone: 'neutral' },
    { label: grouped ? '剧集' : '本页工单', value: seriesCount.value, tone: 'neutral' },
    { label: pageScoped('待处理'), value: missingCount.value, tone: 'danger' },
    { label: pageScoped('已下发'), value: requestedCount.value, tone: 'info' },
    { label: pageScoped('下发失败'), value: dispatchFailedCount.value, tone: 'danger' },
    { label: pageScoped('已完成'), value: ingestedCount.value, tone: 'success' },
    { label: pageScoped('已忽略'), value: ignoredCount.value, tone: 'neutral' }
  ]
})

const currentPageSizes = computed(() => {
  return viewMode.value === 'grouped' ? groupedPageSizes : tablePageSizes
})

const defaultPageSize = computed(() => {
  return viewMode.value === 'grouped' ? groupedPageSizes[0] : tablePageSizes[0]
})

const isTerminalStatus = (status: MediaGapStatus) => status === 'INGESTED' || status === 'IGNORED'

const clearScanStatusPoll = () => {
  if (scanStatusPollTimer) {
    clearTimeout(scanStatusPollTimer)
    scanStatusPollTimer = null
  }
}

const applyScanStatus = (status: MediaGapScanStatus) => {
  scanStatus.value = status
}

const scheduleScanStatusPoll = () => {
  clearScanStatusPoll()
  if (!scanStatus.value.running) {
    return
  }
  scanStatusPollTimer = setTimeout(() => {
    void refreshScanStatus(true)
  }, 3000)
}

const refreshScanStatus = async (notifyCompletion = false) => {
  const previous = scanStatus.value

  try {
    const res = await getMediaGapScanStatus()
    const nextStatus = res.data ?? {
      status: 'idle',
      running: false,
      message: '暂无扫描任务'
    }

    // 旧状态请求可能晚于新任务启动返回，不能覆盖新任务的轮询。
    if (previous !== scanStatus.value) return
    applyScanStatus(nextStatus)

    if (
      notifyCompletion &&
      previous.running &&
      previous.scanId &&
      previous.scanId === nextStatus.scanId &&
      !nextStatus.running
    ) {
      if (nextStatus.status === 'succeeded') {
        if (nextStatus.seriesNotFound) ElMessage.warning(nextStatus.message || 'Emby 中未找到该剧')
        else ElMessage.success(nextStatus.message || '缺集扫描完成')
        await fetchData()
      } else if (nextStatus.status === 'partial') {
        ElMessage.warning(nextStatus.message || '扫描部分完成')
        await fetchData()
      } else if (nextStatus.status === 'failed') {
        ElMessage.error(nextStatus.error || nextStatus.message || '缺集扫描失败')
        await fetchData()
      }
    }
  } catch {
    // 状态轮询失败由拦截器统一提示；保留现有 scanStatus，下一轮轮询继续。
  } finally {
    scheduleScanStatusPoll()
  }
}

const formatEpisodeCode = (row: Pick<MediaGapItem, 'season' | 'episode'>) => {
  return `S${String(row.season).padStart(2, '0')}E${String(row.episode).padStart(2, '0')}`
}

const formatSeasonCode = (season: number) => {
  return `S${String(season).padStart(2, '0')}`
}

const ignoreReasonCodeLabel: Record<MediaGapIgnoreReasonCode, string> = {
  manual: '人工忽略',
  season_not_activated: '系统忽略'
}

const resolveIgnoreReasonLabel = (gap?: Pick<MediaGapItem, 'ignoreReasonCode'> | null) => {
  const code = gap?.ignoreReasonCode
  if (!code) return ''
  return ignoreReasonCodeLabel[code] || ''
}

const seasonExpandKey = (seriesKey: string, season: number) => `${seriesKey}:${season}`

const isSeasonExpanded = (seriesKey: string, season: number) => {
  return expandedSeasonKeys.value.includes(seasonExpandKey(seriesKey, season))
}

const toggleSeasonExpanded = (seriesKey: string, season: number) => {
  const key = seasonExpandKey(seriesKey, season)
  if (expandedSeasonKeys.value.includes(key)) {
    expandedSeasonKeys.value = expandedSeasonKeys.value.filter((item) => item !== key)
    return
  }
  expandedSeasonKeys.value = [...expandedSeasonKeys.value, key]
}

const visibleSeasonGaps = (seriesKey: string, seasonGroup: { season: number; gaps: MediaGapItem[] }) => {
  const defaultVisible = 12
  if (isSeasonExpanded(seriesKey, seasonGroup.season)) {
    return seasonGroup.gaps
  }
  return seasonGroup.gaps.slice(0, defaultVisible)
}

const hiddenSeasonGapCount = (seriesKey: string, seasonGroup: { season: number; gaps: MediaGapItem[] }) => {
  return Math.max(0, seasonGroup.gaps.length - visibleSeasonGaps(seriesKey, seasonGroup).length)
}

const isSeriesExpanded = (seriesKey: string) => expandedSeriesKeys.value.includes(seriesKey)

const toggleSeriesExpanded = (seriesKey: string) => {
  if (expandedSeriesKeys.value.includes(seriesKey)) {
    expandedSeriesKeys.value = expandedSeriesKeys.value.filter((item) => item !== seriesKey)
    return
  }
  expandedSeriesKeys.value = [...expandedSeriesKeys.value, seriesKey]
}

// 季集明细直接消费后端查询结果，未提交的筛选选项不能二次裁剪已有结果。
const displayedSeasonGroups = (series: MediaGapGroupedSeries) => {
  return series.seasons.filter((seasonGroup) => seasonGroup.gaps.length > 0)
}

const visibleSeasonGroups = (series: MediaGapGroupedSeries) => {
  const defaultVisibleSeasons = 1
  const actionableSeasons = displayedSeasonGroups(series)
  if (isSeriesExpanded(series.key)) {
    return actionableSeasons
  }
  return actionableSeasons.slice(0, defaultVisibleSeasons)
}

const hiddenSeasonGroupCount = (series: MediaGapGroupedSeries) => {
  return Math.max(0, displayedSeasonGroups(series).length - visibleSeasonGroups(series).length)
}

const compactStatClass = (tone: Tone) => `compact-stat compact-stat-${tone}`

// 剧集 chip 的状态图标：状态不能仅靠底色表达（§10），每种状态补一个差异化图标，
// 同时模板上补 aria-label 文本。图标语义与 statusMeta 标签一一对应。
const episodeStatusIcon: Record<MediaGapStatus, Component> = {
  MISSING: Warning,
  SEARCHED: Search,
  REQUESTED: Upload,
  DISPATCH_FAILED: CircleClose,
  INGESTED: CircleCheck,
  IGNORED: Remove
}

const episodeChipClass = (gap: MediaGapItem) => {
  const classes = ['episode-chip']
  if (selectedGapId.value === gap.id) classes.push('episode-chip-selected')

  switch (gap.status) {
    case 'MISSING':
      classes.push('episode-chip-missing')
      break
    case 'SEARCHED':
      classes.push('episode-chip-searched')
      break
    case 'REQUESTED':
      classes.push('episode-chip-requested')
      break
    case 'DISPATCH_FAILED':
      classes.push('episode-chip-dispatch-failed')
      break
    case 'INGESTED':
      classes.push('episode-chip-ingested')
      break
    case 'IGNORED':
      classes.push('episode-chip-ignored')
      break
  }

  return classes.join(' ')
}

const resolveActiveGap = (group: MediaGapGroupedSeries) => {
  const actionableGaps = group.gaps.filter((gap) => !isTerminalStatus(gap.status))
  const selected = actionableGaps.find((gap) => gap.id === selectedGapId.value)
  return selected ?? actionableGaps[0] ?? null
}

const selectGap = (gap: MediaGapItem) => {
  selectedGapId.value = gap.id
}

const patchGap = (gap?: MediaGapItem | null) => {
  if (!gap?.id) return

  const index = tableData.value.findIndex((item) => item.id === gap.id)
  if (index >= 0) {
    tableData.value[index] = {
      ...tableData.value[index],
      ...gap
    }
  }

  if (currentGap.value?.id === gap.id) {
    currentGap.value = {
      ...(currentGap.value || gap),
      ...gap
    }
  }
}

const parseJSONSafely = (value: unknown) => {
  if (typeof value !== 'string') return value

  try {
    return JSON.parse(value)
  } catch {
    return null
  }
}

const normalizeCandidate = (value: unknown, index: number): MediaGapSearchCandidate => {
  if (typeof value === 'string') {
    return {
      id: `candidate-${index}`,
      title: value
    }
  }

  if (!value || typeof value !== 'object') {
    return {
      id: `candidate-${index}`,
      title: `候选 ${index + 1}`
    }
  }

  const record = value as Record<string, unknown>
  const title = String(record.title ?? record.name ?? record.resourceTitle ?? record.subject ?? `候选 ${index + 1}`).trim()
  const subtitle = String(record.subtitle ?? record.subTitle ?? record.quality ?? '').trim()
  const publishDate = String(record.publishDate ?? record.pubDate ?? record.publishedAt ?? '').trim()
  const source = String(record.source ?? record.provider ?? record.channel ?? '').trim()
  const site = String(record.site ?? record.siteName ?? '').trim()
  const size = formatGapCandidateSize(record.size ?? record.sizeLabel)
  const language = String(record.language ?? '').trim()
  const releaseGroup = String(record.releaseGroup ?? record.team ?? '').trim()
  const episodeRange = String(record.episodeRange ?? record.episodes ?? '').trim()
  const matchReason = String(record.matchReason ?? record.matchedBy ?? '').trim()
  const description = String(record.description ?? record.summary ?? record.overview ?? '').trim()
  const idSource = record.id ?? record.candidateId ?? record.guid ?? record.hash ?? title
  const seedersValue = record.seeders
  const seeders = typeof seedersValue === 'number' ? seedersValue : Number.parseInt(String(seedersValue ?? ''), 10)
  const payload = record.payload && typeof record.payload === 'object' ? (record.payload as Record<string, unknown>) : undefined

  return {
    id: String(idSource),
    title,
    subtitle: subtitle || undefined,
    source: source || undefined,
    site: site || undefined,
    size,
    seeders: Number.isFinite(seeders) ? seeders : undefined,
    publishDate: publishDate || undefined,
    language: language || undefined,
    releaseGroup: releaseGroup || undefined,
    episodeRange: episodeRange || undefined,
    matchReason: matchReason || undefined,
    description: description || undefined,
    payload
  }
}

const normalizeSearchResult = (payload: unknown, gap?: MediaGapItem | null): MediaGapSearchResult => {
  const parsed = parseJSONSafely(payload)

  if (Array.isArray(parsed)) {
    return {
      mediaGap: gap ?? undefined,
      candidates: parsed.map((item, index) => normalizeCandidate(item, index))
    }
  }

  if (!parsed || typeof parsed !== 'object') {
    return {
      mediaGap: gap ?? undefined,
      candidates: []
    }
  }

  const record = parsed as Record<string, unknown>
  const nestedSnapshot = parseJSONSafely(record.searchSnapshot)
  const rawCandidates =
    record.candidates ??
    record.items ??
    record.results ??
    record.list ??
    (nestedSnapshot && typeof nestedSnapshot === 'object' ? (nestedSnapshot as Record<string, unknown>).candidates : undefined) ??
    []

  return {
    mediaGap: (record.mediaGap as MediaGapItem | undefined) ?? gap ?? undefined,
    candidates: Array.isArray(rawCandidates) ? rawCandidates.map((item, index) => normalizeCandidate(item, index)) : [],
    searchedAt: String(
      record.searchedAt ??
      record.lastSearchedAt ??
      (nestedSnapshot && typeof nestedSnapshot === 'object' ? (nestedSnapshot as Record<string, unknown>).searchedAt ?? '' : '')
    ).trim() || undefined,
    source: String(
      record.source ??
      record.provider ??
      (nestedSnapshot && typeof nestedSnapshot === 'object' ? (nestedSnapshot as Record<string, unknown>).source ?? '' : '')
    ).trim() || undefined
  }
}

// 两种视图共用状态、分类和日期口径，全部分类时省略筛选字段。
const buildParams = (): MediaGapListQuery => {
  const params: MediaGapListQuery = {
    page: queryParams.value.page,
    pageSize: queryParams.value.pageSize,
    sort: 'priority'
  }
  if (showCategories.value && category.value !== 'ALL') {
    params.category = category.value
  }

  if (queryParams.value.keyword?.trim()) {
    params.keyword = queryParams.value.keyword.trim()
  }
  if (queryParams.value.status) {
    params.status = queryParams.value.status
  }
  if (airDateRange.value && airDateRange.value.length === 2) {
    params.airDateFrom = airDateRange.value[0]
    params.airDateTo = airDateRange.value[1]
  }

  return params
}

// 聚合视图允许管理员切换剧集排序。
const buildGroupedParams = (): MediaGapGroupedQuery => ({ ...buildParams(), sort: sortMode.value })

// 读取后端权威分页，收口最后一条工单时回退到最后一个有效页。
const fetchData = async () => {
  const requestToken = ++fetchRequestToken
  loadError.value = ''
  loading.value = true
  try {
    if (viewMode.value === 'grouped') {
      const res = await getGroupedMediaGaps(buildGroupedParams())
      if (requestToken !== fetchRequestToken) {
        return
      }
      categoryCounts.value = res.categoryCounts ?? {}
      queryParams.value.page = res.page ?? queryParams.value.page
      selectedDeleteGaps.value = []
      groupedData.value = res.data ?? []
      tableData.value = groupedData.value.flatMap((series) => series.gaps)
      total.value = res.total ?? 0
      itemTotal.value = res.itemTotal ?? tableData.value.length
      groupedSummary.value = res.summary ?? {
        missingCount: 0,
        searchedCount: 0,
        requestedCount: 0,
        ingestedCount: 0,
        ignoredCount: 0
      }

      if (selectedGapId.value && !tableData.value.some((item) => item.id === selectedGapId.value)) {
        selectedGapId.value = ''
      }
      if (!selectedGapId.value && tableData.value.length > 0) {
        selectedGapId.value = tableData.value[0].id
      }
      return
    }

    const res = await getMediaGaps(buildParams())
    if (requestToken !== fetchRequestToken) {
      return
    }
    const lastPage = Math.max(1, Math.ceil((res.total ?? 0) / (queryParams.value.pageSize ?? 20)))
    if ((queryParams.value.page ?? 1) > lastPage) {
      queryParams.value.page = lastPage
      await fetchData()
      return
    }
    categoryCounts.value = res.categoryCounts ?? {}
    selectedDeleteGaps.value = []
    groupedData.value = []
    tableData.value = res.data ?? []
    total.value = res.total ?? 0
    itemTotal.value = res.total ?? 0
    groupedSummary.value = {
      missingCount: 0,
      searchedCount: 0,
      requestedCount: 0,
      ingestedCount: 0,
      ignoredCount: 0
    }

    if (selectedGapId.value && !tableData.value.some((item) => item.id === selectedGapId.value)) {
      selectedGapId.value = ''
    }
    if (!selectedGapId.value && tableData.value.length > 0) {
      selectedGapId.value = tableData.value[0].id
    }
  } catch (error) {
    if (requestToken !== fetchRequestToken) return
    // 查询失败不能把旧数据伪装成本次结果，也不能推断工单已经入库或被忽略。
    categoryCounts.value = {}
    groupedData.value = []
    tableData.value = []
    selectedDeleteGaps.value = []
    selectedGapId.value = ''
    total.value = 0
    itemTotal.value = 0
    groupedSummary.value = { missingCount: 0, searchedCount: 0, requestedCount: 0, dispatchFailedCount: 0, ingestedCount: 0, ignoredCount: 0 }
    const status = isAxiosError(error) ? error.response?.status : undefined
    loadError.value = status ? `查询失败（HTTP ${status}），请重试` : '查询失败，请重试'
  } finally {
    if (requestToken === fetchRequestToken) {
      loading.value = false
    }
  }
}

const handleSearch = () => {
  queryParams.value.page = 1
  fetchData()
}

// 重置筛选恢复默认待补范围，保留用户当前的排序偏好。
const handleReset = () => {
  category.value = 'ACTIONABLE'
  queryParams.value = {
    page: 1,
    pageSize: defaultPageSize.value,
    keyword: '',
    status: 'OPEN'
  }
  airDateRange.value = null
  fetchData()
}

const handlePageSizeChange = (size: number) => {
  queryParams.value.pageSize = size
  queryParams.value.page = 1
  fetchData()
}

const handlePageChange = () => {
  fetchData()
}

// TMDB ID 按字符串校验，避免数字转换损失精度或接受指数和小数。
function normalizeTmdbId(raw?: string) {
  const id = (raw ?? '').trim().replace(/^0+/, '')
  if (!/^[1-9][0-9]{0,18}$/.test(id) || (id.length === 19 && id > '9223372036854775807')) return ''
  return id
}

// 弹窗只持有本次操作目标，列表刷新或切换选中集不改变扫描范围。
function openScanDialog(target: ScanDialog) {
  if (scanBusy.value) return
  scanInput.value = ''
  scanDialog.value = target
}

// 只有显式全库操作允许空请求体，单剧 ID 无效时绝不降级。
async function submitScan() {
  const target = scanDialog.value
  if (!target || scanBusy.value) return
  let request: MediaGapScanRequest | undefined
  if (target.mode === 'all') {
    if (!authStore.isAdmin) return
  } else {
    if (!authStore.can('mediaGap.scanSeries')) return
    const tmdbId = normalizeTmdbId(target.mode === 'input' ? scanInput.value : target.tmdbId)
    if (!tmdbId) return
    request = { tmdbId, force: true }
    if (target.mode === 'rescan' && target.stockOnly) {
      if (!authStore.isAdmin) return
      request.stockOnly = true
    }
  }

  scanSubmitting.value = true
  try {
    const res = await scanMediaGaps(request)
    scanDialog.value = null
    applyScanStatus({
      scanId: res.data?.scanId,
      scope: res.data?.scope,
      status: res.data?.status ?? 'running',
      running: res.data?.running ?? true,
      message: res.data?.message,
      count: res.data?.count
    })
    ElMessage.success(res.data?.message || '缺集扫描已启动，后台处理中')
    scheduleScanStatusPoll()
  } catch (error) {
    if (isAxiosError(error) && error.response?.status === 409) {
      scanDialog.value = null
      await refreshScanStatus()
    }
  } finally {
    scanSubmitting.value = false
  }
}

const applySearchResult = (result: MediaGapSearchResult, fallbackGap: MediaGapItem) => {
  candidateResult.value = {
    mediaGap: result.mediaGap ?? fallbackGap,
    candidates: result.candidates ?? [],
    searchedAt: result.searchedAt,
    source: result.source
  }
  selectedCandidateId.value = candidateResult.value.candidates[0]?.id ?? ''
  patchGap(result.mediaGap ?? fallbackGap)
}

// 丢弃冲突操作持有的候选与目标，防止继续使用旧快照下发。
const clearConflictedCandidates = () => {
  dialogVisible.value = false
  currentGap.value = null
  candidateResult.value = { candidates: [] }
  selectedCandidateId.value = ''
}

// 搜索当前工单；并发状态冲突关闭候选，列表由搜索入口统一刷新。
const runSearch = async (gap: MediaGapItem) => {
  dialogLoading.value = true
  try {
    const res = await searchMediaGap(gap.id)
    const result = normalizeSearchResult(res.data, gap)
    applySearchResult(result, gap)

    if (result.candidates.length > 0) {
      ElMessage.success(`已获取 ${result.candidates.length} 个候选资源`)
    } else {
      ElMessage.warning('当前未搜索到可用候选')
    }
  } catch (error) {
    if (isAxiosError(error) && error.response?.status === 409) {
      clearConflictedCandidates()
      return
    }
    candidateResult.value = {
      mediaGap: gap,
      candidates: []
    }
  } finally {
    dialogLoading.value = false
  }
}

const openSearchDialog = async (gap: MediaGapItem) => {
  currentGap.value = gap
  selectedGapId.value = gap.id
  dialogVisible.value = true
  candidateResult.value = {
    mediaGap: gap,
    candidates: []
  }
  selectedCandidateId.value = ''
  await runSearch(gap)
  await fetchData()
}

const openGroupedSearch = async (group: MediaGapGroupedSeries) => {
  const gap = resolveActiveGap(group)
  if (!gap || isTerminalStatus(gap.status)) return
  await openSearchDialog(gap)
}

const handleDialogSearch = async () => {
  if (!currentGap.value) return
  await runSearch(currentGap.value)
  await fetchData()
}

// 下发选中候选；状态冲突时清除过期选择并刷新权威列表，错误提示由请求层统一处理。
const handleDispatch = async () => {
  if (dispatching.value) return
  if (!currentGap.value || !selectedCandidate.value) {
    ElMessage.warning('请先选择一个候选资源')
    return
  }

  const gap = currentGap.value
  const candidate = selectedCandidate.value
  dispatching.value = true
  try {
    if (gap.status === 'REQUESTED') {
      try {
        await ElMessageBox.confirm('该工单已发起过下发，请先核对 MoviePilot 任务。确认仍需重新下发？', '重新下发', {
          confirmButtonText: '确认重新下发', cancelButtonText: '取消', type: 'warning'
        })
      } catch (error) {
        if (isMessageBoxCancel(error)) return
        throw error
      }
    }
    const res = await dispatchMediaGap(gap.id, {
      retry: gap.status === 'REQUESTED',
      expectedUpdatedAt: gap.updatedAt,
      candidateId: candidate.id,
      ...(authStore.isAdmin ? { candidate, candidatePayload: candidate.payload } : {})
    })
    patchGap(res.data?.mediaGap ?? currentGap.value)
    dialogVisible.value = false
    ElMessage.success(res.data?.message || '补货下发成功')
    await fetchData()
  } catch (error) {
    if (isAxiosError(error) && error.response?.status === 409) {
      clearConflictedCandidates()
    }
    await fetchData()
    if (currentGap.value) {
      const refreshed = tableData.value.find((item) => item.id === currentGap.value?.id)
      // 当前筛选可能不包含新的失败/待确认状态，找不到时关闭弹窗，禁止拿旧状态继续发送。
      if (refreshed) currentGap.value = refreshed
      else dialogVisible.value = false
    }
  } finally {
    dispatching.value = false
  }
}

// canSelectForDelete 仅允许选择当前页面的终态记录；查询及删除期间冻结选择。
const canSelectForDelete = (gap: MediaGapItem) => !loading.value && !deleting.value && isTerminalStatus(gap.status)

// handleDeleteSelection 不保留跨页选择，避免筛选后误删不可见工单。
const handleDeleteSelection = (gaps: MediaGapItem[]) => {
  selectedDeleteGaps.value = gaps.filter((gap) => isTerminalStatus(gap.status) && tableData.value.some((row) => row.id === gap.id))
}

// handleDeleteGaps 显式确认后删除所选终态工单；冲突也刷新列表，以后端状态为准。
const handleDeleteGaps = async (gaps: MediaGapItem[]) => {
  if (deleting.value || loading.value) return
  if (!gaps.length || gaps.some((gap) => !isTerminalStatus(gap.status))) {
    ElMessage.warning('仅允许删除已入库或已忽略的工单')
    return
  }
  const ids = [...new Set(gaps.map((gap) => gap.id))]
  const ignoredWarning = gaps.some((gap) => gap.status === 'IGNORED') ? '删除忽略记录后，扫描可能重新生成缺集工单。' : ''
  deleting.value = true
  try {
    try {
      await ElMessageBox.confirm(`确认永久删除 ${ids.length} 条工单？${ignoredWarning}此操作不取消 MoviePilot 下载，也不删除媒体文件。`, '删除工单', {
        confirmButtonText: '确认删除', cancelButtonText: '取消', type: 'warning',
        confirmButtonClass: 'el-button--danger'
      })
    } catch (error) {
      if (isMessageBoxCancel(error)) return
      throw error
    }
    try {
      const res = ids.length === 1 ? await deleteMediaGap(ids[0]) : await batchDeleteMediaGaps(ids)
      if (currentGap.value && ids.includes(currentGap.value.id)) clearConflictedCandidates()
      ElMessage.success(`已删除 ${res.data.deletedCount} 条工单`)
    } catch {
      // 请求层统一提示，刷新后清除过期选择，不自动重试删除。
    }
    await fetchData()
  } finally {
    deleting.value = false
  }
}

// 管理员按季复核同类工单，运营只能恢复单集。
const handleReview = async (gap: MediaGapItem, decision: MediaGapReviewRequest['decision']) => {
  if (reviewing.value || loading.value || !gap.tmdbId || isTerminalStatus(gap.status)) return
  if (gap.category !== 'COMPILATION' && gap.category !== 'NUMBERING') return
  if (!reviewScope.value || (reviewScope.value === 'episode' && decision !== 'RESTORE')) return
  const bySeason = reviewScope.value === 'season'
  const action = decision === 'CONFIRM' ? '确认异常' : '恢复待补'
  const message = bySeason
    ? `将对《${gap.seriesName}》${formatSeasonCode(gap.season)} 全部“${gapCategoryLabels[gap.category]}”待跟进工单执行“${action}”，包括当前筛选外的记录。`
    : `确定恢复《${gap.seriesName}》${formatEpisodeCode(gap)} 待补？`
  reviewing.value = true
  try {
    try {
      await ElMessageBox.confirm(message, bySeason ? '本季复核' : '单集复核', {
        confirmButtonText: action, cancelButtonText: '取消', type: 'warning'
      })
    } catch (error) {
      if (isMessageBoxCancel(error)) return
      throw error
    }
    try {
      await reviewMediaGap(gap.id, { decision, expectedUpdatedAt: gap.updatedAt })
      ElMessage.success(`已${action}`)
    } catch {
      // 错误由请求层提示，不自动重试复核操作。
    }
    await fetchData()
  } finally {
    reviewing.value = false
  }
}

const handleIgnore = async (gap: MediaGapItem) => {
  let reason = ''
  try {
    const result = await ElMessageBox.prompt('可选填写忽略原因，后续排查误报时会更省事。', '忽略缺集工单', {
      confirmButtonText: '确认忽略',
      cancelButtonText: '取消',
      inputPlaceholder: '例如：资源命名差异 / 数据源误报',
      inputValue: gap.ignoreReason || ''
    }) as MessageBoxInputData
    // prompt 与 confirm 共用包含 Action 的声明；成功分支运行时固定返回输入对象。
    reason = result.value?.trim() || ''
  } catch (error) {
    if (isMessageBoxCancel(error)) {
      return
    }
    throw error
  }

  try {
    const res = await ignoreMediaGap(gap.id, { reason: reason || undefined })
    patchGap(res.data?.mediaGap ?? {
      ...gap,
      status: 'IGNORED',
      ignoreReason: reason || undefined
    })
    ElMessage.success(res.data?.message || '工单已忽略')
    await fetchData()
  } catch {
    // handled
  }
}

const ignoreGroupedGap = async (group: MediaGapGroupedSeries) => {
  const gap = resolveActiveGap(group)
  if (!gap || gap.status === 'INGESTED' || gap.status === 'IGNORED') return
  await handleIgnore(gap)
}

const ignoreSeasonGroup = async (series: MediaGapGroupedSeries, seasonGroup: { season: number; gaps: MediaGapItem[] }) => {
  const targets = seasonGroup.gaps.filter((gap) => gap.status !== 'INGESTED' && gap.status !== 'IGNORED')
  if (targets.length === 0) {
    ElMessage.info('这一季当前没有可忽略的缺集')
    return
  }

  try {
    await ElMessageBox.confirm(
      `将忽略《${series.seriesName}》${formatSeasonCode(seasonGroup.season)} 的 ${targets.length} 条缺集工单。`,
      '整季忽略',
      {
        confirmButtonText: '确认忽略',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
  } catch (error) {
    if (!isMessageBoxCancel(error)) {
      throw error
    }
    return
  }

  try {
    for (const gap of targets) {
      const res = await ignoreMediaGap(gap.id, {
        reason: `${formatSeasonCode(seasonGroup.season)} 季整季忽略`
      })
      patchGap(res.data?.mediaGap ?? {
        ...gap,
        status: 'IGNORED',
        ignoreReason: `${formatSeasonCode(seasonGroup.season)} 季整季忽略`
      })
    }
    ElMessage.success(`已忽略 ${targets.length} 条 ${formatSeasonCode(seasonGroup.season)} 工单`)
    await fetchData()
  } catch {
    // handled by interceptor
  }
}

onMounted(() => {
  fetchData()
  void refreshScanStatus(false)
})

onBeforeUnmount(() => {
  clearScanStatusPoll()
})

watch(viewMode, () => {
  selectedDeleteGaps.value = []
  queryParams.value.page = 1
  if (!currentPageSizes.value.includes(queryParams.value.pageSize ?? 0)) {
    queryParams.value.pageSize = defaultPageSize.value
  }
  fetchData()
})

watch(sortMode, () => {
  if (viewMode.value !== 'grouped') return
  queryParams.value.page = 1
  fetchData()
})
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard
      title="缺集管理"
    >
      <template #actions>
        <div class="flex flex-wrap items-center justify-end gap-2">
          <EmberSegmentTabs
            v-model="viewMode"
            :tabs="viewModeTabs"
            :full-width="false"
            ariaLabel="缺集视图切换"
          />

          <button
            v-if="authStore.can('mediaGap.scanSeries')"
            data-test="scan-series"
            :disabled="scanBusy"
            class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-100 disabled:cursor-not-allowed disabled:opacity-60"
            @click="openScanDialog({ mode: 'input' })"
          >
            <el-icon><Search /></el-icon>
            {{ scanStatus.running && !authStore.isAdmin ? '扫描中...' : '指定剧集扫描' }}
          </button>
          <button
            v-if="authStore.isAdmin"
            @click="openScanDialog({ mode: 'all' })"
            :disabled="scanBusy"
            class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99] disabled:cursor-not-allowed disabled:opacity-60"
          >
            <el-icon><Upload /></el-icon>
            {{ scanStatus.running ? '扫描中...' : '触发全库扫描' }}
          </button>
        </div>
      </template>

      <div v-if="scanStatus.seriesNotFound || scanStatus.status === 'partial' || scanStatus.status === 'failed'" class="mt-4 rounded-xl border border-amber-200 bg-amber-50 p-4 text-sm text-amber-900">
        <p>{{ scanStatus.message }}</p>
        <ul v-if="scanStatus.failures?.length" class="mt-2 space-y-2">
          <li v-for="failure in scanStatus.failures" :key="`${failure.tmdbId}-${failure.season ?? 0}`" class="flex items-center justify-between gap-3">
            <span>{{ failure.seriesName }}{{ failure.season ? ` S${failure.season}` : '' }}：{{ failure.reason }}</span>
            <button
              v-if="authStore.isAdmin && failure.tmdbId"
              class="shrink-0 cursor-pointer rounded-lg border border-gray-200 bg-white px-3 py-1 text-gray-700 disabled:opacity-50"
              :disabled="scanBusy || !normalizeTmdbId(failure.tmdbId)"
              @click="openScanDialog({ mode: 'rescan', tmdbId: failure.tmdbId, seriesName: failure.seriesName, stockOnly: failure.stockOnly })"
            >重试该剧</button>
          </li>
        </ul>
      </div>

      <EmberFilterPanel
        wrapper-class="flex flex-col gap-3 2xl:flex-row 2xl:items-end"
        content-class="grid flex-1 grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-[minmax(0,1fr)_180px_minmax(0,1.4fr)] xl:items-end"
        actions-class="flex flex-wrap items-center justify-end gap-2 self-end 2xl:ml-auto 2xl:shrink-0"
      >
        <EmberSearchInput
          v-model="queryParams.keyword"
          label="关键词"
          aria-label="按剧名、TMDB ID 或 Emby ID 筛选"
          placeholder="剧名 / TMDB ID / Emby ID"
          :icon="Search"
          type="text"
          inputmode="text"
          @enter="handleSearch"
        />

        <EmberSelectField
          v-model="queryParams.status"
          label="状态"
          placeholder="待跟进"
        >
          <el-option label="待跟进" value="OPEN" />
          <el-option label="全部状态" value="ALL" />
          <el-option
            v-for="option in statusOptions"
            :key="option.value"
            :label="option.label"
            :value="option.value"
          />
        </EmberSelectField>

        <EmberDateRangeField
          v-model="airDateRange"
          label="播出日期"
          type="daterange"
          start-placeholder="开始日期"
          end-placeholder="结束日期"
          value-format="YYYY-MM-DD"
          unlink-panels
          :icon="Calendar"
        />

        <template #actions>
          <button
            @click="handleReset"
            class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100"
          >
            <el-icon><RefreshRight /></el-icon>
            重置
          </button>
          <button
            @click="handleSearch"
            class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
          >
            <el-icon><Search /></el-icon>
            查询
          </button>
        </template>
      </EmberFilterPanel>

      <EmberSegmentTabs
        v-if="showCategories"
        v-model="category"
        class="mt-4"
        :tabs="categoryTabs"
        ariaLabel="缺集分类"
        @change="handleSearch"
      />

      <div class="mt-4 flex flex-col gap-3 border-t border-gray-100 pt-4 xl:flex-row xl:items-center xl:justify-between">
        <div class="flex flex-wrap gap-2">
          <span
            v-for="stat in compactStats"
            :key="stat.label"
            :class="compactStatClass(stat.tone)"
          >
            <span class="compact-stat-label">{{ stat.label }}</span>
            <span class="compact-stat-value">{{ stat.value }}</span>
          </span>
        </div>

        <div
          v-if="viewMode === 'grouped'"
          class="flex min-w-0 flex-wrap items-center gap-2"
        >
          <span class="text-xs font-semibold uppercase tracking-[0.18em] text-gray-400">排序</span>
          <EmberSegmentTabs
            v-model="sortMode"
            :tabs="sortTabs"
            :full-width="false"
            ariaLabel="聚合视图排序方式"
          />
        </div>
      </div>
    </EmberPageHeaderCard>

    <EmberEmptyStateCard v-if="loadError" tone="danger" :title="loadError">
      <template #actions>
        <button class="btn-ember cursor-pointer rounded-xl px-4 py-2 text-sm" @click="fetchData">重新查询</button>
      </template>
    </EmberEmptyStateCard>

    <div v-else-if="viewMode === 'grouped'" class="space-y-4">
      <div v-if="loading" class="grid grid-cols-1 gap-4 lg:grid-cols-2 2xl:grid-cols-3">
        <div
          v-for="index in 6"
          :key="index"
          class="h-[320px] animate-pulse rounded-2xl border border-gray-100 bg-white shadow-sm"
        ></div>
      </div>

      <div v-else-if="groupedData.length > 0" class="grid grid-cols-1 gap-4 lg:grid-cols-2 2xl:grid-cols-3">
        <article
          v-for="series in groupedData"
          :key="series.key"
          class="series-card"
        >
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0 space-y-2">
              <div class="flex flex-wrap items-center gap-2">
                <h3 class="truncate text-lg font-semibold text-gray-900">{{ series.seriesName || '未命名剧集' }}</h3>
              </div>
              <div class="flex flex-wrap gap-2 text-xs text-gray-500">
                <span>
                  共 <span class="series-total-highlight">{{ series.totalGaps }}</span> 条工单
                </span>
                <span v-if="series.tmdbId">TMDB <code class="inline-code">{{ series.tmdbId }}</code></span>
                <span v-if="series.embySeriesId">Emby <code class="inline-code">{{ series.embySeriesId }}</code></span>
              </div>
            </div>
            <div class="text-right text-xs text-gray-500">
              <div>最近变化</div>
              <div class="mt-1 font-medium text-gray-700">{{ formatSlashedDateTime(series.latestUpdatedAt) }}</div>
            </div>
          </div>

          <div class="mt-5 space-y-4">
            <section
              v-for="seasonGroup in visibleSeasonGroups(series)"
              :key="seasonGroup.season"
              class="season-block"
            >
              <div class="flex items-center justify-between gap-3">
                <div class="flex items-center gap-2">
                  <span class="season-pill">{{ formatSeasonCode(seasonGroup.season) }}</span>
                  <span class="text-xs text-gray-500">{{ seasonGroup.gaps.length }} 条工单</span>
                </div>
                <div class="flex flex-wrap items-center justify-end gap-2">
                  <span class="text-xs text-gray-400">
                    已下发 {{ seasonGroup.gaps.filter((gap) => gap.status === 'REQUESTED').length }}
                  </span>
                  <button
                    v-if="authStore.isAdmin && seasonGroup.gaps.some((gap) => !isTerminalStatus(gap.status))"
                    @click="ignoreSeasonGroup(series, seasonGroup)"
                    class="season-action-btn season-action-btn-muted"
                  >
                    忽略本季缺集
                  </button>
                </div>
              </div>

              <MediaGapSeasonSummary
                :review-scope="reviewScope"
                class="mt-2"
                :gaps="seasonGroup.gaps"
                :selected-id="selectedGapId"
                :busy="reviewing || loading"
                @review="handleReview"
              />

              <div class="mt-3.5 flex flex-wrap gap-2 md:mt-4">
                <button
                  v-for="gap in visibleSeasonGaps(series.key, seasonGroup)"
                  :key="gap.id"
                  type="button"
                  @click="selectGap(gap)"
                  :class="episodeChipClass(gap)"
                  :aria-label="`${formatEpisodeCode(gap)} ${statusMeta[gap.status].label}`"
                  :aria-pressed="selectedGapId === gap.id"
                >
                  <el-icon class="episode-chip-icon"><component :is="episodeStatusIcon[gap.status]" /></el-icon>
                  <span>{{ `E${String(gap.episode).padStart(2, '0')}` }}</span>
                </button>
                <button
                  v-if="hiddenSeasonGapCount(series.key, seasonGroup) > 0"
                  type="button"
                  @click="toggleSeasonExpanded(series.key, seasonGroup.season)"
                  class="episode-chip episode-chip-more"
                >
                  <span>+{{ hiddenSeasonGapCount(series.key, seasonGroup) }} 集</span>
                </button>
                <button
                  v-else-if="seasonGroup.gaps.length > 12"
                  type="button"
                  @click="toggleSeasonExpanded(series.key, seasonGroup.season)"
                  class="episode-chip episode-chip-less"
                >
                  <span>收起</span>
                </button>
              </div>
            </section>

            <EmberEmptyStateCard
              v-if="displayedSeasonGroups(series).length === 0"
              compact
              tone="neutral"
              title="暂无季集明细"
            />

            <div
              v-if="hiddenSeasonGroupCount(series) > 0"
              class="series-expand-panel"
            >
              <div class="text-sm font-medium text-gray-600">
                还有 {{ hiddenSeasonGroupCount(series) }} 个季未展开
              </div>
              <button
                @click="toggleSeriesExpanded(series.key)"
                class="series-expand-btn"
              >
                展开剩余季
              </button>
            </div>

            <div
              v-else-if="displayedSeasonGroups(series).length > 2"
              class="series-expand-panel"
            >
              <div class="text-sm font-medium text-gray-500">
                已展开全部 {{ displayedSeasonGroups(series).length }} 季。
              </div>
              <button
                @click="toggleSeriesExpanded(series.key)"
                class="series-expand-btn series-expand-btn-muted"
              >
                收起到默认视图
              </button>
            </div>
          </div>

          <div
            v-if="resolveActiveGap(series) || authStore.can('mediaGap.scanSeries')"
            class="series-card-footer"
          >
            <div v-if="resolveActiveGap(series)" class="min-w-0 space-y-1">
              <div class="text-xs font-semibold uppercase tracking-[0.18em] text-gray-500">当前选中</div>
              <div class="flex flex-wrap items-center gap-2">
                <span class="text-sm font-semibold text-gray-900">{{ formatEpisodeCode(resolveActiveGap(series)!) }}</span>
                <el-tag :type="statusMeta[resolveActiveGap(series)!.status].type" effect="light" round>
                  {{ statusMeta[resolveActiveGap(series)!.status].label }}
                </el-tag>
                <span class="text-xs text-gray-500">播出 {{ formatSlashedDate(resolveActiveGap(series)!.airDate) }}</span>
              </div>
              <div
                v-if="resolveActiveGap(series)!.status === 'IGNORED' && (resolveIgnoreReasonLabel(resolveActiveGap(series)!) || resolveActiveGap(series)!.ignoreReason)"
                class="text-xs text-gray-500"
              >
                <span v-if="resolveIgnoreReasonLabel(resolveActiveGap(series)!)" class="font-medium text-gray-700">
                  {{ resolveIgnoreReasonLabel(resolveActiveGap(series)!) }}
                </span>
                <span v-if="resolveIgnoreReasonLabel(resolveActiveGap(series)!) && resolveActiveGap(series)!.ignoreReason"> · </span>
                <span>{{ resolveActiveGap(series)!.ignoreReason }}</span>
              </div>
              <div
                v-if="resolveActiveGap(series)!.lastDispatchError && !isTerminalStatus(resolveActiveGap(series)!.status)"
                class="text-xs text-red-600"
                :title="resolveActiveGap(series)!.lastDispatchError ?? ''"
              >
                {{ resolveActiveGap(series)!.lastDispatchError }}
              </div>
            </div>

            <div class="flex flex-wrap items-center justify-end gap-2">
              <button
                v-if="authStore.can('mediaGap.scanSeries')"
                data-test="rescan-series"
                :disabled="scanBusy || !normalizeTmdbId(series.tmdbId)"
                :title="normalizeTmdbId(series.tmdbId) ? '重新扫描所有已收录季' : '缺少有效的 TMDB ID'"
                class="series-action-btn series-action-btn-muted"
                @click="openScanDialog({ mode: 'rescan', tmdbId: series.tmdbId, seriesName: series.seriesName })"
              >
                <el-icon><RefreshRight /></el-icon>
                重新扫描
              </button>
              <button
                v-if="resolveActiveGap(series) && authStore.can('mediaGap.dispatch')"
                @click="openGroupedSearch(series)"
                :disabled="isTerminalStatus(resolveActiveGap(series)!.status)"
                class="series-action-btn"
                :class="{ 'series-action-btn-disabled': isTerminalStatus(resolveActiveGap(series)!.status) }"
              >
                <el-icon><Search /></el-icon>
                搜索当前集
              </button>
              <button
                v-if="resolveActiveGap(series) && authStore.can('mediaGap.review')"
                @click="ignoreGroupedGap(series)"
                :disabled="resolveActiveGap(series)!.status === 'INGESTED' || resolveActiveGap(series)!.status === 'IGNORED'"
                class="series-action-btn series-action-btn-muted"
                :class="{ 'series-action-btn-disabled': resolveActiveGap(series)!.status === 'INGESTED' || resolveActiveGap(series)!.status === 'IGNORED' }"
              >
                <el-icon><InfoFilled /></el-icon>
                忽略当前集
              </button>
            </div>
          </div>
        </article>
      </div>

      <EmberEmptyStateCard
        v-else
        :icon="Grid"
        tone="neutral"
        title="当前没有可展示的缺集剧集"
        :description="authStore.isAdmin ? '可以先触发全库扫描，或者调整筛选条件后再看。' : '请调整筛选条件后重试。'"
      />

      <div class="flex flex-wrap justify-end rounded-2xl border border-gray-100 bg-white px-4 py-3.5 shadow-sm sm:px-5 sm:py-4">
        <el-pagination
          v-model:current-page="queryParams.page"
          v-model:page-size="queryParams.pageSize"
          :total="total"
          :page-sizes="currentPageSizes"
          layout="total, sizes, prev, pager, next, jumper"
          background
          @current-change="handlePageChange"
          @size-change="handlePageSizeChange"
        />
      </div>
    </div>

    <EmberTableCard
      v-else
      :data="tableData"
      :loading="loading"
      row-key="id"
      empty-text="暂无缺集工单"
      @selection-change="handleDeleteSelection"
    >
      <template v-if="authStore.isAdmin" #header>
        <div class="flex items-center justify-between gap-3">
          <span class="text-sm text-gray-600">已选择 {{ selectedDeleteGaps.length }} 条</span>
          <button
            :disabled="!selectedDeleteGaps.length || deleting || loading"
            class="cursor-pointer rounded-xl border border-red-200 bg-red-50 px-4 py-2 text-sm text-red-600 disabled:cursor-not-allowed disabled:opacity-50"
            @click="handleDeleteGaps(selectedDeleteGaps)"
          >{{ deleting ? '删除中...' : '删除所选' }}</button>
        </div>
      </template>
      <el-table-column v-if="authStore.isAdmin" type="selection" width="48" :selectable="canSelectForDelete" />
      <el-table-column prop="seriesName" label="剧集" min-width="280">
        <template #default="{ row }">
          <div class="space-y-1">
            <div class="font-medium text-gray-900">{{ row.seriesName || '-' }}</div>
            <div class="flex flex-wrap gap-2 text-xs text-gray-500">
              <span>{{ formatEpisodeCode(row) }}</span>
              <span v-if="row.tmdbId">TMDB: <code class="rounded bg-gray-100 px-1.5 py-0.5 text-[11px] text-gray-700">{{ row.tmdbId }}</code></span>
              <span v-if="row.embySeriesId">Emby: <code class="rounded bg-gray-100 px-1.5 py-0.5 text-[11px] text-gray-700">{{ row.embySeriesId }}</code></span>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="缺集分类" min-width="210">
        <template #default="{ row }: { row: MediaGapItem }">
          <MediaGapSeasonSummary :review-scope="reviewScope" :gaps="[row]" :busy="reviewing || loading" detail @review="handleReview" />
        </template>
      </el-table-column>

      <el-table-column prop="airDate" label="播出日期" width="140">
        <template #default="{ row }">
          {{ formatSlashedDate(row.airDate) }}
        </template>
      </el-table-column>

      <el-table-column prop="status" label="状态" width="140">
        <template #default="{ row }: { row: MediaGapItem }">
          <div class="space-y-1">
            <el-tag :type="statusMeta[row.status].type" effect="light" round>
              {{ statusMeta[row.status].label }}
            </el-tag>
            <div v-if="row.lastDispatchError && !isTerminalStatus(row.status)" class="text-xs text-amber-700">{{ row.lastDispatchError }}</div>
            <div v-if="row.status === 'IGNORED' && (resolveIgnoreReasonLabel(row) || row.ignoreReason)" class="text-xs leading-5 text-gray-500">
              <span v-if="resolveIgnoreReasonLabel(row)" class="font-medium text-gray-700">{{ resolveIgnoreReasonLabel(row) }}</span>
              <span v-if="resolveIgnoreReasonLabel(row) && row.ignoreReason"> · </span>
              <span>{{ row.ignoreReason }}</span>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="扫描 / 搜索" min-width="190">
        <template #default="{ row }">
          <div class="space-y-1 text-sm text-gray-600">
            <div>扫描：{{ formatSlashedDateTime(row.lastScannedAt) }}</div>
            <div>搜索：{{ formatSlashedDateTime(row.lastSearchedAt) }}</div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="下发 / 入库" min-width="190">
        <template #default="{ row }">
          <div class="space-y-1 text-sm text-gray-600">
            <div>下发：{{ formatSlashedDateTime(row.requestedAt) }}</div>
            <div>入库：{{ formatSlashedDateTime(row.ingestedAt) }}</div>
          </div>
        </template>
      </el-table-column>

      <el-table-column prop="updatedAt" label="更新时间" width="170">
        <template #default="{ row }">
          {{ formatSlashedDateTime(row.updatedAt) }}
        </template>
      </el-table-column>

      <el-table-column label="操作" width="220" fixed="right">
        <template #default="{ row }">
          <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
            <button
              v-if="authStore.can('mediaGap.dispatch')"
              @click="openSearchDialog(row)"
              :disabled="isTerminalStatus(row.status)"
              class="action-link"
              :class="{ 'action-link--disabled': isTerminalStatus(row.status) }"
            >
              搜索
            </button>
            <button
              v-if="authStore.can('mediaGap.review')"
              @click="handleIgnore(row)"
              :disabled="row.status === 'INGESTED' || row.status === 'IGNORED'"
              class="action-link action-link--muted"
              :class="{ 'action-link--disabled': row.status === 'INGESTED' || row.status === 'IGNORED' }"
            >
              忽略
            </button>
            <button
              :disabled="!isTerminalStatus(row.status) || deleting || loading"
              class="cursor-pointer rounded-lg border border-red-200 bg-red-50 px-2 py-1 text-xs text-red-600 disabled:cursor-not-allowed disabled:opacity-50"
              v-if="authStore.isAdmin"
              @click="handleDeleteGaps([row])"
            >删除</button>
          </div>
        </template>
      </el-table-column>

      <template #pagination>
        <el-pagination
          v-model:current-page="queryParams.page"
          v-model:page-size="queryParams.pageSize"
          :total="total"
          :page-sizes="currentPageSizes"
          layout="total, sizes, prev, pager, next, jumper"
          background
          @current-change="handlePageChange"
          @size-change="handlePageSizeChange"
        />
      </template>
    </EmberTableCard>

    <EmberFormDialog
      v-if="scanDialog"
      :model-value="true"
      :title="scanTitles[scanDialog.mode]"
      width="400px"
      :show-close="!scanSubmitting"
      :close-on-click-modal="!scanSubmitting"
      :close-on-press-escape="!scanSubmitting"
      @update:model-value="visible => { if (!visible) scanDialog = null }"
    >
      <div v-if="scanDialog.mode === 'input'" class="space-y-2">
        <label for="scan-tmdb-id" class="block text-sm font-medium text-gray-700">TMDB ID</label>
        <el-input
          id="scan-tmdb-id"
          v-model="scanInput"
          inputmode="numeric"
          placeholder="请输入剧集 TMDB ID"
          class="input-ember"
          :disabled="scanSubmitting"
          @keyup.enter="submitScan"
        />
        <p v-if="scanInput && !normalizeTmdbId(scanInput)" role="alert" class="text-xs text-red-600">
          请输入单个有效的正整数 ID
        </p>
      </div>
      <p v-else-if="scanDialog.mode === 'all'" class="text-sm leading-6 text-gray-700">
        确定启动全库缺集扫描吗？任务完成后将自动刷新列表。
      </p>
      <p v-else class="break-words text-sm leading-6 text-gray-700">
        确定{{ scanDialog.stockOnly ? '仅复核' : '重新扫描' }}《{{ scanDialog.seriesName || '未命名剧集' }}》（TMDB {{ scanDialog.tmdbId }}）的{{ scanDialog.stockOnly ? '存量工单' : '所有已收录季' }}吗？
      </p>
      <template #footer>
        <div class="flex items-center justify-end gap-2">
          <button
            type="button"
            :disabled="scanSubmitting"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100 disabled:opacity-60"
            @click="scanDialog = null"
          >取消</button>
          <button
            type="button"
            :disabled="scanBusy || (scanDialog.mode === 'input' && !normalizeTmdbId(scanInput))"
            class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm transition-colors hover:shadow-md disabled:cursor-not-allowed disabled:opacity-60"
            @click="submitScan"
          >
            <el-icon v-if="scanSubmitting" class="is-loading"><Loading /></el-icon>
            {{ scanSubmitting ? '提交中...' : scanDialog.mode === 'rescan' ? '确认扫描' : '开始扫描' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      v-model="dialogVisible"
      :title="dialogTitle"
      width="680px"
      destroy-on-close
    >
      <div class="space-y-4">
        <p v-if="currentGap?.lastDispatchError && !isTerminalStatus(currentGap.status)" class="rounded-xl bg-amber-50 p-3 text-sm text-amber-800">{{ currentGap.lastDispatchError }}</p>
        <div class="rounded-2xl border border-gray-100 bg-gray-50/80 p-4">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="space-y-1">
              <div class="flex items-center gap-2 text-base font-semibold text-gray-900">
                <span>{{ currentGap?.seriesName || '-' }}</span>
                <el-tag v-if="currentGap" :type="statusMeta[currentGap.status].type" effect="light" round>
                  {{ statusMeta[currentGap.status].label }}
                </el-tag>
              </div>
              <div class="flex flex-wrap gap-3 text-sm text-gray-600">
                <span v-if="currentGap">{{ formatEpisodeCode(currentGap) }}</span>
                <span>播出日期：{{ formatSlashedDate(currentGap?.airDate) }}</span>
                <span v-if="candidateResult.source">来源：{{ candidateResult.source }}</span>
              </div>
            </div>

            <button
              type="button"
              @click="handleDialogSearch"
              :disabled="dialogLoading"
              class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100 disabled:cursor-not-allowed disabled:opacity-60"
            >
              <el-icon><Search /></el-icon>
              {{ dialogLoading ? '搜索中...' : '重新搜索' }}
            </button>
          </div>
        </div>

        <div v-if="dialogLoading" class="space-y-4">
          <div class="rounded-2xl border border-amber-100 bg-amber-50/80 px-4 py-3 text-sm text-amber-700">
            <div class="flex items-center gap-2 font-semibold">
              <el-icon class="animate-spin"><Loading /></el-icon>
              <span>正在搜索候选资源</span>
            </div>
          </div>

          <div class="space-y-3">
            <div class="h-20 animate-pulse rounded-2xl bg-gray-100"></div>
            <div class="h-20 animate-pulse rounded-2xl bg-gray-100"></div>
            <div class="h-20 animate-pulse rounded-2xl bg-gray-100"></div>
          </div>
        </div>

        <div v-else-if="candidateResult.candidates.length > 0" class="space-y-3">
          <div class="flex items-center justify-between text-sm text-gray-500">
            <span>共找到 {{ candidateResult.candidates.length }} 个候选</span>
            <span v-if="candidateResult.searchedAt">搜索时间：{{ formatSlashedDateTime(candidateResult.searchedAt) }}</span>
          </div>

          <div class="max-h-[420px] space-y-3 overflow-y-auto pr-1">
            <button
              v-for="candidate in candidateResult.candidates"
              :key="candidate.id"
              type="button"
              :aria-pressed="candidate.id === selectedCandidateId"
              class="candidate-card w-full text-left"
              :class="{ 'candidate-card--active': candidate.id === selectedCandidateId }"
              @click="selectedCandidateId = candidate.id"
            >
              <div class="flex items-start justify-between gap-3">
                <div class="space-y-2">
                  <div class="flex items-start gap-2">
                    <el-icon
                      class="mt-0.5 shrink-0"
                      :class="candidate.id === selectedCandidateId ? 'text-ember' : 'text-gray-300'"
                    >
                      <CircleCheckFilled />
                    </el-icon>
                    <div class="space-y-1">
                      <div class="font-medium text-gray-900">{{ candidate.title }}</div>
                      <div v-if="candidate.subtitle" class="text-sm text-gray-500">
                        {{ candidate.subtitle }}
                      </div>
                    </div>
                  </div>

                  <div class="flex flex-wrap gap-2">
                    <span v-if="candidate.source" class="candidate-chip">{{ candidate.source }}</span>
                    <span v-if="candidate.site" class="candidate-chip">{{ candidate.site }}</span>
                    <span v-if="candidate.size" class="candidate-chip">{{ candidate.size }}</span>
                    <span v-if="candidate.seeders !== undefined" class="candidate-chip">做种 {{ candidate.seeders }}</span>
                    <span v-if="candidate.language" class="candidate-chip">{{ candidate.language }}</span>
                    <span v-if="candidate.releaseGroup" class="candidate-chip">{{ candidate.releaseGroup }}</span>
                    <span v-if="candidate.episodeRange" class="candidate-chip">{{ candidate.episodeRange }}</span>
                  </div>

                  <div v-if="candidate.matchReason || candidate.description" class="space-y-1 text-sm text-gray-600">
                    <div v-if="candidate.matchReason" class="flex items-start gap-1.5">
                      <el-icon class="mt-0.5 text-amber-500"><InfoFilled /></el-icon>
                      <span>{{ candidate.matchReason }}</span>
                    </div>
                    <div v-if="candidate.description" class="candidate-description">
                      {{ candidate.description }}
                    </div>
                  </div>
                </div>

                <div class="shrink-0 text-right text-xs text-gray-500">
                  <div class="inline-flex items-center gap-1">
                    <el-icon><Clock /></el-icon>
                    <span>{{ formatSlashedDateTime(candidate.publishDate) }}</span>
                  </div>
                </div>
              </div>
            </button>
          </div>
        </div>

        <EmberEmptyStateCard
          v-else
          :icon="Download"
          compact
          tone="neutral"
          title="当前没有可用候选"
          description="可以稍后重试搜索，或先检查后端搜索条件与资源源配置。"
        />
      </div>

      <template #footer>
        <div class="flex items-center justify-end gap-2">
          <button
            type="button"
            @click="dialogVisible = false"
            class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100"
          >
            关闭
          </button>
          <button
            type="button"
            @click="handleDispatch"
            :disabled="!canDispatch"
            class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99] disabled:cursor-not-allowed disabled:opacity-60"
          >
            <el-icon><CircleCheckFilled /></el-icon>
            {{ dispatching ? '下发中...' : '确认下发' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>

<style scoped>
/* 统计徽章 tone：只复用 tokens.ts 五值（neutral/info/success/warning/danger），不再自造 tone 名。 */
.compact-stat {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  border-radius: 9999px;
  padding: 0.45rem 0.78rem;
  font-size: 0.75rem;
  font-weight: 700;
  border: 1px solid transparent;
}

.compact-stat-neutral {
  background: #faf7f5;
  border-color: #e8e0db;
  color: #605550;
}

.compact-stat-info {
  background: #eff6ff;
  border-color: #bfdbfe;
  color: #2563eb;
}

.compact-stat-success {
  background: #ecfdf5;
  border-color: #a7f3d0;
  color: #059669;
}

.compact-stat-warning {
  background: #fff7ed;
  border-color: #fed7aa;
  color: #d97706;
}

.compact-stat-danger {
  background: #fef2f2;
  border-color: #fecaca;
  color: #dc2626;
}

.compact-stat-label {
  opacity: 0.86;
}

.compact-stat-value {
  color: #1f1a1a;
}

.series-card {
  border: 1px solid #f3eeeb;
  border-radius: 1rem;
  background:
    linear-gradient(180deg, rgba(250, 247, 245, 0.92), rgba(255, 255, 255, 1)),
    #fff;
  padding: 1.25rem;
  box-shadow: 0 16px 30px rgba(31, 26, 26, 0.06);
}

.series-total-highlight {
  color: var(--ember-red);
  font-weight: 700;
}

/* season-pill 改为基线浅底语义色（neutral），不再使用大面积黑底制造第二套视觉系统。 */
.season-pill {
  display: inline-flex;
  align-items: center;
  border-radius: 9999px;
  background: #f3eeeb;
  padding: 0.25rem 0.625rem;
  font-size: 0.75rem;
  font-weight: 700;
  color: #4a403c;
}

.season-block {
  border-radius: 1rem;
  background: linear-gradient(180deg, rgba(250, 247, 245, 0.78), rgba(255, 255, 255, 0.98));
  padding: 0.85rem;
}

.season-action-btn {
  cursor: pointer;
  border-radius: 9999px;
  border: 1px solid #e8e0db;
  background: #fff;
  padding: 0.35rem 0.7rem;
  font-size: 0.7rem;
  font-weight: 700;
  color: #5f544f;
  transition:
    background-color 0.18s ease,
    color 0.18s ease,
    border-color 0.18s ease,
    transform 0.18s ease;
}

.season-action-btn:hover {
  transform: translateY(-1px);
  border-color: #d6cbc5;
}

.season-action-btn-muted {
  border-color: rgba(123, 111, 105, 0.18);
  background: #faf7f5;
  color: #7b6f69;
}

.episode-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  cursor: pointer;
  border: 1px solid transparent;
  border-radius: 9999px;
  padding: 0.48rem 0.78rem;
  font-size: 0.75rem;
  font-weight: 700;
  transition:
    transform 0.18s ease,
    box-shadow 0.18s ease,
    border-color 0.18s ease,
    background-color 0.18s ease;
}

.episode-chip:hover {
  transform: translateY(-1px);
}

.episode-chip-selected {
  box-shadow: 0 0 0 2px rgba(179, 20, 29, 0.12);
}

.episode-chip-icon {
  font-size: 0.85em;
}

.episode-chip-missing {
  background: #fef2f2;
  border-color: #fecaca;
  color: #dc2626;
}

.episode-chip-searched {
  background: #fff7ed;
  border-color: #fed7aa;
  color: #d97706;
}

.episode-chip-requested {
  background: #eff6ff;
  border-color: #bfdbfe;
  color: #2563eb;
}

.episode-chip-dispatch-failed {
  background: #fef2f2;
  border-color: #fca5a5;
  color: #b91c1c;
}

.episode-chip-ingested {
  background: #ecfdf5;
  border-color: #a7f3d0;
  color: #059669;
}

.episode-chip-ignored {
  background: #f3eeeb;
  border-color: #d6cbc5;
  color: #7b6f69;
}

.episode-chip-more,
.episode-chip-less {
  cursor: pointer;
}

.episode-chip-more {
  background: #fff;
  border-color: #d6cbc5;
  color: #4a403c;
}

.episode-chip-less {
  background: #fffaf0;
  border-color: #fcd34d;
  color: #b45309;
}

.series-card-footer {
  margin-top: 1.25rem;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  border-top: 1px solid #f3eeeb;
  padding-top: 1rem;
}

.series-expand-panel {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  border-top: 1px dashed #e8e0db;
  padding-top: 0.9rem;
}

.series-expand-btn {
  cursor: pointer;
  border-radius: 9999px;
  background: rgba(179, 20, 29, 0.08);
  padding: 0.5rem 0.85rem;
  font-size: 0.75rem;
  font-weight: 700;
  color: var(--ember-red);
  transition:
    transform 0.18s ease,
    background-color 0.18s ease;
}

.series-expand-btn:hover {
  transform: translateY(-1px);
  background: rgba(179, 20, 29, 0.12);
}

.series-expand-btn-muted {
  background: #f3eeeb;
  color: #5f544f;
}

.series-action-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  cursor: pointer;
  border-radius: 9999px;
  background: rgba(179, 20, 29, 0.08);
  padding: 0.55rem 0.9rem;
  font-size: 0.75rem;
  font-weight: 700;
  color: var(--ember-red);
  transition:
    transform 0.18s ease,
    opacity 0.18s ease,
    background-color 0.18s ease;
}

.series-action-btn:hover {
  transform: translateY(-1px);
  background: rgba(179, 20, 29, 0.12);
}

.series-action-btn-muted {
  background: #f3eeeb;
  color: #5f544f;
}

.series-action-btn:disabled,
.series-action-btn-disabled {
  cursor: not-allowed;
  opacity: 0.45;
  pointer-events: none;
}

.inline-code {
  border-radius: 9999px;
  background: #f3eeeb;
  padding: 0.15rem 0.45rem;
  font-size: 0.7rem;
  color: #4a403c;
}

.action-link {
  color: var(--ember-red);
  cursor: pointer;
  font-size: 0.875rem;
  font-weight: 500;
  transition: color 0.2s ease;
}

.action-link:hover {
  color: rgba(179, 20, 29, 0.78);
}

.action-link--muted {
  color: #7b6f69;
}

.action-link--disabled {
  color: #a69a94;
  cursor: not-allowed;
  pointer-events: none;
}

.candidate-card {
  cursor: pointer;
  border: 1px solid #e8e0db;
  border-radius: 1rem;
  background: #ffffff;
  padding: 1rem;
  transition:
    border-color 0.2s ease,
    box-shadow 0.2s ease,
    transform 0.2s ease;
}

.candidate-card:hover {
  border-color: rgba(179, 20, 29, 0.18);
  box-shadow: 0 12px 28px rgba(31, 26, 26, 0.08);
  transform: translateY(-1px);
}

.candidate-card--active {
  border-color: rgba(179, 20, 29, 0.55);
  box-shadow:
    0 0 0 1px rgba(179, 20, 29, 0.18),
    0 12px 28px rgba(179, 20, 29, 0.08);
}

.candidate-chip {
  border-radius: 9999px;
  background: #f3eeeb;
  padding: 0.25rem 0.625rem;
  font-size: 0.75rem;
  color: #5f544f;
}

.candidate-description {
  display: -webkit-box;
  overflow: hidden;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  line-height: 1.5;
}
</style>
