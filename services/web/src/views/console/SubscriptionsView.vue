<script setup lang="ts">
import { computed, h, onMounted, ref, watch } from 'vue'
import { isAxiosError } from 'axios'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { MessageBoxInputData } from 'element-plus'
import {
  Check,
  Close,
  Delete,
  Download,
  Plus,
  Refresh,
  RefreshRight,
  Search,
  VideoPlay,
  Film
} from '@element-plus/icons-vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import { formatCompactDateTime, formatDateTime, formatDottedDate } from '@/utils/date'
import { formatSubscriptionCandidateSize } from '@/utils/format'
import { useAuthStore } from '@/store/auth'
import {
  getAdminSubscriptions,
  approveSubscription,
  rejectSubscription,
  markSubscriptionIngested,
  redispatchSubscription,
  deleteSubscriptionAsAdmin,
  manualDispatchSubscription,
  manualSearchSubscription
} from '@/api/admin'
import { deleteSubscription, getSubscriptions, resubmitSubscription } from '@/api/console'
import { emberPosterPlaceholder } from '@/utils/posterPlaceholder'
import type { Subscription, SubscriptionExistingSummary, SubscriptionManualCandidate, SubscriptionReviewSource, SubscriptionStatus } from '@/types/api'

const router = useRouter()
const authStore = useAuthStore()

const subscriptions = ref<Subscription[]>([])
const loading = ref(false)
const total = ref(0)
const showResubmitDialog = ref(false)
const resubmitTarget = ref<Subscription | null>(null)
const resubmitNote = ref('')
const resubmitting = ref(false)
const showManualDialog = ref(false)
const manualTarget = ref<Subscription | null>(null)
const manualSeason = ref<number | null>(null)
// manualSearchedSeason 记录当前候选列表实际对应的季号：
// - 整剧订阅（type==='TV' && season===0）记录搜索时填入的季号；
// - 电影订阅不需要季号，记 null。
// 用于在管理员改季号但没重新搜时，禁止用旧候选下发。
const manualSearchedSeason = ref<number | null>(null)
const manualCandidates = ref<SubscriptionManualCandidate[]>([])
const manualSearching = ref(false)
const manualDispatching = ref(false)
const selectedManualCandidateId = ref('')
const manualResultSource = ref('')
const queryParams = ref({
  page: 1,
  pageSize: 20,
  status: '' as SubscriptionStatus | ''
})
let fetchRequestToken = 0

const isAdmin = computed(() => authStore.isAdmin)
const operatorList = computed(() => authStore.isOperator && authStore.can('subscription.read'))
const showReviewerInfo = computed(() => isAdmin.value || operatorList.value)
const isOwn = (sub: Subscription) => !!authStore.currentUserId && authStore.currentUserId === sub.userId
const canUsePersonalActions = (sub: Subscription) => !isAdmin.value && (!operatorList.value || isOwn(sub))
const canManage = (sub: Subscription, permission: string) =>
  isAdmin.value || (operatorList.value && !!authStore.currentUserId && !!sub.userId && !isOwn(sub) && authStore.can(permission))

// needsManualSeason 判断该订阅是否需要管理员手动填季号：
// 仅整剧订阅（type==='TV' && season===0）需要，因为这类订阅本身没季号，搜候选时得人工指定。
const needsManualSeason = (sub: Subscription) => sub.type === 'TV' && sub.season === 0

const selectedManualCandidate = computed(() => {
  return manualCandidates.value.find((candidate) => candidate.id === selectedManualCandidateId.value) || null
})

// 判断当前是否允许确认下发：已选候选，且整剧订阅下当前输入季号与候选实际对应季号一致。
// 整剧订阅在管理员改季号但没重新搜索时，候选与季号不一致，必须禁止用旧候选下发。
const canDispatchManual = computed(() => {
  const target = manualTarget.value
  const candidate = selectedManualCandidate.value
  if (!target || !candidate) {
    return false
  }
  if (needsManualSeason(target) && manualSearchedSeason.value !== manualSeason.value) {
    return false
  }
  return true
})

const statusOptions = [
  { label: '全部', value: '' },
  { label: '待审核', value: 'PENDING' },
  { label: '已通过', value: 'APPROVED' },
  { label: '已拒绝', value: 'REJECTED' },
  { label: '已入库', value: 'INGESTED' }
]
const statusTabs = computed(() => statusOptions.map((opt) => ({ key: String(opt.value), label: opt.label })))
const hasStatusFilter = computed(() => Boolean(queryParams.value.status))
const activeStatusLabel = computed(() => {
  return statusOptions.find((opt) => opt.value === queryParams.value.status)?.label || '全部'
})

