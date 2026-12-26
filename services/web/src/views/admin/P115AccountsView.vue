<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Document, Key, Plus } from '@element-plus/icons-vue'

import {
  createP115Account,
  getP115Accounts,
  replaceP115AccountCookie,
  setP115AccountEnabled,
  updateP115AccountCleanupCapacity,
  updateP115AccountPlaybackConfig,
  updateP115AccountSourceLocation,
  validateP115Account,
} from '@/api/admin'
import P115QRBinding from '@/components/account/P115QRBinding.vue'
import { withAccountChange, withDirectoryCreation } from '@/utils/p115Binding'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import type {
  CreateP115AccountRequest,
  P115Account,
  P115AccountRole,
  P115AccountStatus,
  P115QRInput,
} from '@/types/api'
import { isConflictError } from '@/utils/api-error'
import { formatDateTime } from '@/utils/date'
import {
  P115_ACCOUNT_STATUS_LABELS,
  cleanupCapacityInputValue,
  detectP115CookieAppType,
  formatCleanupCapacityUsage,
  formatLastCleanup,
  p115PlaybackLabel,
  parseCleanupCapacityInput,
} from '@/utils/p115'
import P115TransferTasksPanel from './P115TransferTasksPanel.vue'

type ConfigTarget = Pick<P115Account, 'id' | 'configVersion'>
type AccountAction = 'validate' | 'enable'
type P115Tab = 'accounts' | 'transfers'

interface P115AccountForm {
  role: P115AccountRole
  alias: string
  cookie: string
  appType: string
  userAgent: string
  embyPathPrefix: string
  sourceRootId: string
}

interface P115SourceLocationForm {
  embyPathPrefix: string
  sourceRootId: string
}

interface P115PlaybackConfigForm {
  targetParentPath: string
  maxConcurrentStreams: number
}

const route = useRoute()
const router = useRouter()

const tabs: Array<{ key: P115Tab; label: string; icon: typeof Key }> = [
  { key: 'accounts', label: '账号', icon: Key },
  { key: 'transfers', label: '转存任务', icon: Document },
]

const activeTab = computed<P115Tab>(() => (route.query.tab === 'transfers' ? 'transfers' : 'accounts'))

const accounts = ref<P115Account[]>([])
const loading = ref(false)
const loadFailed = ref(false)
const actionLoading = ref<Record<string, boolean>>({})
let loadRequestVersion = 0

const bindingTabs = [{ key: 'qr', label: '扫码绑定' }, { key: 'manual', label: '手动绑定' }]
const bindingMode = ref('qr')
const createDialogVisible = ref(false)
const createSubmitting = ref(false)
const createForm = ref<P115AccountForm>(newCreateForm())

const replaceDialogVisible = ref(false)
const replaceAccount = ref<P115Account | null>(null)
const replacementCookie = ref('')
const replacementAppType = ref('')
const replaceSubmitting = ref(false)

const sourceLocationDialogVisible = ref(false)
const sourceLocationAccount = ref<ConfigTarget | null>(null)
const sourceLocationForm = ref<P115SourceLocationForm>({ embyPathPrefix: '', sourceRootId: '' })
const sourceLocationSubmitting = ref(false)

const playbackConfigDialogVisible = ref(false)
const playbackConfigAccount = ref<ConfigTarget | null>(null)
const playbackConfigForm = ref<P115PlaybackConfigForm>({ targetParentPath: '', maxConcurrentStreams: 1 })
const playbackConfigSubmitting = ref(false)

const cleanupCapacityDialogVisible = ref(false)
const cleanupCapacityAccount = ref<P115Account | null>(null)
const cleanupCapacityInput = ref('')
const cleanupCapacityError = ref('')
const cleanupCapacitySubmitting = ref(false)

const statusMeta: Record<P115AccountStatus, { label: string; className: string }> = {
  pending: { label: P115_ACCOUNT_STATUS_LABELS.pending, className: 'border-amber-100 bg-amber-50 text-amber-700' },
  active: { label: P115_ACCOUNT_STATUS_LABELS.active, className: 'border-emerald-100 bg-emerald-50 text-emerald-700' },
  expired: { label: P115_ACCOUNT_STATUS_LABELS.expired, className: 'border-red-100 bg-red-50 text-red-700' },
  error: { label: P115_ACCOUNT_STATUS_LABELS.error, className: 'border-red-100 bg-red-50 text-red-700' },
  cooling_down: { label: P115_ACCOUNT_STATUS_LABELS.cooling_down, className: 'border-sky-100 bg-sky-50 text-sky-700' },
  revoked: { label: P115_ACCOUNT_STATUS_LABELS.revoked, className: 'border-gray-200 bg-gray-50 text-gray-600' },
}

const detectedCreateAppType = computed(() => detectP115CookieAppType(createForm.value.cookie))
const resolvedCreateAppType = computed(() => detectedCreateAppType.value || createForm.value.appType.trim())

