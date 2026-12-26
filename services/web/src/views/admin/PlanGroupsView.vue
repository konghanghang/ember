<script setup lang="ts">
import { useAuthStore } from '@/store/auth'
import { validateWatchRetention } from '@/utils/watch-retention'
import { setEntitlementRanks } from '@/api/entitlements'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  CollectionTag,
  Delete,
  EditPen,
  FolderOpened,
  Plus,
  Refresh,
  Setting,
  Sort,
  Close
} from '@element-plus/icons-vue'
import {
  createPlanGroup,
  deletePlanGroup,
  getAdminMediaLibraries,
  getP115Accounts,
  getPlanGroupEmbyPolicyTemplate,
  getPlanGroupMediaLibraries,
  getPlanGroups,
  updatePlanGroup,
  updatePlanGroupEmbyPolicyTemplate,
  updatePlanGroupMediaLibraries
} from '@/api/admin'
import DefaultLibraryOrderCard from './DefaultLibraryOrderCard.vue'
import { useDefaultOrderApply } from './useDefaultOrderApply'
import { isTerminalSyncStatus, useTrackedSyncBatches } from './useTrackedSyncBatches'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberMetricCard from '@/components/ember/data-display/EmberMetricCard.vue'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import { isConflictError } from '@/utils/api-error'
import { resolveGroupPolicySyncPresentation } from '@/utils/policy-sync'
import { formatMediaLibrarySummary } from '@/utils/media-library'
import { buildP115PlaybackAccountOptions, p115PlaybackLabel } from '@/utils/p115'
import type {
  CreatePlanGroupRequest,
  EmbyPolicySyncBatchCreated,
  EmbyPolicySyncBatchDetail,
  ManagedPlanGroup,
  MediaLibraryOption,
  P115Account,
  PlanGroupEmbyPolicyTemplateUpdateRequest,
  PlanGroupMediaLibraryUpdateResult,
  UpdatePlanGroupRequest
} from '@/types/api'

const authStore = useAuthStore()
const props = withDefaults(defineProps<{ embedded?: boolean }>(), { embedded: false })
const route = useRoute()
const loading = ref(false)
const creating = ref(false)
const updating = ref(false)
const savingLibraries = ref(false)
const savingLibrariesMode = ref<'deferred' | 'batch' | null>(null)
const savingPolicy = ref(false)
const loadingTemplate = ref(false)
const groups = ref<ManagedPlanGroup[]>([])

const dialogVisible = ref(false)
const editDialogVisible = ref(false)
const mediaDialogVisible = ref(false)
const defaultOrderDialogVisible = ref(false)
/** 默认顺序批量应用由页面持有，弹窗关闭后仍继续轮询并在页头按钮展示进度。 */
const defaultOrderApply = authStore.isAdmin ? useDefaultOrderApply() : null
const policyDialogVisible = ref(false)
const selectedGroup = ref<ManagedPlanGroup | null>(null)
const allLibraries = ref<MediaLibraryOption[]>([])
const selectedLibraryIds = ref<string[]>([])
/** 模板里保存过、但 Emby 当前已不存在的媒体库，保存时随勾选集合一起移除。 */
const removedTemplateLibraries = ref<MediaLibraryOption[]>([])
/** 管理员 115 账号列表，作为播放账号下拉的数据来源。 */
const p115Accounts = ref<P115Account[]>([])
/** 正在编辑的分组保存的绑定账号，账号停用后仍据此保留下拉选项。 */
const editBoundPlaybackAccount = ref<{ mode: 'personal' | 'system'; id: string; alias?: string; hostEnabled: boolean }>({
  mode: 'personal', id: '', hostEnabled: false,
})
/** 正在编辑的分组保存时已是未绑定的管理员账号模式，此时不选播放账号也可保存其他字段。 */
const editAllowsUnboundPlaybackAccount = computed(() =>
  editBoundPlaybackAccount.value.mode === 'system' && !editBoundPlaybackAccount.value.id)

const createForm = ref({
  key: '',
  name: '',
  description: '',
  isDefault: false,
  sortOrder: 0,
  subscriptionAutoApproveDailyLimit: 0,
  watchRetentionEnabled: false,
  watchRetentionDays: 30,
  watchRetentionMinMinutes: undefined as number | null | undefined,
  p115PlaybackMode: 'personal' as 'personal' | 'system',
  p115PlaybackAccountId: '',
  p115SeatHostEnabled: false,
  p115TransferHourlyLimit: 5,
  p115TransferDailyLimit: 10
})

const editForm = ref({
  key: '',
  name: '',
  description: '',
  isDefault: false,
  sortOrder: 0,
  subscriptionAutoApproveDailyLimit: 0,
  watchRetentionEnabled: false,
  watchRetentionDays: 30,
  watchRetentionMinMinutes: undefined as number | null | undefined,
  p115PlaybackMode: 'personal' as 'personal' | 'system',
  p115PlaybackAccountId: '',
  p115SeatHostEnabled: false,
  p115TransferHourlyLimit: 5,
  p115TransferDailyLimit: 10
})

const policyForm = ref<PlanGroupEmbyPolicyTemplateUpdateRequest>({
  simultaneousStreamLimit: 3,
  enableContentDownloading: false,
  enableLiveTvAccess: false,
  enableSyncTranscoding: false,
  enableAudioPlaybackTranscoding: false,
  enableVideoPlaybackTranscoding: false,
  enablePlaybackRemuxing: true,
  enableRemoteAccess: true
})

const defaultGroup = computed(() => groups.value.find(group => group.isDefault) ?? null)
const referenceCount = computed(() => groups.value.reduce((sum, item) => sum + (item.planCount ?? 0) + (item.userCount ?? 0), 0))
const mediaLibraryTemplateCount = computed(() => groups.value.reduce((sum, item) => sum + (item.mediaLibraryCount ?? 0), 0))
/** 同步批次卡片的展示数据：进度、失败用户摘要与可执行动作。 */
const syncBatchCompletedCount = (batch: EmbyPolicySyncBatchDetail) => batch.syncedCount + batch.failedCount
const syncBatchProgress = (batch: EmbyPolicySyncBatchDetail) =>
  batch.totalCount <= 0 ? 100 : Math.round((syncBatchCompletedCount(batch) / batch.totalCount) * 100)
const canRetrySyncBatch = (batch: EmbyPolicySyncBatchDetail) =>
  batch.failedCount > 0 && (batch.status === 'failed' || batch.status === 'partial_failed')