const fetchData = async () => {
  const requestToken = ++fetchRequestToken
  loading.value = true
  try {
    const params: any = {
      page: queryParams.value.page,
      pageSize: queryParams.value.pageSize
    }
    if (queryParams.value.status) {
      params.status = queryParams.value.status
    }
    const res = await (operatorList.value ? getAdminSubscriptions(params) : getSubscriptions(params))
    if (requestToken !== fetchRequestToken) {
      return
    }
    subscriptions.value = res.data || []
    total.value = res.total || 0
  } finally {
    if (requestToken === fetchRequestToken) {
      loading.value = false
    }
  }
}

watch(() => queryParams.value.status, () => {
  queryParams.value.page = 1
  fetchData()
})

// 切换 pageSize 时必须重置到第 1 页，否则可能请求越界空页（P2-9）。
const handleSizeChange = (size: number) => {
  queryParams.value.pageSize = size
  queryParams.value.page = 1
  fetchData()
}

const formatSubscriptionTitle = (sub: Subscription) => {
  if (sub.type === 'TV' && sub.season > 0) {
    return `${sub.name} 第 ${sub.season} 季`
  }
  return sub.name
}

// 订阅管理与个人订阅共用页面，授权切换时必须清除上一身份的列表和候选。
watch(operatorList, () => {
  subscriptions.value = []
  total.value = 0
  queryParams.value.page = 1
  resetManualDialog()
  void fetchData()
})

const handleApprove = async (sub: Subscription) => {
  if (!canManage(sub, 'subscription.approve')) return

  try {
    await approveSubscription(sub.id)
    ElMessage.success(`已批准: ${formatSubscriptionTitle(sub)}`)
    fetchData()
  } catch {
    // handled
  }
}

const handleReject = async (sub: Subscription) => {
  if (!canManage(sub, 'subscription.approve')) return

  try {
    const result = await ElMessageBox.prompt(`请输入拒绝 "${formatSubscriptionTitle(sub)}" 的原因`, '拒绝订阅', {
      confirmButtonText: '提交拒绝',
      cancelButtonText: '取消',
      inputPlaceholder: '请填写明确的拒绝原因',
      inputPattern: /\S+/,
      inputErrorMessage: '拒绝原因不能为空',
      type: 'warning'
    }) as MessageBoxInputData
    // prompt 与 confirm 共用包含 Action 的声明；成功分支运行时固定返回输入对象。
    await rejectSubscription(sub.id, result.value)
    ElMessage.success('已拒绝')
    fetchData()
  } catch {
    // cancelled
  }
}

// 取消本人待审核订阅或执行管理员删除；并发审批冲突后刷新列表，错误提示由请求层负责。
const handleDelete = async (sub: Subscription) => {
  const isAdminDelete = isAdmin.value

  try {
    await ElMessageBox.confirm(
      isAdminDelete ? `确定删除 "${formatSubscriptionTitle(sub)}" 的订阅记录吗？此操作不可恢复。` : `确定取消 "${formatSubscriptionTitle(sub)}" 的订阅吗？`,
      isAdminDelete ? '删除确认' : '取消确认',
      {
        confirmButtonText: isAdminDelete ? '确认删除' : '确定取消',
        cancelButtonText: isAdminDelete ? '取消' : '保留',
        type: 'warning'
      }
    )

    if (isAdminDelete) {
      if (!isAdmin.value) return

      await deleteSubscriptionAsAdmin(sub.id)
      ElMessage.success('已删除订阅记录')
    } else {
      await deleteSubscription(sub.id)
      ElMessage.success('已取消订阅')
    }

    await fetchData()
  } catch (error) {
    if (error === 'cancel' || error === 'close') return
    if (isAxiosError(error) && error.response?.status === 409) {
      await fetchData()
    }
  }
}

const handleMarkIngested = async (sub: Subscription) => {
  if (!canManage(sub, 'subscription.ingest')) return

  try {
    await ElMessageBox.confirm(
      `确定校验 "${formatSubscriptionTitle(sub)}" 是否已在 Emby 入库吗？只有校验命中真实资源后，状态才会改成"已入库"。`,
      '校验入库确认',
      {
        confirmButtonText: '开始校验',
        cancelButtonText: '取消',
        type: 'info'
      }
    )

    await markSubscriptionIngested(sub.id)
    ElMessage.success(`校验通过，已收口: ${formatSubscriptionTitle(sub)}`)
    fetchData()
  } catch {
    // cancelled
  }
}