// 扫码会话只关联角色与基础配置，手动凭证不得进入组件。
const createInput = computed(() => {
  const form = createForm.value
  return {
    role: form.role,
    alias: form.alias.trim(),
    userAgent: form.userAgent.trim(),
    ...(form.role === 'source' && form.embyPathPrefix.trim() ? { embyPathPrefix: form.embyPathPrefix.trim() } : {}),
    ...(form.role === 'source' && form.sourceRootId.trim() ? { sourceRootId: form.sourceRootId.trim() } : {}),
  } satisfies P115QRInput
})
const baseReady = computed(() => {
  const input = createInput.value
  return Boolean(input.alias && input.userAgent && (!input.sourceRootId || input.embyPathPrefix))
})
const createReady = computed(() => Boolean(baseReady.value && createForm.value.cookie.trim() && resolvedCreateAppType.value))
const replacementInput = computed<P115QRInput>(() => ({ accountId: replaceAccount.value?.id, role: replaceAccount.value?.role }))

const detectedReplacementAppType = computed(() => detectP115CookieAppType(replacementCookie.value))
const resolvedReplacementAppType = computed(() => detectedReplacementAppType.value || replacementAppType.value.trim())
const replaceReady = computed(() => Boolean(
  replaceAccount.value
  && replacementCookie.value.trim()
  && resolvedReplacementAppType.value,
))
const sourceLocationReady = computed(() => Boolean(
  sourceLocationAccount.value
  && sourceLocationForm.value.embyPathPrefix.trim()
  && sourceLocationForm.value.sourceRootId.trim(),
))
const playbackConfigReady = computed(() => Boolean(
  playbackConfigAccount.value
  && playbackConfigForm.value.targetParentPath.trim()
  && Number.isInteger(playbackConfigForm.value.maxConcurrentStreams)
  && playbackConfigForm.value.maxConcurrentStreams >= 1
  && playbackConfigForm.value.maxConcurrentStreams <= 2147483647,
))

/** 返回新的空白表单，避免 Cookie 在弹窗之间残留。 */
function newCreateForm(): P115AccountForm {
  return {
    role: 'source',
    alias: '',
    cookie: '',
    appType: '',
    userAgent: '',
    embyPathPrefix: '',
    sourceRootId: '',
  }
}

/** 拉取安全摘要；后端响应没有任何 Cookie 字段。 */
async function loadAccounts(): Promise<boolean> {
  // 多账号操作可能并发刷新；只允许最后发出的请求覆盖页面状态。
  const requestVersion = ++loadRequestVersion
  loading.value = true
  loadFailed.value = false
  try {
    const response = await getP115Accounts()
    if (requestVersion === loadRequestVersion) {
      accounts.value = response.data
      return true
    }
  } catch {
    if (requestVersion === loadRequestVersion) {
      loadFailed.value = true
    }
  } finally {
    if (requestVersion === loadRequestVersion) {
      loading.value = false
    }
  }
  return false
}

/** 切换到扫码前清除手动输入的凭证。 */
function switchBindingMode(mode: string): void {
  if (createSubmitting.value || replaceSubmitting.value || bindingMode.value === mode) return
  createForm.value.cookie = createForm.value.appType = ''
  replacementCookie.value = replacementAppType.value = ''
  bindingMode.value = mode
}

/** 以服务端最新摘要展示扫码后的启用状态和待补齐目录。 */
async function completeScan(accountId: string): Promise<void> {
  if (bindingMode.value !== 'qr') return
  if (createDialogVisible.value) closeCreateDialog()
  else if (replaceDialogVisible.value && replaceAccount.value?.id === accountId) closeReplaceDialog()
  else return
  await loadAccounts()
}

/** 每次新建都默认扫码，手动绑定可独立使用。 */
function openCreateDialog(): void {
  bindingMode.value = 'qr'
  createForm.value = newCreateForm()
  createDialogVisible.value = true
}

/** 关闭创建弹窗时立即丢弃 Cookie 和其他未提交内容。 */
function closeCreateDialog(): void {
  createDialogVisible.value = false
  createForm.value = newCreateForm()
}

/** 创建账号后重新读取服务端摘要，不在前端缓存写入请求中的 Cookie。 */
async function submitCreate(): Promise<void> {
  if (bindingMode.value !== 'manual' || !createReady.value || createSubmitting.value) return

  const payload: CreateP115AccountRequest = {
    ...createInput.value,
    cookie: createForm.value.cookie.trim(),
    appType: resolvedCreateAppType.value,
  }

  createSubmitting.value = true
  try {
    await createP115Account(payload)
    closeCreateDialog()
    ElMessage.success('115 账号已添加')
    await loadAccounts()
  } catch {
    // request 拦截器已展示后端的参数或权限错误，表单保持打开便于修正。
  } finally {
    createSubmitting.value = false
  }
}

function actionKey(accountID: string, action: AccountAction): string {
  return `${accountID}:${action}`
}

function isActionLoading(accountID: string, action: AccountAction): boolean {
  return actionLoading.value[actionKey(accountID, action)] === true
}

function isAccountBusy(accountID: string): boolean {
  return isActionLoading(accountID, 'validate') || isActionLoading(accountID, 'enable')
}

function setActionLoading(accountID: string, action: AccountAction, value: boolean): void {
  actionLoading.value = {
    ...actionLoading.value,
    [actionKey(accountID, action)]: value,
  }
}