const syncBatchFailedUsers = (batch: EmbyPolicySyncBatchDetail) => (batch.failedUsers ?? []).slice(0, 5)
const syncBatchHiddenFailedUserCount = (batch: EmbyPolicySyncBatchDetail) =>
  Math.max(batch.failedCount - syncBatchFailedUsers(batch).length, 0)
const createPlaybackAccountOptions = computed(() => buildP115PlaybackAccountOptions(p115Accounts.value))
const editPlaybackAccountOptions = computed(() =>
  buildP115PlaybackAccountOptions(p115Accounts.value, editBoundPlaybackAccount.value))
const groupNameOf = (key?: string) => (key ? groups.value.find(group => group.key === key)?.name || key : '')

/** 列表的 115 播放来源：管理员账号模式显示绑定账号别名，未绑定时明确标出。 */
const p115PlaybackSourceLabel = (group: ManagedPlanGroup) => {
  if (group.p115PlaybackMode !== 'system') return '用户个人账号'
  const id = group.p115PlaybackAccountId
  return id ? p115PlaybackLabel(p115Accounts.value, id, group.p115PlaybackAccountAlias || id) : '未绑定'
}

/** 判断分组是否允许删除；默认分组是系统兜底分组，不能暴露删除入口。 */
const canDeletePlanGroup = (group: ManagedPlanGroup) => !group.isDefault

/** 把模板保存后返回的同步批次压缩成管理员可执行的结果反馈。 */
const showSyncBatchResult = (batch: EmbyPolicySyncBatchCreated) => {
  if (batch.affectedUserCount > 0) {
    ElMessage.success(`模板已保存，已创建 ${batch.affectedUserCount} 个用户同步任务`)
    return
  }
  ElMessage.success('模板已保存')
}

const showMediaLibraryUpdateResult = (result: PlanGroupMediaLibraryUpdateResult) => {
  if (result.mode === 'deferred') {
    if ((result.outOfSyncUserCount ?? 0) > 0) {
      ElMessage.success(`模板已保存，${result.outOfSyncUserCount} 个用户待同步`)
      return
    }
    ElMessage.success('模板已保存')
    return
  }
  showSyncBatchResult({
    batchId: result.batchId ?? '',
    affectedUserCount: result.affectedUserCount,
    status: result.status,
  })
}

const syncBatchIdFromRoute = () => {
  const value = route.query.syncBatchId
  return typeof value === 'string' ? value.trim() : ''
}

/** 同步批次 ID 记在 localStorage，刷新后恢复；本页见证批次结束时刷新分组摘要。 */
const syncBatches = useTrackedSyncBatches(() => fetchData())

/** 保存模板后跟踪新创建的同步批次；没有受影响用户时不创建跟踪。 */
const trackCreatedSyncBatch = (batch: EmbyPolicySyncBatchCreated) => {
  if (batch.affectedUserCount <= 0 || !batch.batchId) return
  void syncBatches.track(batch.batchId, { fresh: true })
}

const handleMediaLibraryUpdateResult = async (result: PlanGroupMediaLibraryUpdateResult) => {
  showMediaLibraryUpdateResult(result)
  if (result.mode === 'batch' && result.batchId) {
    trackCreatedSyncBatch({
      batchId: result.batchId,
      affectedUserCount: result.affectedUserCount,
      status: result.status,
    })
  }
  await fetchData()
}


/** 从后端模板详情中抽取已选媒体库 ID，避免依赖列表接口的扩展字段。 */
const resolveSelectedLibraryIds = (libraries: MediaLibraryOption[]) => {
  return libraries.map(item => item.id).filter(Boolean)
}

/** 拉取分组列表及摘要字段，作为本页面所有模板入口的基础事实。 */
const fetchData = async () => {
  loading.value = true
  try {
    const res = await getPlanGroups()
    groups.value = res.data ?? []
  } finally {
    loading.value = false
  }
}

let accountRequestVersion = 0
/** 弹窗重新打开时只接受最新请求，避免慢响应恢复已停用的选项。 */
const fetchP115Accounts = async () => {
  const version = ++accountRequestVersion
  p115Accounts.value = []
  try {
    const res = await getP115Accounts()
    if (version === accountRequestVersion) p115Accounts.value = res.data ?? []
  } catch {
    // request interceptor 已负责错误提示。
  }
}

/** 新建成功后清空门槛，下一次启用保号仍须由管理员明确填写。 */
const resetCreateForm = () => {
  createForm.value = {
    key: '',
    name: '',
    description: '',
    isDefault: false,
    sortOrder: 0,
    subscriptionAutoApproveDailyLimit: 0,
    watchRetentionEnabled: false,
    watchRetentionDays: 30,
    watchRetentionMinMinutes: undefined,
    p115PlaybackMode: 'personal',
    p115PlaybackAccountId: '',
    p115SeatHostEnabled: false,
    p115TransferHourlyLimit: 5,
    p115TransferDailyLimit: 10
  }
}

/** 回填分组配置；零门槛表示未填写，已有正数门槛保持不变。 */
const openEditDialog = (group: ManagedPlanGroup) => {
  editBoundPlaybackAccount.value = {
    mode: group.p115PlaybackMode ?? 'personal',
    id: group.p115PlaybackAccountId ?? '',
    alias: group.p115PlaybackAccountAlias,
    hostEnabled: group.p115SeatHostEnabled ?? false,
  }
  editForm.value = {
    key: group.key,
    name: group.name,
    description: group.description ?? '',
    isDefault: group.isDefault,
    sortOrder: group.sortOrder,
    subscriptionAutoApproveDailyLimit: group.subscriptionAutoApproveDailyLimit ?? 0,
    watchRetentionEnabled: group.watchRetentionEnabled ?? false,
    watchRetentionDays: group.watchRetentionDays ?? 30,
    watchRetentionMinMinutes: (group.watchRetentionMinMinutes ?? 0) > 0 ? group.watchRetentionMinMinutes : undefined,
    p115PlaybackMode: editBoundPlaybackAccount.value.mode,
    p115PlaybackAccountId: editBoundPlaybackAccount.value.id,
    p115SeatHostEnabled: editBoundPlaybackAccount.value.hostEnabled,
    p115TransferHourlyLimit: group.p115TransferHourlyLimit ?? 5,
    p115TransferDailyLimit: group.p115TransferDailyLimit ?? 10
  }
  editDialogVisible.value = true
}

/** 套餐转存额度使用两个独立窗口，不要求每日额度大于小时额度。 */
const isValidP115Policy = (mode: string, hourly: number, daily: number) => {
  return (mode === 'personal' || mode === 'system')
    && Number.isInteger(hourly) && hourly >= 1 && hourly <= 100
    && Number.isInteger(daily) && daily >= 1 && daily <= 1000
}