const handleRedispatch = async (sub: Subscription) => {
  if (!canManage(sub, 'subscription.dispatch')) return

  try {
    await ElMessageBox.confirm(
      `确定重试将 "${formatSubscriptionTitle(sub)}" 下发到 MoviePilot 吗？只有当前订阅处于"已通过 + MoviePilot 调用失败"时才允许重试。`,
      'MoviePilot 重试确认',
      {
        confirmButtonText: '重新下发',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    await redispatchSubscription(sub.id)
    ElMessage.success(`已重新下发: ${formatSubscriptionTitle(sub)}`)
    fetchData()
  } catch {
    // cancelled or failed; service 已写日志，UI 不再重复弹错
  }
}

const openManualDialog = async (sub: Subscription) => {
  if (!canManage(sub, 'subscription.dispatch')) return

  manualTarget.value = sub
  manualSeason.value = sub.type === 'TV' && sub.season > 0 ? sub.season : null
  manualSearchedSeason.value = null
  manualCandidates.value = []
  selectedManualCandidateId.value = ''
  manualResultSource.value = ''
  showManualDialog.value = true

  if (!needsManualSeason(sub)) {
    await handleManualSearch()
  }
}

const resetManualDialog = () => {
  showManualDialog.value = false
  manualTarget.value = null
  manualSeason.value = null
  manualSearchedSeason.value = null
  manualCandidates.value = []
  selectedManualCandidateId.value = ''
  manualResultSource.value = ''
}

const closeManualDialog = () => {
  if (manualSearching.value || manualDispatching.value) return
  resetManualDialog()
}

const handleManualSearch = async () => {
  const target = manualTarget.value
  if (!target || !canManage(target, 'subscription.dispatch')) return

  const requestedSeason = Number(manualSeason.value)
  if (needsManualSeason(target) && (!Number.isInteger(requestedSeason) || requestedSeason <= 0)) {
    ElMessage.warning('请先指定季号')
    return
  }

  manualSearching.value = true
  // 请求前先清空旧候选/source/选中项：这样请求失败后列表自然为空，不会残留上次搜索结果，
  // 管理员不会误把旧季的候选当成当前季的可用资源。
  manualCandidates.value = []
  selectedManualCandidateId.value = ''
  manualResultSource.value = ''
  try {
    const res = await manualSearchSubscription(target.id, needsManualSeason(target) ? { season: requestedSeason } : {})
    if (manualTarget.value !== target || !canManage(target, 'subscription.dispatch')) return
    manualCandidates.value = res.data?.candidates || []
    manualResultSource.value = res.data?.source || ''
    selectedManualCandidateId.value = manualCandidates.value[0]?.id || ''
    // 记录当前候选列表实际对应的季号，供下发前的一致性校验判断。
    manualSearchedSeason.value = needsManualSeason(target) ? requestedSeason : null
    if (manualCandidates.value.length === 0) {
      ElMessage.warning('未找到可下发候选')
    }
  } catch {
    // 请求前已清空候选，失败时保持空态；错误提示由 axios 拦截器统一处理，这里不再重复弹错。
  } finally {
    manualSearching.value = false
  }
}

// 整剧订阅下，管理员改季号但没重新搜索时，旧候选与新季号不再对应，必须清空避免误下发。
// watch 增加守卫：仅在已经有候选、且当前订阅需要手填季号、且季号确实与候选对应季号不一致时清空，
// 避免弹窗初始化设置 manualSeason 时误触发清空（初始化时 manualCandidates 为空，守卫天然挡住）。
watch(() => manualSeason.value, (next, prev) => {
  const target = manualTarget.value
  if (!target || !needsManualSeason(target)) {
    return
  }
  if (manualCandidates.value.length === 0) {
    return
  }
  if (next === prev) {
    return
  }
  if (next !== manualSearchedSeason.value) {
    manualCandidates.value = []
    selectedManualCandidateId.value = ''
    manualResultSource.value = ''
  }
})

const handleManualDispatch = async () => {
  const target = manualTarget.value
  const candidate = selectedManualCandidate.value
  if (!target || !candidate || !canDispatchManual.value || !canManage(target, 'subscription.dispatch')) {
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定下发 "${candidate.title}" 吗？订阅状态会继续保持"已通过"，等待入库 webhook 收口。`,
      '手动下载确认',
      {
        confirmButtonText: '确认下发',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )
  } catch {
    return
  }

  manualDispatching.value = true
  try {
    await manualDispatchSubscription(target.id, {
      candidate,
      ...(needsManualSeason(target) && manualSearchedSeason.value ? { season: manualSearchedSeason.value } : {})
    })
    ElMessage.success('已下发，等待入库')
    resetManualDialog()
    fetchData()
  } finally {
    manualDispatching.value = false
  }
}

const formatExistingSummary = (summary?: SubscriptionExistingSummary) => {
  if (!summary) {
    return '库内已存在相关资源，确认后仍可继续提交。'
  }

  const seasonText = summary.availableSeasons?.length
    ? `已入库季：${summary.availableSeasons.join('、')}`
    : ''
  const episodeText = summary.episodeCount ? `已入库 ${summary.episodeCount} 集` : ''

  return [summary.message, seasonText, episodeText].filter(Boolean).join('\n')
}

const getExistingConfirmationTitle = (summary?: SubscriptionExistingSummary) => {
  if (summary?.detectionFailed) {
    return '库内检测失败，是否仍继续提交'
  }
  return '检测到库内已存在相关资源'
}

const openResubmitDialog = (sub: Subscription) => {
  resubmitTarget.value = sub
  resubmitNote.value = ''
  showResubmitDialog.value = true
}

const closeResubmitDialog = () => {
  if (resubmitting.value) return
  showResubmitDialog.value = false
  resubmitTarget.value = null
  resubmitNote.value = ''
}

const submitResubmission = async (confirmExisting = false) => {
  const target = resubmitTarget.value
  const note = resubmitNote.value.trim()
  if (!target) return
  if (!note) {
    ElMessage.warning('请填写本次提交说明')
    return
  }

  const response = await resubmitSubscription(target.id, {
    note,
    confirmExisting
  })

  if (response.confirmationRequired) {
    await requestResubmitExistingConfirmation(response.existingSummary)
    return
  }

  if (response.autoApproved) {
    ElMessage.success('订阅已自动通过，等待入库')
  } else {
    ElMessage.success('已再次提交，等待审核')
  }
  showResubmitDialog.value = false
  resubmitTarget.value = null
  resubmitNote.value = ''
  fetchData()
}

const requestResubmitExistingConfirmation = async (summary?: SubscriptionExistingSummary) => {
  try {
    await ElMessageBox.confirm('', getExistingConfirmationTitle(summary), {
      type: 'warning',
      confirmButtonText: '仍然提交',
      cancelButtonText: '取消',
      message: () => h('div', { class: 'whitespace-pre-line' }, formatExistingSummary(summary))
    })
  } catch {
    return
  }

  await submitResubmission(true)
}

const handleResubmit = async () => {
  resubmitting.value = true
  try {
    await submitResubmission(false)
  } catch (error: any) {
    const responseData = error?.response?.data
    if (responseData?.confirmationRequired) {
      // 库内已存在资源时后端要求二次确认；此分支内的取消/失败不能再逃出到外层，
      // 否则 finally 之外的调用方会拿到未处理的 rejection（P3 质量项）。
      try {
        await requestResubmitExistingConfirmation(responseData.existingSummary)
      } catch {
        // 用户取消二次确认或再次提交失败；axios 拦截器已弹后端错误，这里保持安静。
      }
    }
    // 其他错误交由 axios 拦截器统一弹错，UI 不再重复提示。
  } finally {
    resubmitting.value = false
  }
}

// getStatusDotClass 仅给右上角状态徽章的辅助色点用；状态语义由文字单独承担，
// 颜色不再作为唯一状态表达（§8.2）。
const getStatusDotClass = (status: SubscriptionStatus) => {
  switch (status) {
    case 'PENDING': return 'bg-amber-400'
    case 'APPROVED': return 'bg-sky-400'
    case 'REJECTED': return 'bg-red-400'
    case 'INGESTED': return 'bg-emerald-400'
    case 'EXPIRED': return 'bg-gray-300'
    default: return 'bg-gray-300'
  }
}

const getStatusText = (status: SubscriptionStatus) => {
  switch (status) {
    case 'PENDING': return '审核中'
    case 'APPROVED': return '已通过，等待入库'
    case 'REJECTED': return '已拒绝'
    case 'INGESTED': return '已入库'
    case 'EXPIRED': return '已过期'
    default: return status
  }
}

const getStatusBadgeText = (status: SubscriptionStatus) => {
  switch (status) {
    case 'APPROVED': return '已通过'
    default: return getStatusText(status)
  }
}

const getReviewSourceText = (source?: SubscriptionReviewSource | null) => {
  if (source === 'AUTO_QUOTA') {
    return '自动通过'
  }
  if (source === 'MANUAL') {
    return '人工通过'
  }
  return ''
}

const formatTime = (value?: string | null) => {
  return formatDateTime(value, 'short', '')
}

const formatCandidateMeta = (candidate: SubscriptionManualCandidate) => {
  return [
    candidate.site,
    formatSubscriptionCandidateSize(candidate.size),
    candidate.seeders ? `${candidate.seeders} 做种` : '',
    candidate.publishDate
  ].filter(Boolean).join(' · ')
}

const getImageUrl = (path?: string) => {
  return path ? `https://image.tmdb.org/t/p/w300${path}` : emberPosterPlaceholder
}

const cardActionButtons = (sub: Subscription) => {
  const buttons: Array<{
    key: string
    label: string
    icon: typeof Check
    tone: 'success' | 'danger' | 'neutral'
    action: () => Promise<void> | void
  }> = []

  if (canManage(sub, 'subscription.approve') && sub.status === 'PENDING') {
    buttons.push(
      {
        key: 'approve',
        label: '批准',
        icon: Check,
        tone: 'success',
        action: () => handleApprove(sub)
      },
      {
        key: 'reject',
        label: '拒绝',
        icon: Close,
        tone: 'neutral',
        action: () => handleReject(sub)
      }
    )
  }

  if (sub.status === 'APPROVED') {
    if (canManage(sub, 'subscription.dispatch')) {
      buttons.push({
        key: 'manual-dispatch',
        label: '手动下载',
        icon: Download,
        tone: 'success',
        action: () => openManualDialog(sub)
      })
      if (sub.mpError) {
        buttons.push({
          key: 'redispatch',
          label: '重试 MoviePilot',
          icon: RefreshRight,
          tone: 'success',
          action: () => handleRedispatch(sub)
        })
      }
    }
    if (canManage(sub, 'subscription.ingest')) {
      buttons.push({
        key: 'ingest',
        label: '校验入库',
        icon: Check,
        tone: 'success',
        action: () => handleMarkIngested(sub)
      })
    }
  }

  if (isAdmin.value && sub.status !== 'PENDING') {
    buttons.push({
      key: 'delete',
      label: '删除记录',
      icon: Delete,
      tone: 'danger',
      action: () => handleDelete(sub)
    })
  }

  if (canUsePersonalActions(sub) && sub.status === 'PENDING') {
    buttons.push({
      key: 'delete',
      label: '取消订阅',
      icon: Delete,
      tone: 'danger',
      action: () => handleDelete(sub)
    })
  }

  if (canUsePersonalActions(sub) && sub.status === 'REJECTED') {
    buttons.push({
      key: 'resubmit',
      label: '再次提交',
      icon: RefreshRight,
      tone: 'success',
      action: () => openResubmitDialog(sub)
    })
  }

  return buttons
}

const actionButtonClass = (tone: 'success' | 'danger' | 'neutral') => {
  if (tone === 'success') {
    return 'border-green-200 bg-green-50 text-green-700 hover:border-green-300 hover:bg-green-100'
  }
  if (tone === 'danger') {
    return 'border-red-200 bg-red-50 text-red-700 hover:border-red-300 hover:bg-red-100'
  }
  return 'border-gray-200 bg-white text-gray-700 hover:border-gray-300 hover:bg-gray-50'
}

const actionPanelClass = (count: number) => {
  if (count === 1) {
    return 'grid-cols-1'
  }
  return 'grid-cols-2'
}

const actionButtonSpanClass = (count: number, index: number) => {
  if (count % 2 === 1 && index === count - 1 && count > 1) {
    return 'col-span-2'
  }
  return ''
}

onMounted(fetchData)
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard title="订阅管理">
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">{{ total }} 个订阅</span>
      </template>
      <template #actions>
        <div class="flex w-full flex-col gap-3 md:flex-row md:flex-wrap md:items-center md:justify-end">
          <EmberSegmentTabs
            v-model="queryParams.status"
            :tabs="statusTabs"
            :full-width="false"
            field-height
            ariaLabel="订阅状态筛选"
          />

          <div class="flex shrink-0 items-center justify-end gap-2.5">
            <button
              type="button"
              @click="fetchData"
              class="inline-flex h-[42px] w-[42px] cursor-pointer items-center justify-center rounded-xl border border-gray-200 bg-white text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900"
              aria-label="刷新订阅列表"
              title="刷新列表"
            >
              <el-icon :size="18"><Refresh /></el-icon>
            </button>

            <button
              type="button"
              @click="router.push('/console/subscriptions/new')"
              class="btn-ember inline-flex h-[42px] cursor-pointer flex-shrink-0 items-center gap-2 rounded-xl px-4 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
            >
              <el-icon><Plus /></el-icon>
              <span>新建订阅</span>
            </button>
          </div>
        </div>
      </template>
    </EmberPageHeaderCard>

    <div v-loading="loading" class="min-h-[300px] space-y-4">
      <div
        v-if="subscriptions.length > 0"
        class="grid animate-fade-in-up grid-cols-2 gap-3.5 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5 2xl:grid-cols-6"
      >
        <article
          v-for="sub in subscriptions"
          :key="sub.id"
          class="group flex flex-col overflow-hidden rounded-xl border border-gray-100 bg-white shadow-sm transition-all hover:border-ember/20 hover:shadow-md"
        >
          <div class="relative aspect-[2/3] overflow-hidden bg-gray-100">
            <img
              :src="getImageUrl(sub.posterPath)"
              :alt="`${formatSubscriptionTitle(sub)} 海报`"
              class="h-full w-full object-cover transition-transform duration-500 group-hover:scale-105"
              loading="lazy"
            />

            <div class="absolute inset-0 bg-gradient-to-t from-black via-black/65 via-black/10 to-transparent opacity-90"></div>

            <div class="absolute right-2 top-2">
              <span
                class="inline-flex items-center gap-1 rounded bg-white/15 px-1.5 py-0.5 text-[10px] font-bold text-white shadow-sm backdrop-blur-md"
              >
                <span class="h-1.5 w-1.5 rounded-full" :class="getStatusDotClass(sub.status)"></span>
                {{ getStatusBadgeText(sub.status) }}
              </span>
            </div>

            <div class="absolute left-2 top-2 text-white/80">
              <el-icon v-if="sub.type === 'MOVIE'" :size="14"><Film /></el-icon>
              <el-icon v-else :size="14"><VideoPlay /></el-icon>
            </div>

            <div class="absolute inset-x-0 bottom-0 p-2.5 text-white">
              <h3 class="line-clamp-2 text-[13px] font-bold leading-snug drop-shadow-sm" :title="formatSubscriptionTitle(sub)">
                {{ formatSubscriptionTitle(sub) }}
              </h3>
              <div class="mt-0.5 flex items-center gap-1.5 text-[10px] text-white/75">
                <span>{{ formatDottedDate(sub.createdAt) }}</span>
                <span v-if="showReviewerInfo && sub.user" class="max-w-[80px] truncate" :title="sub.user.username">
                  {{ sub.user.username }}
                </span>
              </div>

              <div class="mt-1.5 flex flex-wrap gap-1">
                <span
                  v-if="sub.reviewedAt"
                  class="inline-flex items-center rounded-full bg-white/15 px-1.5 py-0.5 text-[10px] font-medium text-white/90 backdrop-blur-sm"
                  :title="formatTime(sub.reviewedAt)"
                >
                  审核 {{ formatCompactDateTime(sub.reviewedAt) }}
                </span>
                <span
                  v-if="showReviewerInfo && sub.reviewSource"
                  class="inline-flex items-center rounded-full bg-white/15 px-1.5 py-0.5 text-[10px] font-semibold text-white backdrop-blur-sm"
                >
                  {{ getReviewSourceText(sub.reviewSource) }}
                </span>
                <span
                  v-if="sub.status === 'APPROVED'"
                  class="inline-flex items-center rounded-full bg-white/15 px-1.5 py-0.5 text-[10px] font-semibold text-white backdrop-blur-sm"
                >
                  待入库
                </span>
                <span
                  v-if="sub.ingestedAt"
                  class="inline-flex items-center rounded-full bg-white/15 px-1.5 py-0.5 text-[10px] font-semibold text-white backdrop-blur-sm"
                  :title="formatTime(sub.ingestedAt)"
                >
                  入库 {{ formatCompactDateTime(sub.ingestedAt) }}
                </span>
                <el-tooltip
                  v-if="sub.rejectReason"
                  :content="sub.rejectReason"
                  placement="top"
                  effect="light"
                >
                  <span class="inline-flex cursor-help items-center rounded-full bg-white/15 px-1.5 py-0.5 text-[10px] font-semibold text-white backdrop-blur-sm">
                    原因
                  </span>
                </el-tooltip>
                <el-tooltip
                  v-if="sub.mpError"
                  :content="sub.mpError"
                  placement="top"
                  effect="light"
                >
                  <span class="inline-flex cursor-help items-center rounded-full bg-white/15 px-1.5 py-0.5 text-[10px] font-semibold text-white backdrop-blur-sm">
                    异常
                  </span>
                </el-tooltip>
                <span
                  v-if="sub.season === 0 && sub.status === 'APPROVED' && sub.ingestProgress"
                  class="inline-flex items-center rounded-full bg-white/15 px-1.5 py-0.5 text-[10px] font-semibold text-white backdrop-blur-sm"
                  :title="`整剧入库进度 ${sub.ingestProgress}`"
                >
                  入库 {{ sub.ingestProgress }}
                </span>
                <el-tooltip
                  v-if="sub.note"
                  :content="sub.note"
                  placement="top"
                  effect="light"
                >
                  <span class="inline-flex cursor-help items-center rounded-full bg-white/15 px-1.5 py-0.5 text-[10px] font-medium text-white/85 backdrop-blur-sm">
                    备注
                  </span>
                </el-tooltip>
              </div>
            </div>

          </div>

          <div v-if="cardActionButtons(sub).length > 0" class="mt-auto border-t border-gray-100 bg-gray-50/70 p-2">
            <div class="grid gap-1.5" :class="actionPanelClass(cardActionButtons(sub).length)">
              <button
                v-for="(action, index) in cardActionButtons(sub)"
                :key="action.key"
                type="button"
                class="inline-flex min-w-0 cursor-pointer items-center justify-center gap-1 whitespace-nowrap rounded-lg border px-2 py-1.5 text-[11px] font-semibold transition-colors"
                :class="[actionButtonClass(action.tone), actionButtonSpanClass(cardActionButtons(sub).length, index)]"
                :aria-label="`${action.label}${formatSubscriptionTitle(sub)}`"
                @click="action.action()"
              >
                <el-icon :size="12"><component :is="action.icon" /></el-icon>
                <span>{{ action.label }}</span>
              </button>
            </div>
          </div>
        </article>
      </div>

      <EmberEmptyStateCard
        v-else
        :icon="Film"
        :title="hasStatusFilter ? `暂无${activeStatusLabel}记录` : '暂无订阅记录'"
        :description="hasStatusFilter ? '当前筛选条件下没有匹配记录，请切换其他状态或返回全部查看。' : '你还没有提交过任何订阅请求。'"
      >
        <template #actions>
          <button
            type="button"
            @click="hasStatusFilter ? (queryParams.status = '') : router.push('/console/subscriptions/new')"
            class="cursor-pointer rounded-xl border border-gray-300 bg-white px-6 py-2 font-bold text-gray-700 transition-colors hover:bg-gray-50"
          >
            {{ hasStatusFilter ? '查看全部' : '去添加' }}
          </button>
        </template>
      </EmberEmptyStateCard>
    </div>

    <div v-if="total > 0" class="flex justify-end rounded-2xl border border-gray-100 bg-white p-6 shadow-sm">
      <el-pagination
        v-model:current-page="queryParams.page"
        v-model:page-size="queryParams.pageSize"
        :total="total"
        :page-sizes="[20, 40, 80]"
        layout="total, sizes, prev, pager, next, jumper"
        @size-change="handleSizeChange"
        @current-change="fetchData"
        background
      />
    </div>

    <EmberFormDialog
      v-model="showManualDialog"
      title="手动下载"
      width="920px"
      :close-on-click-modal="!manualSearching && !manualDispatching"
      :close-on-press-escape="!manualSearching && !manualDispatching"
    >
      <div v-if="manualTarget" class="space-y-5">
        <div class="flex flex-col gap-4 sm:flex-row sm:items-start">
          <img
            :src="getImageUrl(manualTarget.posterPath)"
            :alt="`${formatSubscriptionTitle(manualTarget)} 海报`"
            loading="lazy"
            class="h-36 w-24 flex-shrink-0 rounded-xl bg-gray-100 object-cover shadow-sm"
          />
          <div class="min-w-0 flex-1 space-y-3">
            <div>
              <h3 class="text-lg font-bold leading-tight text-gray-900">{{ formatSubscriptionTitle(manualTarget) }}</h3>
              <p class="mt-1 text-sm text-gray-500">
                TMDB {{ manualTarget.tmdbId }} · {{ manualTarget.type === 'MOVIE' ? '电影' : '剧集' }}
              </p>
            </div>

            <div class="flex flex-col gap-3 sm:flex-row sm:items-end">
              <div v-if="needsManualSeason(manualTarget)" class="w-full sm:w-44">
                <label class="mb-1.5 block text-xs font-bold text-gray-500">季号</label>
                <el-input-number
                  v-model="manualSeason"
                  :min="1"
                  :step="1"
                  :precision="0"
                  :disabled="manualSearching || manualDispatching"
                  controls-position="right"
                  class="form-number w-full"
                />
              </div>
              <button
                type="button"
                @click="handleManualSearch"
                :disabled="manualSearching || manualDispatching"
                class="inline-flex h-11 cursor-pointer items-center justify-center gap-2 rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:border-gray-300 hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
              >
                <span v-if="manualSearching" class="h-4 w-4 animate-spin rounded-full border-2 border-gray-300 border-t-ember"></span>
                <el-icon v-else><Search /></el-icon>
                {{ manualSearching ? '搜索中...' : '搜索候选' }}
              </button>
            </div>
          </div>
        </div>

        <div class="rounded-2xl border border-gray-100 bg-gray-50/70 p-3">
          <div class="mb-3 flex items-center justify-between gap-3">
            <div class="text-sm font-bold text-gray-900">候选资源</div>
            <div v-if="manualResultSource" class="text-xs font-medium text-gray-500">{{ manualResultSource }}</div>
          </div>

          <div v-if="manualCandidates.length > 0" class="max-h-[420px] space-y-2 overflow-y-auto pr-1">
            <button
              v-for="candidate in manualCandidates"
              :key="candidate.id"
              type="button"
              class="w-full cursor-pointer rounded-xl border bg-white p-3 text-left transition-colors"
              :class="selectedManualCandidateId === candidate.id ? 'border-ember ring-4 ring-ember/10' : 'border-gray-200 hover:border-gray-300'"
              @click="selectedManualCandidateId = candidate.id"
            >
              <div class="flex items-start gap-3">
                <span
                  class="mt-1 h-4 w-4 flex-shrink-0 rounded-full border"
                  :class="selectedManualCandidateId === candidate.id ? 'border-ember bg-ember shadow-[inset_0_0_0_3px_white]' : 'border-gray-300 bg-white'"
                ></span>
                <div class="min-w-0 flex-1">
                  <div class="line-clamp-2 text-sm font-semibold leading-5 text-gray-900">{{ candidate.title }}</div>
                  <div v-if="formatCandidateMeta(candidate)" class="mt-1 text-xs text-gray-500">
                    {{ formatCandidateMeta(candidate) }}
                  </div>
                  <div v-if="candidate.tags?.length" class="mt-2 flex flex-wrap gap-1.5">
                    <span
                      v-for="tag in candidate.tags"
                      :key="tag"
                      class="rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-semibold text-gray-600"
                    >
                      {{ tag }}
                    </span>
                  </div>
                  <div v-if="candidate.description" class="mt-2 line-clamp-2 text-xs leading-5 text-gray-500">
                    {{ candidate.description }}
                  </div>
                </div>
              </div>
            </button>
          </div>

          <div v-else class="rounded-xl border border-dashed border-gray-200 bg-white p-6 text-center text-sm text-gray-500">
            {{ manualSearching ? '正在搜索候选...' : '暂无候选' }}
          </div>
        </div>
      </div>

      <template #footer>
        <div class="flex flex-col-reverse gap-3 sm:flex-row sm:justify-end">
          <button
            type="button"
            @click="closeManualDialog"
            :disabled="manualSearching || manualDispatching"
            class="cursor-pointer rounded-xl px-4 py-2 font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 disabled:cursor-not-allowed disabled:opacity-60"
          >
            取消
          </button>
          <button
            type="button"
            @click="handleManualDispatch"
            :disabled="manualSearching || manualDispatching || !canDispatchManual"
            class="btn-ember inline-flex cursor-pointer items-center gap-2 rounded-xl px-6 py-2 font-bold shadow-md transition-colors hover:shadow-lg disabled:cursor-not-allowed disabled:opacity-70"
          >
            <span v-if="manualDispatching" class="h-4 w-4 animate-spin rounded-full border-2 border-white/30 border-t-white"></span>
            <el-icon v-else><Download /></el-icon>
            {{ manualDispatching ? '下发中...' : '确认下发' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      v-model="showResubmitDialog"
      title="再次提交"
      width="720px"
      :close-on-click-modal="!resubmitting"
      :close-on-press-escape="!resubmitting"
    >
      <div v-if="resubmitTarget" class="flex flex-col gap-5 sm:flex-row sm:items-start sm:gap-6">
        <div class="mx-auto w-36 flex-shrink-0 sm:mx-0 sm:w-40">
          <img
            :src="getImageUrl(resubmitTarget.posterPath)"
            :alt="`${formatSubscriptionTitle(resubmitTarget)} 海报`"
            loading="lazy"
            class="block w-full rounded-xl bg-gray-100 shadow-md"
          />
        </div>

        <div class="min-w-0 flex-1 space-y-4">
          <div>
            <h3 class="text-xl font-bold leading-tight text-gray-900">{{ formatSubscriptionTitle(resubmitTarget) }}</h3>
            <p class="mt-1 text-sm text-gray-500">
              {{ resubmitTarget.type === 'MOVIE' ? '电影' : '剧集' }} · {{ formatDottedDate(resubmitTarget.createdAt) }} 提交
            </p>
          </div>

          <div class="rounded-xl border border-red-100 bg-red-50 p-4">
            <div class="mb-1.5 text-xs font-bold uppercase tracking-wider text-red-500">上次拒绝原因</div>
            <div class="whitespace-pre-wrap text-sm leading-6 text-red-800">
              {{ resubmitTarget.rejectReason || '管理员未填写拒绝原因' }}
            </div>
          </div>

          <div>
            <label class="mb-1.5 block text-xs font-bold uppercase tracking-wider text-gray-500">本次提交说明</label>
            <el-input
              v-model="resubmitNote"
              type="textarea"
              :rows="4"
              maxlength="500"
              show-word-limit
              placeholder="请补充本次重新提交的原因"
              class="input-ember"
            />
          </div>
        </div>
      </div>

      <template #footer>
        <div class="flex flex-col-reverse gap-3 sm:flex-row sm:justify-end">
          <button
            type="button"
            @click="closeResubmitDialog"
            :disabled="resubmitting"
            class="cursor-pointer rounded-xl px-4 py-2 font-medium text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900 disabled:cursor-not-allowed disabled:opacity-60"
          >
            取消
          </button>
          <button
            type="button"
            @click="handleResubmit"
            :disabled="resubmitting || !resubmitNote.trim()"
            class="btn-ember inline-flex cursor-pointer items-center gap-2 rounded-xl px-6 py-2 font-bold shadow-md transition-colors hover:shadow-lg disabled:cursor-not-allowed disabled:opacity-70"
          >
            <span v-if="resubmitting" class="h-4 w-4 animate-spin rounded-full border-2 border-white/30 border-t-white"></span>
            <el-icon v-else><RefreshRight /></el-icon>
            {{ resubmitting ? '提交中...' : '确认提交' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>

<style scoped>
.animate-fade-in-up {
  animation: fadeInUp 0.5s ease-out forwards;
}

@keyframes fadeInUp {
  from {
    opacity: 0;
    transform: translateY(20px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}
</style>