/** 验证可能以 502 失败但仍持久化 error 状态，因此失败后也重新拉取摘要。 */
async function handleValidate(account: P115Account): Promise<void> {
  if (isAccountBusy(account.id)) return

  setActionLoading(account.id, 'validate', true)
  try {
    const result = await validateP115Account(account.id)
    if (result.valid) {
      ElMessage.success('115 账号验证通过')
    } else {
      ElMessage.warning('Cookie 已失效，请替换后重新验证')
    }
    await loadAccounts()
  } catch {
    await loadAccounts()
  } finally {
    setActionLoading(account.id, 'validate', false)
  }
}

/** 绑定该播放账号的套餐分组名称，用顿号连接；没有绑定时为空串。 */
function boundPlanGroupNames(account: P115Account): string {
  return (account.boundPlanGroups ?? []).map(group => group.name).join('、')
}

function accountLabel(account: P115Account): string {
  return account.role === 'playback' ? p115PlaybackLabel(accounts.value, account.id, account.alias) : account.alias
}

/** 分组可能在其他页面改绑，只有最新列表明确给出绑定关系时才允许停用。 */
async function confirmDisableBoundAccount(accountID: string): Promise<boolean> {
  if (!(await loadAccounts())) return false
  const account = accounts.value.find(item => item.id === accountID)
  if (!account?.enabled) return false
  if (!account.boundPlanGroups) {
    ElMessage.warning('无法确认绑定分组，请刷新后重试')
    return false
  }
  const groupNames = boundPlanGroupNames(account)
  if (!groupNames) return true
  try {
    await ElMessageBox.confirm(
      `确定停用 ${accountLabel(account)} 吗？${groupNames} 将回退至 Emby 播放。`,
      '停用确认',
      {
        confirmButtonText: '停用',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'el-button--danger',
      },
    )
    return true
  } catch {
    return false
  }
}

/** 只有 active 账号可以启用；停用不受当前验证状态限制。 */
async function handleEnabled(account: P115Account): Promise<void> {
  const enabled = !account.enabled
  if (enabled && (account.status !== 'active' || !configured(account))) return
  if (isAccountBusy(account.id)) return

  setActionLoading(account.id, 'enable', true)
  try {
    if (!enabled && account.role === 'playback' && !(await confirmDisableBoundAccount(account.id))) return
    await setP115AccountEnabled(account.id, enabled)
    ElMessage.success(enabled ? '115 账号已启用' : '115 账号已停用')
    await loadAccounts()
  } catch {
    // 409 等业务冲突由 request 拦截器使用后端原始原因提示。
  } finally {
    setActionLoading(account.id, 'enable', false)
  }
}

/** 取消恢复意愿前重查账号，避免把已恢复的播放账号当作待配置项直接停用。 */
async function cancelRecovery(account: P115Account): Promise<void> {
  if (isAccountBusy(account.id) || account.enabled || !account.enableRequested) return
  setActionLoading(account.id, 'enable', true)
  try {
    if (!(await loadAccounts())) return
    const current = accounts.value.find(item => item.id === account.id)
    if (!current?.enableRequested || current.enabled) return
    await setP115AccountEnabled(account.id, false)
    ElMessage.success('已取消自动恢复')
    await loadAccounts()
  } catch {
    // 请求层展示拒绝原因，保留原状态。
  } finally {
    setActionLoading(account.id, 'enable', false)
  }
}

/** source 账号只有两个位置字段都存在时才具备运行条件。 */
function hasSourceLocation(account: P115Account): boolean {
  return Boolean(account.embyPathPrefix?.trim() && account.sourceRootId?.trim())
}

/** 共享 playback 只有目录快照和并发上限都存在时才允许启用。 */
function hasPlaybackConfig(account: P115Account): boolean {
  return Boolean(account.targetParentPath?.trim() && account.targetParentId?.trim() && account.maxConcurrentStreams && account.maxConcurrentStreams > 0)
}

/** 状态展示与手动启用共享同一套目录及并发条件。 */
function configured(account: P115Account): boolean {
  return account.role === 'source' ? hasSourceLocation(account) : hasPlaybackConfig(account)
}

/** 旧版摘要不带配置版本时，仍按旧接口保存，不伪造版本。 */
function configGuard({ id, configVersion }: ConfigTarget) {
  return configVersion === undefined ? {} : { accountId: id, configVersion }
}

/** 打开 source 位置弹窗，只回填后端允许公开的路径摘要。 */
function openSourceLocationDialog(account: P115Account): void {
  if (account.role !== 'source' || isAccountBusy(account.id)) return
  sourceLocationAccount.value = { id: account.id, configVersion: account.configVersion }
  sourceLocationForm.value = {
    embyPathPrefix: account.embyPathPrefix || '',
    sourceRootId: account.sourceRootId || '',
  }
  sourceLocationDialogVisible.value = true
}

/** 关闭源目录弹窗时清空账号引用和未提交路径。 */
function closeSourceLocationDialog(): void {
  sourceLocationDialogVisible.value = false
  sourceLocationAccount.value = null
  sourceLocationForm.value = { embyPathPrefix: '', sourceRootId: '' }
}