/** 管理员账号模式必须选定播放账号才允许提交；个人账号模式不要求。 */
const isMissingP115PlaybackAccount = (mode: string, accountId: string) => mode === 'system' && !accountId.trim()

/** 只有管理员账号模式随请求提交绑定账号，个人账号模式不带绑定。 */
const p115PlaybackAccountPayload = (mode: string, accountId: string) =>
  mode === 'system' ? { p115PlaybackAccountId: accountId.trim() } : {}

/** 打开媒体库模板弹窗时同时读取 Emby 当前库和该分组已保存模板。 */
const openMediaDialog = async (group: ManagedPlanGroup) => {
  selectedGroup.value = group
  mediaDialogVisible.value = true
  loadingTemplate.value = true
  selectedLibraryIds.value = []
  removedTemplateLibraries.value = []

  try {
    const [libraryRes, settingRes] = await Promise.all([
      getAdminMediaLibraries(),
      getPlanGroupMediaLibraries(group.key)
    ])
    allLibraries.value = libraryRes.data ?? []
    // 勾选集合只保留 Emby 当前存在的库，否则已删除的库会随保存提交并被后端拒绝
    const availableIds = new Set(allLibraries.value.map(library => library.id))
    const savedLibraries = settingRes.data?.libraries ?? []
    selectedLibraryIds.value = resolveSelectedLibraryIds(savedLibraries).filter(id => availableIds.has(id))
    removedTemplateLibraries.value = savedLibraries.filter(library => !availableIds.has(library.id))
  } catch {
    // request interceptor 已负责错误提示；弹窗保留，允许管理员重试。
  } finally {
    loadingTemplate.value = false
  }
}

/** 打开权益模板弹窗时只加载首版托管字段，不把 Emby 全量 Policy 暴露到前端。 */
const openPolicyDialog = async (group: ManagedPlanGroup) => {
  selectedGroup.value = group
  policyDialogVisible.value = true
  loadingTemplate.value = true

  try {
    const res = await getPlanGroupEmbyPolicyTemplate(group.key)
    const template = res.data
    policyForm.value = {
      simultaneousStreamLimit: template.simultaneousStreamLimit,
      enableContentDownloading: template.enableContentDownloading,
      enableLiveTvAccess: template.enableLiveTvAccess,
      enableSyncTranscoding: template.enableSyncTranscoding,
      enableAudioPlaybackTranscoding: template.enableAudioPlaybackTranscoding,
      enableVideoPlaybackTranscoding: template.enableVideoPlaybackTranscoding,
      enablePlaybackRemuxing: template.enablePlaybackRemuxing,
      enableRemoteAccess: template.enableRemoteAccess
    }
  } catch {
    // request interceptor 已负责错误提示；保留默认值避免表单残缺。
  } finally {
    loadingTemplate.value = false
  }
}

/** 校验显式填写的保号门槛再创建分组；关闭时空值按接口约定提交为零。 */
const handleCreate = async () => {
  const retentionError = validateWatchRetention(createForm.value)
  if (retentionError) { ElMessage.warning(retentionError); return }
  if (!createForm.value.key.trim() || !createForm.value.name.trim()) {
    ElMessage.warning('请填写分组标识和分组名称')
    return
  }
  if (!isValidP115Policy(
    createForm.value.p115PlaybackMode,
    createForm.value.p115TransferHourlyLimit,
    createForm.value.p115TransferDailyLimit,
  )) {
    ElMessage.warning('115 转存额度超出允许范围')
    return
  }
  if (isMissingP115PlaybackAccount(createForm.value.p115PlaybackMode, createForm.value.p115PlaybackAccountId)) {
    ElMessage.warning('请选择播放账号')
    return
  }

  const payload: CreatePlanGroupRequest = {
    key: createForm.value.key.trim(),
    name: createForm.value.name.trim(),
    description: createForm.value.description.trim(),
    isDefault: createForm.value.isDefault,
    sortOrder: createForm.value.sortOrder,
    subscriptionAutoApproveDailyLimit: createForm.value.subscriptionAutoApproveDailyLimit,
    watchRetentionEnabled: createForm.value.watchRetentionEnabled,
    watchRetentionDays: createForm.value.watchRetentionDays,
    watchRetentionMinMinutes: createForm.value.watchRetentionMinMinutes ?? 0,
    p115PlaybackMode: createForm.value.p115PlaybackMode,
    p115SeatHostEnabled: createForm.value.p115SeatHostEnabled,
    ...p115PlaybackAccountPayload(createForm.value.p115PlaybackMode, createForm.value.p115PlaybackAccountId),
    p115TransferHourlyLimit: createForm.value.p115TransferHourlyLimit,
    p115TransferDailyLimit: createForm.value.p115TransferDailyLimit
  }

  creating.value = true
  try {
    await createPlanGroup(payload)
    ElMessage.success('分组创建成功')
    dialogVisible.value = false
    resetCreateForm()
    await fetchData()
  } finally {
    creating.value = false
  }
}

/** 保存经过校验的分组配置，避免数字控件或空值转换替管理员指定有效门槛。 */
const handleUpdate = async () => {
  const retentionError = validateWatchRetention(editForm.value)
  if (retentionError) { ElMessage.warning(retentionError); return }
  if (!editForm.value.name.trim()) {
    ElMessage.warning('请输入分组名称')
    return
  }
  if (!isValidP115Policy(
    editForm.value.p115PlaybackMode,
    editForm.value.p115TransferHourlyLimit,
    editForm.value.p115TransferDailyLimit,
  )) {
    ElMessage.warning('115 转存额度超出允许范围')
    return
  }
  if (!editAllowsUnboundPlaybackAccount.value
    && isMissingP115PlaybackAccount(editForm.value.p115PlaybackMode, editForm.value.p115PlaybackAccountId)) {
    ElMessage.warning('请选择播放账号')
    return
  }

  const payload: UpdatePlanGroupRequest = {
    name: editForm.value.name.trim(),
    description: editForm.value.description.trim(),
    isDefault: editForm.value.isDefault,
    sortOrder: editForm.value.sortOrder,
    subscriptionAutoApproveDailyLimit: editForm.value.subscriptionAutoApproveDailyLimit,
    watchRetentionEnabled: editForm.value.watchRetentionEnabled,
    watchRetentionDays: editForm.value.watchRetentionDays,
    watchRetentionMinMinutes: editForm.value.watchRetentionMinMinutes ?? 0,
    p115TransferHourlyLimit: editForm.value.p115TransferHourlyLimit,
    p115TransferDailyLimit: editForm.value.p115TransferDailyLimit
  }
  // 仅提交改动过的车主资格和绑定，避免覆盖其他管理员的更新。
  const { p115PlaybackMode: mode, p115PlaybackAccountId: id } = editForm.value
  const original = editBoundPlaybackAccount.value
  if (editForm.value.p115SeatHostEnabled !== original.hostEnabled) {
    payload.p115SeatHostEnabled = editForm.value.p115SeatHostEnabled
  }
  if (mode !== original.mode || (mode === 'system' && id !== original.id)) {
    payload.p115PlaybackMode = mode
    if (mode === 'system') payload.p115PlaybackAccountId = id.trim()
  }

  updating.value = true
  try {
    await updatePlanGroup(editForm.value.key, payload)
    ElMessage.success('分组更新成功')
    editDialogVisible.value = false
    await fetchData()
  } finally {
    updating.value = false
  }
}

const handleDelete = async (group: ManagedPlanGroup) => {
  if (!canDeletePlanGroup(group)) {
    ElMessage.warning('默认分组不能删除')
    return
  }

  try {
    await ElMessageBox.confirm(
      `确定删除分组 ${group.name} 吗？若仍有用户或套餐引用，后端会直接拒绝。`,
      '删除确认',
      {
        confirmButtonText: '删除',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'el-button--danger'
      }
    )

    await deletePlanGroup(group.key)
    ElMessage.success('分组删除成功')
    await fetchData()
  } catch {
    // cancelled or handled by request interceptor
  }
}

/** 保存分组媒体库模板，并把 409 同步中状态转成明确的页面级反馈。 */
const handleSaveMediaLibraries = async (applyToExistingUsers: boolean = true) => {
  if (!selectedGroup.value) return

  savingLibraries.value = true
  savingLibrariesMode.value = applyToExistingUsers ? 'batch' : 'deferred'
  try {
    const res = await updatePlanGroupMediaLibraries(selectedGroup.value.key, selectedLibraryIds.value, applyToExistingUsers)
    mediaDialogVisible.value = false
    await handleMediaLibraryUpdateResult(res.data)
  } catch (error) {
    if (isConflictError(error)) {
      ElMessage.warning('该分组有同步任务未完成，稍后再保存')
    }
  } finally {
    savingLibraries.value = false
    savingLibrariesMode.value = null
  }
}

/** 保存 Emby 权益模板；后端负责校验托管字段范围和创建同步批次。 */
const handleSavePolicyTemplate = async () => {
  if (!selectedGroup.value) return

  savingPolicy.value = true
  try {
    const res = await updatePlanGroupEmbyPolicyTemplate(selectedGroup.value.key, policyForm.value)
    policyDialogVisible.value = false
    showSyncBatchResult(res.data)
    trackCreatedSyncBatch(res.data)
    await fetchData()
  } catch (error) {
    if (isConflictError(error)) {
      ElMessage.warning('该分组有同步任务未完成，稍后再保存')
    }
  } finally {
    savingPolicy.value = false
  }
}

watch(
  () => route.query.syncBatchId,
  () => {
    const batchId = syncBatchIdFromRoute()
    if (authStore.isAdmin && batchId) void syncBatches.track(batchId)
  }
)

watch([dialogVisible, editDialogVisible], ([create, edit], [wasCreating]) => {
  // 取消新建后不得将未保存的车主授权带给下一分组。
  if (create && !wasCreating) createForm.value.p115SeatHostEnabled = false
  if (authStore.isAdmin && (create || edit)) void fetchP115Accounts()
})