/** 保存 source 账号的一对一运行路径配置并刷新安全摘要。 */
async function submitSourceLocation(): Promise<void> {
  if (!sourceLocationReady.value || !sourceLocationAccount.value || sourceLocationSubmitting.value) return
  const account = sourceLocationAccount.value
  sourceLocationSubmitting.value = true
  try {
    await updateP115AccountSourceLocation(account.id, {
      ...configGuard(account),
      embyPathPrefix: sourceLocationForm.value.embyPathPrefix.trim(),
      sourceRootId: sourceLocationForm.value.sourceRootId.trim(),
    })
    if (sourceLocationAccount.value === account) closeSourceLocationDialog()
    ElMessage.success('源目录配置已保存')
    await loadAccounts()
  } catch (error) {
    if (!isConflictError(error)) return
    if (sourceLocationAccount.value === account) closeSourceLocationDialog()
    await loadAccounts()
  } finally {
    sourceLocationSubmitting.value = false
  }
}

/** 打开共享 playback 配置弹窗，不向管理员暴露 Provider 内部目录 ID。 */
function openPlaybackConfigDialog(account: P115Account): void {
  if (account.role !== 'playback' || account.status !== 'active' || isAccountBusy(account.id)) return
  playbackConfigAccount.value = { id: account.id, configVersion: account.configVersion }
  playbackConfigForm.value = {
    targetParentPath: account.targetParentPath || '',
    maxConcurrentStreams: account.maxConcurrentStreams || 1,
  }
  playbackConfigDialogVisible.value = true
}

/** 关闭共享 playback 配置弹窗并丢弃未提交值。 */
function closePlaybackConfigDialog(): void {
  playbackConfigDialogVisible.value = false
  playbackConfigAccount.value = null
  playbackConfigForm.value = { targetParentPath: '', maxConcurrentStreams: 1 }
}

/** 目录解析和并发上限由后端以一个原子动作保存。 */
async function submitPlaybackConfig(): Promise<void> {
  if (!playbackConfigReady.value || !playbackConfigAccount.value || playbackConfigSubmitting.value) return
  const account = playbackConfigAccount.value
  const input = {
    ...configGuard(account),
    targetParentPath: playbackConfigForm.value.targetParentPath.trim(),
    maxConcurrentStreams: playbackConfigForm.value.maxConcurrentStreams,
  }
  playbackConfigSubmitting.value = true
  try {
    await withDirectoryCreation(true, account, input.targetParentPath, () =>
      updateP115AccountPlaybackConfig(account.id, input))
    if (playbackConfigAccount.value === account) closePlaybackConfigDialog()
    ElMessage.success('播放账号配置已保存')
    await loadAccounts()
  } catch (error) {
    if (!isConflictError(error)) return
    if (playbackConfigAccount.value === account) closePlaybackConfigDialog()
    await loadAccounts()
  } finally {
    playbackConfigSubmitting.value = false
  }
}

/** 打开容量上限弹窗，回填已保存的上限；未设置时留空。 */
function openCleanupCapacityDialog(account: P115Account): void {
  if (account.role !== 'playback' || isAccountBusy(account.id)) return
  cleanupCapacityAccount.value = account
  cleanupCapacityInput.value = cleanupCapacityInputValue(account.cleanupCapacityGb)
  cleanupCapacityError.value = ''
  cleanupCapacityDialogVisible.value = true
}

/** 关闭容量上限弹窗并丢弃未提交值与校验提示。 */
function closeCleanupCapacityDialog(): void {
  cleanupCapacityDialogVisible.value = false
  cleanupCapacityAccount.value = null
  cleanupCapacityInput.value = ''
  cleanupCapacityError.value = ''
}

/** 前端先拦截非法上限，合法时提交（留空提交 null 清除上限）并刷新摘要。 */
async function submitCleanupCapacity(): Promise<void> {
  if (!cleanupCapacityAccount.value || cleanupCapacitySubmitting.value) return
  const parsed = parseCleanupCapacityInput(cleanupCapacityInput.value)
  if (!parsed.ok) {
    cleanupCapacityError.value = parsed.message
    return
  }
  cleanupCapacityError.value = ''
  cleanupCapacitySubmitting.value = true
  try {
    await updateP115AccountCleanupCapacity(cleanupCapacityAccount.value.id, { cleanupCapacityGb: parsed.value })
    closeCleanupCapacityDialog()
    ElMessage.success('容量上限已保存')
    await loadAccounts()
  } catch {
    // request 拦截器已展示后端校验或角色错误，保留输入便于修正。
  } finally {
    cleanupCapacitySubmitting.value = false
  }
}

/** 更新绑定默认沿用当前账号设备扫码。 */
function openReplaceDialog(account: P115Account): void {
  if (isAccountBusy(account.id)) return
  bindingMode.value = 'qr'
  replaceAccount.value = account
  replacementCookie.value = ''
  replacementAppType.value = ''
  replaceDialogVisible.value = true
}

/** 关闭替换弹窗时销毁输入值，旧 Cookie 从不进入页面状态。 */
function closeReplaceDialog(): void {
  replaceDialogVisible.value = false
  replaceAccount.value = null
  replacementCookie.value = ''
  replacementAppType.value = ''
}