onMounted(async () => {
  if (authStore.isAdmin) void fetchP115Accounts()
  await fetchData()
  if (!authStore.isAdmin) return
  const batchId = syncBatchIdFromRoute()
  await Promise.all([syncBatches.restore(), batchId ? syncBatches.track(batchId) : Promise.resolve()])
})
const rankDialog = ref(false)
const rankSaving = ref(false)
const rankDraft = ref<Record<string, number | undefined>>({})
/** 等级必须由管理员明确填写，不复用页面展示排序。 */
function openRanks() {
  rankDraft.value = Object.fromEntries(groups.value.map(g => [g.key, g.entitlementRank ?? undefined]))
  rankDialog.value = true
}
/** 一次提交完整等级映射，失败保留输入以便修正后重试。 */
async function saveRanks() {
  const values = Object.values(rankDraft.value)
  if (values.some(v => v === undefined || !Number.isInteger(v) || v < 0) || new Set(values).size !== values.length) { ElMessage.warning('请为每组填写不同的非负整数等级'); return }
  rankSaving.value = true
  try { await setEntitlementRanks(rankDraft.value as Record<string, number>); rankDialog.value = false; await fetchData(); ElMessage.success('权益等级已保存') } finally { rankSaving.value = false }
}
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard
      :hide-title="props.embedded"
      title="用户分组 / 权益模板"
    >
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">{{ groups.length }} 个分组</span>
      </template>

      <template #actions>
        <div class="flex flex-wrap items-center justify-end gap-3">
          <button
            @click="fetchData"
            class="inline-flex h-11 w-11 items-center justify-center cursor-pointer rounded-xl border border-gray-200 bg-white text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900"
            aria-label="刷新用户分组列表"
          >
            <el-icon :size="20"><Refresh /></el-icon>
          </button>
          <button
            type="button"
            v-if="authStore.isAdmin"
            @click="openRanks"
            class="inline-flex h-11 shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-100 hover:text-gray-900 cursor-pointer"
          >
            <el-icon><Setting /></el-icon>
            <span>权益等级</span>
          </button>
          <button
            type="button"
            data-test="default-order-entry"
            v-if="authStore.isAdmin"
            @click="defaultOrderDialogVisible = true"
            class="inline-flex h-11 shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-xl border border-gray-200 bg-white px-4 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-100 hover:text-gray-900 cursor-pointer"
          >
            <el-icon><Sort /></el-icon>
            <span>默认顺序</span>
            <span v-if="defaultOrderApply?.progressLabel" class="text-xs font-medium tabular-nums text-ember">
              · {{ defaultOrderApply.progressLabel }}
            </span>
          </button>
          <button
            v-if="authStore.isAdmin"
            @click="dialogVisible = true"
            class="btn-ember inline-flex h-11 shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-xl px-4 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99] cursor-pointer"
          >
            <el-icon><Plus /></el-icon>
            <span>新建分组</span>
          </button>
        </div>
      </template>
    </EmberPageHeaderCard>

    <div class="grid gap-4 lg:grid-cols-3">
      <div class="rounded-2xl border border-gray-100 bg-white p-5 shadow-sm">
        <div class="text-sm font-semibold text-gray-500">默认分组</div>
        <div class="mt-3 flex items-center gap-3">
          <div class="flex h-11 w-11 items-center justify-center rounded-2xl bg-amber-50 text-amber-500">
            <el-icon :size="22"><CollectionTag /></el-icon>
          </div>
          <div>
            <div class="text-lg font-semibold text-gray-900">{{ defaultGroup?.name || '未设置' }}</div>
            <div class="text-sm text-gray-500">{{ defaultGroup?.key || '暂无默认分组' }}</div>
          </div>
        </div>
      </div>

      <EmberMetricCard title="媒体库模板" :value="mediaLibraryTemplateCount" />

      <EmberMetricCard title="分组引用总量" :value="referenceCount" />
    </div>

    <div
      v-for="tracked in syncBatches.batches.value.filter(item => item.detail)"
      :key="tracked.id"
      data-test="sync-batch-card"
      class="rounded-2xl border border-gray-100 bg-white p-5 shadow-sm"
    >
      <template v-if="tracked.detail">
        <div class="flex flex-col gap-4 md:flex-row md:items-center md:justify-between">
          <div>
            <div class="flex items-center gap-2">
              <span class="text-sm font-semibold text-gray-900">Emby Policy 同步</span>
              <span class="text-xs text-gray-500">{{ groupNameOf(tracked.detail.planGroupKey) }}</span>
              <el-tag :type="resolveGroupPolicySyncPresentation(tracked.detail.status).tagType" effect="light" round size="small">
                {{ resolveGroupPolicySyncPresentation(tracked.detail.status).label }}
              </el-tag>
            </div>
            <div class="mt-1 text-xs text-gray-500">
              {{ syncBatchCompletedCount(tracked.detail) }}/{{ tracked.detail.totalCount }}，失败 {{ tracked.detail.failedCount }}
            </div>
          </div>
          <div class="flex w-full items-start gap-3 md:w-96">
            <div class="flex min-w-0 flex-1 flex-col gap-3 md:items-end">
              <div class="w-full">
                <el-progress :percentage="syncBatchProgress(tracked.detail)" :status="tracked.detail.status === 'failed' ? 'exception' : undefined" />
              </div>
              <button
                v-if="canRetrySyncBatch(tracked.detail)"
                data-test="sync-batch-retry"
                @click="syncBatches.retry(tracked.id)"
                :disabled="tracked.retrying"
                class="btn-ember inline-flex cursor-pointer items-center justify-center gap-2 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md disabled:opacity-70"
              >
                <el-icon><Refresh /></el-icon>
                <span>{{ tracked.retrying ? '重试中...' : '重试失败项' }}</span>
              </button>
            </div>
            <button
              v-if="isTerminalSyncStatus(tracked.detail.status)"
              type="button"
              data-test="sync-batch-dismiss"
              aria-label="关闭同步结果"
              class="inline-flex h-8 w-8 shrink-0 cursor-pointer items-center justify-center rounded-lg text-gray-400 transition-colors hover:bg-gray-100 hover:text-gray-700"
              @click="syncBatches.dismiss(tracked.id)"
            >
              <el-icon><Close /></el-icon>
            </button>
          </div>
        </div>

        <div
          v-if="syncBatchFailedUsers(tracked.detail).length > 0"
          class="mt-4 rounded-xl border border-red-100 bg-red-50/60 p-3"
        >
          <div class="mb-2 text-xs font-semibold text-red-700">失败用户</div>
          <div class="space-y-1.5">
            <div
              v-for="item in syncBatchFailedUsers(tracked.detail)"
              :key="item.userId || item.embyId || item.username || item.error"
              class="grid gap-1 text-xs md:grid-cols-[minmax(8rem,12rem)_1fr] md:gap-3"
            >
              <span class="min-w-0 truncate font-medium text-gray-800">
                {{ item.username || item.userId || item.embyId || '未知用户' }}
              </span>
              <span class="text-red-600 md:text-right">{{ item.error }}</span>
            </div>
          </div>
          <div v-if="syncBatchHiddenFailedUserCount(tracked.detail) > 0" class="mt-2 text-xs text-red-500">
            另有 {{ syncBatchHiddenFailedUserCount(tracked.detail) }} 个失败用户
          </div>
        </div>
      </template>
    </div>

    <EmberTableCard :data="groups" :loading="loading">
      <template #header>
        <div class="flex items-center justify-between">
          <h2 class="text-base font-semibold text-gray-900">分组列表</h2>
        </div>
      </template>

      <el-table-column label="分组" min-width="240">
        <template #default="{ row }">
          <div class="flex items-center gap-3">
            <div class="flex h-10 w-10 items-center justify-center rounded-2xl bg-orange-50 text-orange-500">
              <el-icon><CollectionTag /></el-icon>
            </div>
            <div>
              <div class="flex items-center gap-2">
                <span class="font-semibold text-gray-900">{{ row.name }}</span>
                <el-tag v-if="row.isDefault" type="warning" effect="light" round size="small">默认</el-tag>
              </div>
              <div class="text-xs text-gray-500">{{ row.key }}</div>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="说明" min-width="220">
        <template #default="{ row }">
          <span class="text-sm text-gray-600">{{ row.description || '无说明' }}</span>
        </template>
      </el-table-column>

      <el-table-column label="媒体库" width="110">
        <template #default="{ row }">
          <span class="font-medium text-gray-700">{{ row.mediaLibraryCount ?? 0 }}</span>
        </template>
      </el-table-column>

      <el-table-column label="套餐数" width="100">
        <template #default="{ row }">
          <span class="font-medium text-gray-700">{{ row.planCount ?? 0 }}</span>
        </template>
      </el-table-column>

      <el-table-column label="显式用户" width="110">
        <template #default="{ row }">
          <span class="font-medium text-gray-700">{{ row.userCount ?? 0 }}</span>
        </template>
      </el-table-column>

      <el-table-column label="同步" width="110">
        <template #default="{ row }">
          <el-tag :type="resolveGroupPolicySyncPresentation(row.policySyncStatus).tagType" effect="light" round size="small">
            {{ resolveGroupPolicySyncPresentation(row.policySyncStatus).label }}
          </el-tag>
        </template>
      </el-table-column>

      <el-table-column label="自动通过" width="120">
        <template #default="{ row }">
          <span class="font-medium text-gray-700">{{ row.subscriptionAutoApproveDailyLimit ?? 0 }}/天</span>
        </template>
      </el-table-column>

      <el-table-column label="115 播放" min-width="180">
        <template #default="{ row }">
          <div class="space-y-1">
            <span class="text-sm font-medium text-gray-700">
              {{ p115PlaybackSourceLabel(row) }}
              <el-tag v-if="row.p115SeatHostEnabled" type="success" size="small">允许成为车主</el-tag>
            </span>
            <div class="text-xs tabular-nums text-gray-500">
              {{ row.p115TransferHourlyLimit }}/小时 · {{ row.p115TransferDailyLimit }}/天
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column label="权益等级" width="110"><template #default="{ row }">{{ row.entitlementRank ?? '未配置' }}</template></el-table-column>
      <el-table-column label="排序" width="90">
        <template #default="{ row }">
          <span class="text-gray-600">{{ row.sortOrder }}</span>
        </template>
      </el-table-column>

      <el-table-column v-if="authStore.isAdmin" label="操作" width="220" fixed="right">
        <template #default="{ row }">
          <div class="flex items-center justify-end gap-1">
            <el-tooltip content="媒体库模板" placement="top">
              <button
                @click="openMediaDialog(row)"
                class="cursor-pointer rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-orange-50 hover:text-orange-600"
                aria-label="配置媒体库模板"
              >
                <el-icon :size="18"><FolderOpened /></el-icon>
              </button>
            </el-tooltip>
            <el-tooltip content="Emby 权益模板" placement="top">
              <button
                @click="openPolicyDialog(row)"
                class="cursor-pointer rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-blue-50 hover:text-blue-600"
                aria-label="配置 Emby 权益模板"
              >
                <el-icon :size="18"><Setting /></el-icon>
              </button>
            </el-tooltip>
            <el-tooltip content="编辑" placement="top">
              <button
                @click="openEditDialog(row)"
                class="cursor-pointer rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-blue-50 hover:text-blue-600"
                aria-label="编辑用户分组"
              >
                <el-icon :size="18"><EditPen /></el-icon>
              </button>
            </el-tooltip>
            <el-tooltip v-if="canDeletePlanGroup(row)" content="删除" placement="top">
              <button
                @click="handleDelete(row)"
                class="cursor-pointer rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-red-50 hover:text-red-600"
                aria-label="删除用户分组"
              >
                <el-icon :size="18"><Delete /></el-icon>
              </button>
            </el-tooltip>
          </div>
        </template>
      </el-table-column>
    </EmberTableCard>

    <EmberFormDialog
      v-if="authStore.isAdmin"
      v-model="dialogVisible"
      title="新建用户分组"
      width="680px"
    >
      <div>
        <el-form label-position="top" class="space-y-4">
          <el-form-item label="分组标识">
            <el-input v-model="createForm.key" placeholder="例如：VIP_A" class="input-ember" />
            <p class="mt-1 text-xs text-gray-500">分组标识会作为稳定引用保存，创建后不支持修改。</p>
          </el-form-item>

          <el-form-item label="分组名称">
            <el-input v-model="createForm.name" placeholder="例如：新客优惠组" class="input-ember" />
          </el-form-item>

          <el-form-item label="说明">
            <el-input v-model="createForm.description" type="textarea" :rows="3" placeholder="可选，说明这个分组给谁用" class="input-ember" />
          </el-form-item>

          <div class="grid grid-cols-1 gap-6 md:grid-cols-2">
            <el-form-item label="排序">
              <el-input-number v-model="createForm.sortOrder" :min="0" class="w-full !w-full form-number" />
            </el-form-item>

            <el-form-item label="默认分组">
              <div class="flex h-10 items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
                <el-switch v-model="createForm.isDefault" active-text="是" inactive-text="否" />
              </div>
            </el-form-item>
          </div>

          <el-form-item label="观看保号">
            <div class="flex h-[42px] w-full items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
              <span class="text-sm text-gray-600">{{ createForm.watchRetentionEnabled ? '开启' : '关闭' }}</span>
              <el-switch v-model="createForm.watchRetentionEnabled" aria-label="开启观看保号" />
            </div>
          </el-form-item>
          <template v-if="createForm.watchRetentionEnabled">
            <el-form-item label="考核周期（天）"><el-input-number v-model="createForm.watchRetentionDays" :min="1" :max="3650" :precision="0" class="form-number w-full" /></el-form-item>
            <el-form-item label="最低观看分钟数"><el-input-number v-model="createForm.watchRetentionMinMinutes" :min="1" :max="5256000" :precision="0" class="form-number w-full" /></el-form-item>
          </template>
          <el-form-item label="每日自动通过订阅数">
            <el-input-number
              v-model="createForm.subscriptionAutoApproveDailyLimit"
              :min="0"
              :step="1"
              :precision="0"
              class="w-full !w-full form-number"
            />
            <p class="mt-1 text-xs text-gray-500">0 表示该分组全部订阅都进入人工审核。</p>
          </el-form-item>

          <div class="rounded-2xl border border-gray-200 bg-gray-50/60 p-4">
            <div class="mb-4 text-sm font-semibold text-gray-900">115 播放策略</div>
            <el-form-item label="播放账号来源">
              <el-select v-model="createForm.p115PlaybackMode" class="w-full form-select">
                <el-option label="用户个人账号" value="personal" />
                <el-option label="管理员账号" value="system" />
              </el-select>
            </el-form-item>
            <el-form-item
              v-if="createForm.p115PlaybackMode === 'system'"
              label="播放账号"
              required
              data-test="create-p115-playback-account"
            >
              <el-select
                v-model="createForm.p115PlaybackAccountId"
                placeholder="请选择播放账号"
                class="w-full form-select"
              >
                <el-option
                  v-for="option in createPlaybackAccountOptions"
                  :key="option.id"
                  :label="option.label"
                  :value="option.id"
                />
              </el-select>
            </el-form-item>
            <el-form-item label="允许成为 115 车主">
              <div class="flex h-[42px] w-full items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
                <span class="text-sm text-gray-600">{{ createForm.p115SeatHostEnabled ? '开启' : '关闭' }}</span>
                <el-switch v-model="createForm.p115SeatHostEnabled" aria-label="允许成为 115 车主" />
              </div>
            </el-form-item>
            <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
              <el-form-item label="滚动小时转存额度">
                <el-input-number
                  v-model="createForm.p115TransferHourlyLimit"
                  :min="1"
                  :max="100"
                  :step="1"
                  :precision="0"
                  class="w-full !w-full form-number"
                />
              </el-form-item>
              <el-form-item label="每日转存额度">
                <el-input-number
                  v-model="createForm.p115TransferDailyLimit"
                  :min="1"
                  :max="1000"
                  :step="1"
                  :precision="0"
                  class="w-full !w-full form-number"
                />
              </el-form-item>
            </div>
            <p class="text-xs text-gray-500">两个额度按独立时间窗口计算，不要求每日额度大于小时额度。</p>
          </div>
        </el-form>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button
            type="button"
            @click="dialogVisible = false"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-100"
          >
            取消
          </button>
          <button
            @click="handleCreate"
            :disabled="creating"
            class="btn-ember rounded-xl px-6 py-2.5 text-sm font-semibold disabled:opacity-70 cursor-pointer"
          >
            {{ creating ? '创建中...' : '确认创建' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      v-if="authStore.isAdmin"
      v-model="editDialogVisible"
      title="编辑用户分组"
      width="680px"
    >
      <div>
        <el-form label-position="top" class="space-y-4">
          <el-form-item label="分组标识">
            <el-input :model-value="editForm.key" disabled class="input-ember" />
          </el-form-item>

          <el-form-item label="分组名称">
            <el-input v-model="editForm.name" placeholder="例如：新客优惠组" class="input-ember" />
          </el-form-item>

          <el-form-item label="说明">
            <el-input v-model="editForm.description" type="textarea" :rows="3" placeholder="可选，说明这个分组给谁用" class="input-ember" />
          </el-form-item>

          <div class="grid grid-cols-1 gap-6 md:grid-cols-2">
            <el-form-item label="排序">
              <el-input-number v-model="editForm.sortOrder" :min="0" class="w-full !w-full form-number" />
            </el-form-item>

            <el-form-item label="默认分组">
              <div class="flex h-10 items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
                <el-switch v-model="editForm.isDefault" active-text="是" inactive-text="否" />
              </div>
            </el-form-item>
          </div>

          <el-form-item label="观看保号">
            <div class="flex h-[42px] w-full items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
              <span class="text-sm text-gray-600">{{ editForm.watchRetentionEnabled ? '开启' : '关闭' }}</span>
              <el-switch v-model="editForm.watchRetentionEnabled" aria-label="开启观看保号" />
            </div>
          </el-form-item>
          <template v-if="editForm.watchRetentionEnabled">
            <el-form-item label="考核周期（天）"><el-input-number v-model="editForm.watchRetentionDays" :min="1" :max="3650" :precision="0" class="form-number w-full" /></el-form-item>
            <el-form-item label="最低观看分钟数"><el-input-number v-model="editForm.watchRetentionMinMinutes" :min="1" :max="5256000" :precision="0" class="form-number w-full" /></el-form-item>
          </template>
          <el-form-item label="每日自动通过订阅数">
            <el-input-number
              v-model="editForm.subscriptionAutoApproveDailyLimit"
              :min="0"
              :step="1"
              :precision="0"
              class="w-full !w-full form-number"
            />
            <p class="mt-1 text-xs text-gray-500">0 表示该分组全部订阅都进入人工审核。</p>
          </el-form-item>

          <div class="rounded-2xl border border-gray-200 bg-gray-50/60 p-4">
            <div class="mb-4 text-sm font-semibold text-gray-900">115 播放策略</div>
            <el-form-item label="播放账号来源">
              <el-select v-model="editForm.p115PlaybackMode" class="w-full form-select">
                <el-option label="用户个人账号" value="personal" />
                <el-option label="管理员账号" value="system" />
              </el-select>
            </el-form-item>
            <el-form-item
              v-if="editForm.p115PlaybackMode === 'system'"
              label="播放账号"
              :required="!editAllowsUnboundPlaybackAccount"
              data-test="edit-p115-playback-account"
            >
              <el-select
                v-model="editForm.p115PlaybackAccountId"
                placeholder="请选择播放账号"
                class="w-full form-select"
              >
                <el-option
                  v-for="option in editPlaybackAccountOptions"
                  :key="option.id"
                  :label="option.label"
                  :value="option.id"
                />
              </el-select>
            </el-form-item>
            <el-form-item label="允许成为 115 车主">
              <div class="flex h-[42px] w-full items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
                <span class="text-sm text-gray-600">{{ editForm.p115SeatHostEnabled ? '开启' : '关闭' }}</span>
                <el-switch v-model="editForm.p115SeatHostEnabled" aria-label="允许成为 115 车主" />
              </div>
            </el-form-item>
            <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
              <el-form-item label="滚动小时转存额度">
                <el-input-number
                  v-model="editForm.p115TransferHourlyLimit"
                  :min="1"
                  :max="100"
                  :step="1"
                  :precision="0"
                  class="w-full !w-full form-number"
                />
              </el-form-item>
              <el-form-item label="每日转存额度">
                <el-input-number
                  v-model="editForm.p115TransferDailyLimit"
                  :min="1"
                  :max="1000"
                  :step="1"
                  :precision="0"
                  class="w-full !w-full form-number"
                />
              </el-form-item>
            </div>
            <p class="text-xs text-gray-500">两个额度按独立时间窗口计算，不要求每日额度大于小时额度。</p>
          </div>
        </el-form>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button
            type="button"
            @click="editDialogVisible = false"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-100"
          >
            取消
          </button>
          <button
            @click="handleUpdate"
            :disabled="updating"
            class="btn-ember rounded-xl px-6 py-2.5 text-sm font-semibold disabled:opacity-70 cursor-pointer"
          >
            {{ updating ? '保存中...' : '保存修改' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      v-if="authStore.isAdmin"
      v-model="mediaDialogVisible"
      title="媒体库模板"
      width="680px"
    >
      <div>
        <div v-loading="loadingTemplate" class="space-y-4">
          <div class="flex items-center justify-between rounded-2xl border border-gray-100 bg-gray-50 px-4 py-3">
            <div>
              <div class="text-sm font-semibold text-gray-900">{{ selectedGroup?.name || '-' }}</div>
              <div class="text-xs text-gray-500">{{ selectedGroup?.key || '-' }}</div>
            </div>
            <el-tag type="info" effect="light" round>{{ selectedLibraryIds.length }} 个媒体库</el-tag>
          </div>

          <p
            v-if="removedTemplateLibraries.length > 0"
            data-test="removed-template-libraries"
            class="rounded-xl border border-amber-200 bg-amber-50 px-4 py-2.5 text-sm text-amber-700"
          >
            {{ removedTemplateLibraries.map(library => library.name).join('、') }} 已不在 Emby 中，保存后从模板移除
          </p>

          <EmberEmptyStateCard
            v-if="!loadingTemplate && allLibraries.length === 0"
            title="暂无可选媒体库"
            description="请先确认 Emby 配置和媒体库同步状态。"
            :icon="FolderOpened"
            compact
          />

          <div v-else class="grid max-h-[28rem] gap-3 overflow-y-auto pr-1 md:grid-cols-2">
            <label
              v-for="library in allLibraries"
              :key="library.id"
              class="flex cursor-pointer items-start gap-3 rounded-2xl border border-gray-200 bg-white p-4 transition-colors hover:border-ember/40 hover:bg-ember/5"
            >
              <el-checkbox v-model="selectedLibraryIds" :value="library.id" size="large" />
              <span class="min-w-0">
                <span class="block truncate text-sm font-semibold text-gray-900">{{ library.name }}</span>
                <span class="mt-1 block text-xs text-gray-500">{{ formatMediaLibrarySummary(library) }}</span>
              </span>
            </label>
          </div>
        </div>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button
            type="button"
            @click="mediaDialogVisible = false"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-100"
          >
            取消
          </button>
          <button
            @click="handleSaveMediaLibraries(false)"
            :disabled="savingLibraries || loadingTemplate"
            class="rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-semibold text-gray-700 transition-colors hover:bg-gray-100 disabled:opacity-70 cursor-pointer"
          >
            {{ savingLibraries && savingLibrariesMode === 'deferred' ? '保存中...' : '仅保存模板' }}
          </button>
          <button
            @click="handleSaveMediaLibraries(true)"
            :disabled="savingLibraries || loadingTemplate"
            class="btn-ember rounded-xl px-6 py-2.5 text-sm font-semibold disabled:opacity-70 cursor-pointer"
          >
            {{ savingLibraries && savingLibrariesMode === 'batch' ? '保存中...' : '保存并同步现有用户' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      v-if="authStore.isAdmin"
      v-model="policyDialogVisible"
      title="Emby 权益模板"
      width="680px"
    >
      <div>
        <el-form v-loading="loadingTemplate" label-position="top" class="space-y-4">
          <div class="rounded-2xl border border-gray-100 bg-gray-50 px-4 py-3">
            <div class="text-sm font-semibold text-gray-900">{{ selectedGroup?.name || '-' }}</div>
            <div class="text-xs text-gray-500">{{ selectedGroup?.key || '-' }}</div>
          </div>

          <el-form-item label="同时播放数">
            <el-input-number
              v-model="policyForm.simultaneousStreamLimit"
              :min="0"
              :max="99"
              class="w-full !w-full form-number"
            />
          </el-form-item>

          <div class="grid gap-3 md:grid-cols-2">
            <div class="flex items-center justify-between rounded-xl border border-gray-200 bg-gray-50 p-3">
              <span class="text-sm font-medium text-gray-700">允许下载</span>
              <el-switch v-model="policyForm.enableContentDownloading" aria-label="允许下载" />
            </div>
            <div class="flex items-center justify-between rounded-xl border border-gray-200 bg-gray-50 p-3">
              <span class="text-sm font-medium text-gray-700">Live TV</span>
              <el-switch v-model="policyForm.enableLiveTvAccess" aria-label="Live TV" />
            </div>
            <div class="flex items-center justify-between rounded-xl border border-gray-200 bg-gray-50 p-3">
              <span class="text-sm font-medium text-gray-700">同步转码</span>
              <el-switch v-model="policyForm.enableSyncTranscoding" aria-label="同步转码" />
            </div>
            <div class="flex items-center justify-between rounded-xl border border-gray-200 bg-gray-50 p-3">
              <span class="text-sm font-medium text-gray-700">音频转码</span>
              <el-switch v-model="policyForm.enableAudioPlaybackTranscoding" aria-label="音频转码" />
            </div>
            <div class="flex items-center justify-between rounded-xl border border-gray-200 bg-gray-50 p-3">
              <span class="text-sm font-medium text-gray-700">视频转码</span>
              <el-switch v-model="policyForm.enableVideoPlaybackTranscoding" aria-label="视频转码" />
            </div>
            <div class="flex items-center justify-between rounded-xl border border-gray-200 bg-gray-50 p-3">
              <span class="text-sm font-medium text-gray-700">Remux</span>
              <el-switch v-model="policyForm.enablePlaybackRemuxing" aria-label="Remux" />
            </div>
            <div class="flex items-center justify-between rounded-xl border border-gray-200 bg-gray-50 p-3 md:col-span-2">
              <span class="text-sm font-medium text-gray-700">远程访问</span>
              <el-switch v-model="policyForm.enableRemoteAccess" aria-label="远程访问" />
            </div>
          </div>
        </el-form>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button
            type="button"
            @click="policyDialogVisible = false"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-100"
          >
            取消
          </button>
          <button
            @click="handleSavePolicyTemplate"
            :disabled="savingPolicy || loadingTemplate"
            class="btn-ember rounded-xl px-6 py-2.5 text-sm font-semibold disabled:opacity-70 cursor-pointer"
          >
            {{ savingPolicy ? '保存中...' : '保存模板' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
  <EmberFormDialog v-if="authStore.isAdmin" v-model="rankDialog" title="配置权益等级" width="520px">
    <div>
      <p class="mb-4 text-sm text-gray-500">等级越高越优先生效。</p>
      <el-form label-position="top" class="grid grid-cols-1 gap-x-6 sm:grid-cols-2">
        <el-form-item v-for="group in groups" :key="group.key" :label="group.name">
          <el-input-number v-model="rankDraft[group.key]" :min="0" :precision="0" class="w-full !w-full form-number" />
        </el-form-item>
      </el-form>
    </div>
    <template #footer>
      <div class="flex justify-end gap-3">
        <button
          type="button"
          :disabled="rankSaving"
          @click="rankDialog = false"
          class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-100 disabled:opacity-70"
        >取消</button>
        <button
          type="button"
          :disabled="rankSaving"
          @click="saveRanks"
          class="btn-ember cursor-pointer rounded-xl px-6 py-2.5 text-sm font-semibold disabled:opacity-70"
        >{{ rankSaving ? '保存中…' : '保存并校验' }}</button>
      </div>
    </template>
  </EmberFormDialog>
  <EmberFormDialog v-if="authStore.isAdmin" v-model="defaultOrderDialogVisible" title="默认媒体库顺序" width="760px">
    <DefaultLibraryOrderCard v-if="defaultOrderApply" :apply="defaultOrderApply" />
  </EmberFormDialog>
</template>