/** 按同一份候选凭证确认换号，成功后查询真实启用状态。 */
async function submitReplacement(): Promise<void> {
  if (bindingMode.value !== 'manual' || !replaceReady.value || !replaceAccount.value || replaceSubmitting.value) return

  replaceSubmitting.value = true
  try {
    const { id } = replaceAccount.value
    const cookie = replacementCookie.value.trim()
    const appType = resolvedReplacementAppType.value
    await withAccountChange(confirmation => replaceP115AccountCookie(id, { cookie, appType, confirmation }))
    closeReplaceDialog()
    ElMessage.success('115 账号绑定已更新')
    await loadAccounts()
  } catch {
    // request 拦截器已展示错误；保留本次新输入，便于管理员修正后重试。
  } finally {
    replaceSubmitting.value = false
  }
}

function roleLabel(role: P115AccountRole): string {
  return role === 'source' ? '源账号' : '播放账号'
}

/** 分段切换写回 ?tab=，未知值忽略。 */
async function setTab(tab: string): Promise<void> {
  if (!tabs.some(item => item.key === tab) || tab === activeTab.value) return
  await router.replace({ query: { ...route.query, tab } })
}

// 地址栏里的非法 tab 统一纠正为账号页，避免页面与路由不一致。
watch(
  () => route.query.tab,
  async (tab) => {
    if (tab === undefined || tab === 'accounts' || tab === 'transfers') return
    await router.replace({ query: { ...route.query, tab: 'accounts' } })
  },
  { immediate: true },
)

onMounted(() => {
  void loadAccounts()
})
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard
      title="115 账号"
      :description="activeTab === 'accounts' ? '扫码或手动绑定，凭证保存后不会回显。' : undefined"
    >
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">
          {{ accounts.length }} 个账号
        </span>
      </template>

      <template #actions>
        <div class="flex flex-wrap items-center justify-end gap-3">
          <EmberSegmentTabs
            :model-value="activeTab"
            :tabs="tabs"
            ariaLabel="115 账号分段切换"
            @change="setTab"
          />
          <button
            v-if="activeTab === 'accounts'"
            type="button"
            class="btn-ember inline-flex cursor-pointer items-center gap-2 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm"
            @click="openCreateDialog"
          >
            <el-icon><Plus /></el-icon>
            添加账号
          </button>
        </div>
      </template>
    </EmberPageHeaderCard>

    <P115TransferTasksPanel v-if="activeTab === 'transfers'" :accounts="accounts" />

    <section v-else v-loading="loading" class="min-h-40">
      <EmberEmptyStateCard
        v-if="loadFailed"
        title="115 账号加载失败"
        description="请确认登录状态和 API 服务后重试。"
        tone="danger"
        :icon="Key"
      >
        <template #actions>
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-red-200 bg-white px-4 py-2 text-sm font-medium text-red-600"
            @click="loadAccounts"
          >
            重新加载
          </button>
        </template>
      </EmberEmptyStateCard>

      <EmberEmptyStateCard
        v-else-if="!loading && accounts.length === 0"
        title="还没有 115 账号"
        description="添加源账号或公共播放账号。"
        :icon="Key"
      >
        <template #actions>
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2 text-sm font-medium text-gray-700"
            @click="openCreateDialog"
          >
            添加账号
          </button>
        </template>
      </EmberEmptyStateCard>

      <div v-else class="grid grid-cols-1 gap-5 xl:grid-cols-2">
        <article
          v-for="account in accounts"
          :key="account.id"
          class="overflow-hidden rounded-2xl border border-gray-100 bg-white shadow-sm"
        >
          <header class="flex flex-col gap-3 border-b border-gray-100 px-5 py-4 sm:flex-row sm:items-start sm:justify-between">
            <div class="min-w-0">
              <h2 class="text-lg font-semibold text-gray-900" :class="account.role === 'playback' ? 'break-all' : 'truncate'">
                {{ accountLabel(account) }}
              </h2>
              <p class="mt-1 break-all font-mono text-xs text-gray-400">{{ account.id }}</p>
            </div>

            <div class="flex flex-wrap items-center gap-2">
              <span class="rounded-full border border-gray-200 bg-gray-50 px-2.5 py-1 text-xs font-medium text-gray-600">
                {{ roleLabel(account.role) }}
              </span>
              <span
                class="rounded-full border px-2.5 py-1 text-xs font-medium"
                :class="statusMeta[account.status].className"
              >
                {{ statusMeta[account.status].label }}
              </span>
              <span
                class="rounded-full border px-2.5 py-1 text-xs font-medium"
                :class="account.enabled
                  ? 'border-emerald-100 bg-emerald-50 text-emerald-700'
                  : 'border-gray-200 bg-gray-50 text-gray-500'"
              >
                <template v-if="account.enabled">已启用</template>
                <template v-else-if="account.status === 'active' && account.enableRequested && !configured(account)">已绑定，待配置</template>
                <template v-else>已停用</template>
              </span>
            </div>
          </header>

          <dl class="grid grid-cols-1 gap-x-6 gap-y-4 px-5 py-5 text-sm sm:grid-cols-2">
            <div>
              <dt class="text-xs text-gray-400">115 UID</dt>
              <dd class="mt-1 break-all font-medium text-gray-700">{{ account.providerUserId || '未识别' }}</dd>
            </div>
            <div>
              <dt class="text-xs text-gray-400">最后验证</dt>
              <dd class="mt-1 font-medium text-gray-700">{{ formatDateTime(account.lastValidatedAt) }}</dd>
            </div>
            <div>
              <dt class="text-xs text-gray-400">客户端类型</dt>
              <dd class="mt-1 break-all font-medium text-gray-700">{{ account.appType }}</dd>
            </div>
            <div v-if="account.role === 'playback'">
              <dt class="text-xs text-gray-400">目标目录</dt>
              <dd class="mt-1 break-all font-medium text-gray-700">{{ account.targetParentPath || '未配置' }}
                <span v-if="account.targetParentPath && !account.targetParentId" class="text-amber-700">目录待重新验证</span>
              </dd>
            </div>
            <div v-if="account.role === 'playback'">
              <dt class="text-xs text-gray-400">最大播放路数</dt>
              <dd class="mt-1 font-medium tabular-nums text-gray-700">{{ account.maxConcurrentStreams ?? '未配置' }}</dd>
            </div>
            <div v-if="account.role === 'playback'" class="sm:col-span-2" data-test="bound-plan-groups">
              <dt class="text-xs text-gray-400">绑定分组</dt>
              <dd class="mt-1 break-words font-medium text-gray-700">{{ boundPlanGroupNames(account) || '未绑定' }}</dd>
            </div>
            <div v-if="account.role === 'playback'" class="sm:col-span-2" data-test="cleanup-capacity">
              <dt class="text-xs text-gray-400">转存容量</dt>
              <dd class="mt-1 font-medium tabular-nums text-gray-700">
                {{ formatCleanupCapacityUsage(account.transferUsageBytes, account.cleanupCapacityGb) }}
              </dd>
              <dd
                v-if="formatLastCleanup(account.lastCleanupAt, account.lastCleanupDeletedCount)"
                class="mt-1 text-xs text-gray-500"
              >
                {{ formatLastCleanup(account.lastCleanupAt, account.lastCleanupDeletedCount) }}
              </dd>
            </div>
            <div v-if="account.role === 'source'" class="sm:col-span-2">
              <dt class="text-xs text-gray-400">Emby 挂载目录</dt>
              <dd class="mt-1 break-all font-medium text-gray-700">{{ account.embyPathPrefix || '未配置' }}</dd>
            </div>
            <div v-if="account.role === 'source'">
              <dt class="text-xs text-gray-400">115 源目录 ID</dt>
              <dd class="mt-1 break-all font-medium text-gray-700">{{ account.sourceRootId || '请补齐源目录' }}</dd>
            </div>
            <div class="sm:col-span-2">
              <dt class="text-xs text-gray-400">User-Agent</dt>
              <dd class="mt-1 break-all font-medium text-gray-700">{{ account.userAgent }}</dd>
            </div>
          </dl>

          <div
            v-if="account.role === 'playback'"
            class="mx-5 mb-5 rounded-xl border border-gray-100 bg-gray-50/60 px-4 py-3"
          >
            <div v-if="account.usageAvailable" class="flex flex-wrap gap-x-5 gap-y-2 text-sm text-gray-600">
              <span>准备中 <strong class="tabular-nums text-gray-900">{{ account.reservedStreams ?? 0 }}</strong></span>
              <span>播放中 <strong class="tabular-nums text-gray-900">{{ account.activeStreams ?? 0 }}</strong></span>
              <span>总占用 <strong class="tabular-nums text-gray-900">{{ account.occupiedStreams ?? 0 }}</strong></span>
            </div>
            <span v-else class="text-sm font-medium text-amber-700">用量不可用</span>
          </div>

          <div
            v-if="account.lastErrorMessage"
            class="mx-5 mb-5 rounded-xl border border-red-100 bg-red-50 px-4 py-3 text-sm text-red-700"
          >
            <p class="font-medium">{{ account.lastErrorMessage }}</p>
            <p v-if="account.lastErrorCode" class="mt-1 font-mono text-xs text-red-500">
              {{ account.lastErrorCode }}
            </p>
          </div>

          <footer class="flex flex-wrap justify-end gap-2 border-t border-gray-100 bg-gray-50/50 px-5 py-4">
            <button
              v-if="account.role === 'source'"
              type="button"
              class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50"
              :disabled="isAccountBusy(account.id)"
              @click="openSourceLocationDialog(account)"
            >
              配置源目录
            </button>
            <button
              v-if="account.role === 'playback'"
              type="button"
              class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50"
              :disabled="isAccountBusy(account.id) || account.status !== 'active'"
              @click="openPlaybackConfigDialog(account)"
            >
              配置播放账号
            </button>
            <button
              v-if="account.role === 'playback'"
              type="button"
              class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50"
              :disabled="isAccountBusy(account.id)"
              @click="openCleanupCapacityDialog(account)"
            >
              容量上限
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50"
              :disabled="isAccountBusy(account.id)"
              @click="openReplaceDialog(account)"
            >
              更新绑定
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50"
              :disabled="isAccountBusy(account.id)"
              @click="handleValidate(account)"
            >
              {{ isActionLoading(account.id, 'validate') ? '验证中' : '验证' }}
            </button>
            <button v-if="!account.enabled && account.enableRequested" type="button"
              class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 disabled:opacity-50"
              :disabled="isAccountBusy(account.id)" @click="cancelRecovery(account)">
              取消自动恢复
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-xl px-3.5 py-2 text-sm font-semibold transition-colors disabled:cursor-not-allowed disabled:opacity-50"
              :class="account.enabled
                ? 'border border-gray-200 bg-white text-gray-700 hover:bg-gray-50'
                : 'btn-ember'"
              :disabled="isAccountBusy(account.id)
                || (!account.enabled && (account.status !== 'active' || !configured(account)))"
              @click="handleEnabled(account)"
            >
              {{ isActionLoading(account.id, 'enable') ? '处理中' : (account.enabled ? '停用' : '启用') }}
            </button>
          </footer>
        </article>
      </div>
    </section>

    <EmberFormDialog
      :model-value="createDialogVisible"
      title="添加 115 账号"
      width="680px"
      :show-close="!createSubmitting" :close-on-click-modal="false" :close-on-press-escape="!createSubmitting"
      @update:model-value="$event ? (createDialogVisible = true) : closeCreateDialog()"
    >
      <EmberSegmentTabs :model-value="bindingMode" :tabs="bindingTabs" stretch ariaLabel="绑定方式"
        class="mb-5" @change="switchBindingMode" />
      <div class="grid grid-cols-1 gap-5 sm:grid-cols-2">
        <label class="space-y-2 text-sm font-medium text-gray-700">
          <span>账号角色</span>
          <el-select v-model="createForm.role" class="w-full form-select">
            <el-option label="源账号" value="source" />
            <el-option label="播放账号" value="playback" />
          </el-select>
        </label>

        <label class="space-y-2 text-sm font-medium text-gray-700">
          <span>账号别名</span>
          <el-input
            v-model="createForm.alias"
            :placeholder="createForm.role === 'source' ? '例如：源账号' : '例如：播放小号'"
            maxlength="100"
            class="input-ember"
          />
        </label>

        <template v-if="createForm.role === 'source'">
          <label class="space-y-2 text-sm font-medium text-gray-700">
            <span>115 源目录 ID</span>
            <el-input
              v-model="createForm.sourceRootId"
              placeholder="例如：0"
              maxlength="64"
              class="input-ember"
            />
          </label>

          <label class="space-y-2 text-sm font-medium text-gray-700 sm:col-span-2">
            <span>Emby 挂载目录</span>
            <el-input
              v-model="createForm.embyPathPrefix"
              placeholder="例如：/mnt/cloudNAS/115lifetime"
              maxlength="4096"
              class="input-ember"
            />
          </label>
        </template>

        <label class="space-y-2 text-sm font-medium text-gray-700 sm:col-span-2">
          <span>User-Agent</span>
          <el-input
            v-model="createForm.userAgent"
            placeholder="请输入固定的 User-Agent"
            maxlength="512"
            class="input-ember"
          />
        </label>

        <div v-if="createDialogVisible && bindingMode === 'qr'" class="sm:col-span-2">
          <P115QRBinding admin :input="createInput" :disabled="!baseReady" @completed="completeScan" />
        </div>
        <template v-else-if="bindingMode === 'manual'">
          <label class="space-y-2 text-sm font-medium text-gray-700 sm:col-span-2">
            <span>Cookie</span>
            <el-input
              v-model="createForm.cookie"
              type="password"
              placeholder="粘贴完整 Cookie"
              autocomplete="off"
              class="input-ember"
            />
          </label>

          <label class="space-y-2 text-sm font-medium text-gray-700 sm:col-span-2">
            <span>客户端类型</span>
            <el-input
              v-if="detectedCreateAppType"
              data-test="create-app-type"
              :model-value="detectedCreateAppType"
              readonly
              class="input-ember"
            />
            <el-input
              v-else
              v-model="createForm.appType"
              data-test="create-app-type"
              :placeholder="createForm.cookie.trim() ? '请输入客户端类型' : '等待 Cookie 识别'"
              :readonly="!createForm.cookie.trim()"
              maxlength="32"
              class="input-ember"
            />
          </label>
        </template>
      </div>

      <template v-if="bindingMode === 'manual'" #footer>
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700"
            :disabled="createSubmitting" @click="closeCreateDialog"
          >
            取消
          </button>
          <button
            type="button"
            class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="!createReady || createSubmitting"
            @click="submitCreate"
          >
            {{ createSubmitting ? '保存中' : '保存账号' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      :model-value="playbackConfigDialogVisible"
      title="配置播放账号"
      width="520px"
      @update:model-value="$event ? (playbackConfigDialogVisible = true) : closePlaybackConfigDialog()"
    >
      <div class="space-y-4">
        <label class="block space-y-2 text-sm font-medium text-gray-700">
          <span>目标目录路径</span>
          <el-input
            v-model="playbackConfigForm.targetParentPath"
            placeholder="例如：/Ember/Playback"
            maxlength="4096"
            class="input-ember"
          />
        </label>
        <label class="block space-y-2 text-sm font-medium text-gray-700">
          <span>最大播放路数</span>
          <el-input-number
            v-model="playbackConfigForm.maxConcurrentStreams"
            :min="1"
            :max="2147483647"
            :step="1"
            :precision="0"
            class="w-full !w-full form-number"
          />
        </label>
      </div>

      <template #footer>
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700"
            @click="closePlaybackConfigDialog"
          >
            取消
          </button>
          <button
            type="button"
            class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="!playbackConfigReady || playbackConfigSubmitting"
            @click="submitPlaybackConfig"
          >
            {{ playbackConfigSubmitting ? '保存中' : '保存播放配置' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      :model-value="cleanupCapacityDialogVisible"
      title="容量上限"
      width="520px"
      @update:model-value="$event ? (cleanupCapacityDialogVisible = true) : closeCleanupCapacityDialog()"
    >
      <div class="space-y-2">
        <label class="block space-y-2 text-sm font-medium text-gray-700">
          <span>容量上限（GB）</span>
          <el-input
            v-model="cleanupCapacityInput"
            placeholder="例如：500"
            inputmode="numeric"
            maxlength="7"
            class="input-ember"
            @input="cleanupCapacityError = ''"
          />
        </label>
        <p v-if="cleanupCapacityError" class="text-sm text-red-600" data-test="cleanup-capacity-error">
          {{ cleanupCapacityError }}
        </p>
        <p class="text-xs text-gray-500">超出后每日 04:00 自动删除最久未访问的 Ember 转存文件，留空不清理。</p>
      </div>

      <template #footer>
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700"
            @click="closeCleanupCapacityDialog"
          >
            取消
          </button>
          <button
            type="button"
            class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="cleanupCapacitySubmitting"
            @click="submitCleanupCapacity"
          >
            {{ cleanupCapacitySubmitting ? '保存中' : '保存容量上限' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      :model-value="sourceLocationDialogVisible"
      title="配置源目录"
      width="520px"
      @update:model-value="$event ? (sourceLocationDialogVisible = true) : closeSourceLocationDialog()"
    >
      <div class="space-y-4">
        <label class="block space-y-2 text-sm font-medium text-gray-700">
          <span>Emby 挂载目录</span>
          <el-input
            v-model="sourceLocationForm.embyPathPrefix"
            placeholder="例如：/mnt/cloudNAS/115lifetime"
            maxlength="4096"
            class="input-ember"
          />
        </label>
        <label class="block space-y-2 text-sm font-medium text-gray-700">
          <span>115 源目录 ID</span>
          <el-input
            v-model="sourceLocationForm.sourceRootId"
            placeholder="例如：0"
            maxlength="64"
            class="input-ember"
          />
        </label>
      </div>

      <template #footer>
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700"
            @click="closeSourceLocationDialog"
          >
            取消
          </button>
          <button
            type="button"
            class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="!sourceLocationReady || sourceLocationSubmitting"
            @click="submitSourceLocation"
          >
            {{ sourceLocationSubmitting ? '保存中' : '保存源目录' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      :model-value="replaceDialogVisible"
      title="更新绑定"
      width="520px"
      :show-close="!replaceSubmitting" :close-on-click-modal="false" :close-on-press-escape="!replaceSubmitting"
      @update:model-value="$event ? (replaceDialogVisible = true) : closeReplaceDialog()"
    >
      <EmberSegmentTabs :model-value="bindingMode" :tabs="bindingTabs" stretch ariaLabel="绑定方式"
        class="mb-5" @change="switchBindingMode" />
      <div class="space-y-4">
        <p v-if="replaceAccount" class="break-all text-sm text-gray-600">
          {{ roleLabel(replaceAccount.role) }} · {{ accountLabel(replaceAccount) }}
        </p>
        <P115QRBinding v-if="replaceDialogVisible && bindingMode === 'qr' && replaceAccount" admin
          :input="replacementInput" :device="replaceAccount.appType" :disabled="replaceSubmitting" @completed="completeScan" />
        <template v-else-if="bindingMode === 'manual'">
          <label class="block space-y-2 text-sm font-medium text-gray-700">
            <span>新 Cookie</span>
            <el-input
              v-model="replacementCookie"
              type="password"
              placeholder="粘贴新的完整 Cookie"
              autocomplete="off"
              class="input-ember"
            />
          </label>
          <label class="block space-y-2 text-sm font-medium text-gray-700">
            <span>客户端类型</span>
            <el-input
              v-if="detectedReplacementAppType"
              data-test="replace-app-type"
              :model-value="detectedReplacementAppType"
              readonly
              class="input-ember"
            />
            <el-input
              v-else
              v-model="replacementAppType"
              data-test="replace-app-type"
              :placeholder="replacementCookie.trim() ? '请输入客户端类型' : '等待 Cookie 识别'"
              :readonly="!replacementCookie.trim()"
              maxlength="32"
              class="input-ember"
            />
          </label>
        </template>
      </div>

      <template v-if="bindingMode === 'manual'" #footer>
        <div class="flex justify-end gap-2">
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700"
            :disabled="replaceSubmitting" @click="closeReplaceDialog"
          >
            取消
          </button>
          <button
            type="button"
            class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
            :disabled="!replaceReady || replaceSubmitting"
            @click="submitReplacement"
          >
            {{ replaceSubmitting ? '替换中' : '确认替换' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>
