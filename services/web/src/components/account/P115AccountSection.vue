<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Check, Key, Loading, Setting } from '@element-plus/icons-vue'

import {
  createPersonalP115Account,
  getPersonalP115Account,
  getPersonalP115Usage,
  replacePersonalP115Cookie,
  revokePersonalP115Account,
  setPersonalP115Enabled,
  updatePersonalP115CleanupCapacity,
  updatePersonalP115Concurrency,
  updatePersonalP115Directory,
  validatePersonalP115Account,
} from '@/api/console'
import { useAuthStore } from '@/store/auth'
import { getSeat, getSeatHost } from '@/api/p115Seats'
import { withAccountChange, withDirectoryCreation } from '@/utils/p115Binding'
import P115QRBinding from '@/components/account/P115QRBinding.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import P115SeatPanel from './P115SeatPanel.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import type { P115AccountStatus, PersonalP115Account, PersonalP115Usage, P115SeatHost, P115Seat } from '@/types/api'
import {
  cleanupCapacityInputValue,
  formatCleanupCapacityUsage,
  formatLastCleanup,
  parseCleanupCapacityInput,
} from '@/utils/p115'

type AccountAction = 'create' | 'replace' | 'validate' | 'directory' | 'concurrency' | 'capacity' | 'enabled' | 'revoke'

const props = withDefaults(defineProps<{
  embedded?: boolean
}>(), {
  embedded: false
})

const auth = useAuthStore()
let disposed = false
onBeforeUnmount(() => { disposed = true })
const seatsFailed = ref(false)
const host = ref<P115SeatHost | null>(null)
const seat = ref<P115Seat | null>(null)
const passenger = computed(() => seat.value?.isPassenger === true)
const account = ref<PersonalP115Account | null>(null)
const usage = ref<PersonalP115Usage | PersonalP115Account | null>(null)
const loading = ref(false)
const loadFailed = ref(false)
const activeAction = ref<AccountAction | null>(null)
const bindingTabs = [{ key: 'qr', label: '扫码绑定' }, { key: 'manual', label: '手动绑定' }]
const bindingMode = ref('qr')
const manualCookie = ref('')
const bindingInput = computed(() => account.value ? { accountId: account.value.id } : {})
const showReplacement = ref(false)
const targetParentPath = ref('')
const maxConcurrentStreams = ref(1)
const cleanupCapacityInput = ref('')
const cleanupCapacityError = ref('')

const statusPresentation: Record<P115AccountStatus, { label: string; className: string }> = {
  pending: { label: '待验证', className: 'border-amber-100 bg-amber-50 text-amber-700' },
  active: { label: '有效', className: 'border-emerald-100 bg-emerald-50 text-emerald-700' },
  expired: { label: '已失效', className: 'border-red-100 bg-red-50 text-red-700' },
  error: { label: '验证异常', className: 'border-red-100 bg-red-50 text-red-700' },
  cooling_down: { label: '冷却中', className: 'border-sky-100 bg-sky-50 text-sky-700' },
  revoked: { label: '已撤销', className: 'border-gray-200 bg-gray-50 text-gray-600' },
}

const showUsage = computed(() => passenger.value || Boolean(account.value) || usage.value?.p115PlaybackMode === 'system')
const isBusy = computed(() => loading.value || seatsFailed.value || activeAction.value !== null)
const isValidated = computed(() => account.value?.status === 'active')
const isConfigured = computed(() => Boolean(
  account.value?.targetParentPath?.trim()
  && account.value.directoryVerified !== false
  && account.value.maxConcurrentStreams
  && account.value.maxConcurrentStreams > 0,
))
const concurrencyUpperBound = 100
const invalidReduction = computed(() => Boolean(host.value?.sharingEnabled
  && maxConcurrentStreams.value < host.value.maxConcurrentStreams && maxConcurrentStreams.value <= host.value.passengerCount))
const canEnable = computed(() => isValidated.value && isConfigured.value)
const awaitingEnable = computed(() => !account.value?.enabled && account.value?.enableRequested === true)
const activationLabel = computed(() => {
  if (account.value?.enabled) return '已启用'
  if (!awaitingEnable.value) return '已停用'
  return isValidated.value && !isConfigured.value ? '待配置' : '待恢复'
})
const recheckingDirectory = computed(() => account.value?.directoryVerified === false
  && account.value.targetParentPath === targetParentPath.value.trim())
const clientLabel = computed(() => {
  const appType = account.value?.appType?.trim()
  return !appType || appType === 'unknown' ? '未识别' : appType
})
const lastCleanupLabel = computed(() => formatLastCleanup(account.value?.lastCleanupAt, account.value?.lastCleanupDeletedCount))
const playbackModeLabel = computed(() => {
  const mode = account.value?.p115PlaybackMode ?? usage.value?.p115PlaybackMode
  if (!mode) return '—'
  return mode === 'system' ? '管理员账号' : '个人账号'
})

async function loadSeats() {
  try {
    const [currentHost, currentSeat] = await Promise.all([getSeatHost(), getSeat()])
    seatsFailed.value = false
    host.value = currentHost
    seat.value = currentSeat
    if (currentSeat.isPassenger) resetBinding()
  } catch {
    seatsFailed.value = true
  }
}

function isHTTPStatus(error: unknown, status: number): boolean {
  return typeof error === 'object'
    && error !== null
    && 'response' in error
    && (error as { response?: { status?: number } }).response?.status === status
}

/** 用完整查询摘要重置页面表单，避免把局部写响应误当成套餐事实。 */
function applyAccount(next: PersonalP115Account | null): void {
  account.value = next
  targetParentPath.value = next?.targetParentPath ?? ''
  maxConcurrentStreams.value = next?.maxConcurrentStreams ?? 1
  cleanupCapacityInput.value = cleanupCapacityInputValue(next?.cleanupCapacityGb)
  cleanupCapacityError.value = ''
}

/** 复用账号摘要的可用统计；未绑定、摘要失败或用量不可用时独立查询本人用量。 */
async function loadAccount(): Promise<void> {
  if (loading.value || disposed) return
  loading.value = true
  const seatsLoaded = loadSeats()
  loadFailed.value = false
  usage.value = null
  try {
    const next = await getPersonalP115Account()
    applyAccount(next)
    if (next.usageAvailable) usage.value = next
  } catch (error) {
    if (isHTTPStatus(error, 404)) {
      applyAccount(null)
    } else {
      loadFailed.value = true
    }
  } finally {
    await seatsLoaded
    if (!usage.value) usage.value = await getPersonalP115Usage().catch(() => null)
    loading.value = false
  }
}

/** 关闭或完成绑定后销毁手动输入，下次默认扫码。 */
function resetBinding(): void {
  manualCookie.value = ''
  bindingMode.value = 'qr'
  showReplacement.value = false
}

/** 切换页签时清空凭证，避免重新进入时回显。 */
function switchBinding(mode: string): void {
  if (isBusy.value) return
  manualCookie.value = ''
  bindingMode.value = mode
}

/** 绑定结果以本次重读的完整账号和车队信息为准。 */
async function handleBound(): Promise<void> {
  if (disposed) return
  resetBinding()
  ElMessage.success('115 账号绑定成功')
  await loadAccount()
}

/** 同号更新直接提交，异号重新提交时只使用本次确认的原始输入。 */
async function handleManualBinding(): Promise<void> {
  const cookie = manualCookie.value.trim()
  if (!cookie || isBusy.value || passenger.value) return
  activeAction.value = account.value ? 'replace' : 'create'
  try {
    if (account.value) {
      await withAccountChange(confirmation => replacePersonalP115Cookie(cookie, confirmation))
    } else {
      await createPersonalP115Account(cookie)
    }
    await handleBound()
  } catch {
    // 用户取消换号或验证失败时保持原绑定。
  } finally {
    activeAction.value = null
  }
}

/** 验证失败也可能持久化账号状态，因此无论结果如何都重新查询。 */
async function handleValidate(): Promise<void> {
  if (!account.value || isBusy.value) return
  activeAction.value = 'validate'
  try {
    const result = await validatePersonalP115Account()
    if (result.valid) {
      ElMessage.success('Cookie 验证通过')
    } else {
      ElMessage.warning('Cookie 已失效，请替换后重试')
    }
  } catch {
    // Provider 错误状态可能已落库，统一在 finally 中重读。
  } finally {
    await loadAccount()
    activeAction.value = null
  }
}

/** 先核实目录，仅在明确缺失并经用户确认后创建。 */
async function handleDirectory(): Promise<void> {
  const path = targetParentPath.value.trim()
  if (!account.value || !path || !isValidated.value || isBusy.value) return
  // 创建确认期间可能发生换绑，两次保存都要以提交时的同一账号版本为准。
  const { id: accountId, configVersion } = account.value
  const snapshot = configVersion === undefined ? undefined : { accountId, configVersion }
  activeAction.value = 'directory'
  try {
    await withDirectoryCreation(false, account.value, path, () => snapshot
      ? updatePersonalP115Directory(path, snapshot)
      : updatePersonalP115Directory(path))
    ElMessage.success('目标目录已保存')
    await loadAccount()
  } catch (error) {
    if (isHTTPStatus(error, 409)) await loadAccount()
  } finally {
    activeAction.value = null
  }
}

/** 保存配置值；页面展示的 effective 值不会反向覆盖该输入。 */
async function handleConcurrency(): Promise<void> {
  const value = maxConcurrentStreams.value
  if (!Number.isInteger(value) || value < 1 || value > concurrencyUpperBound || invalidReduction.value || !isValidated.value || isBusy.value) return
  activeAction.value = 'concurrency'
  try {
    await updatePersonalP115Concurrency(value)
    ElMessage.success('最大播放路数已保存')
    await loadAccount()
  } catch (error) {
    if (isHTTPStatus(error, 409)) await loadAccount()
  } finally {
    activeAction.value = null
  }
}

/** 前端先拦截非法上限，合法时提交（留空提交 null 清除上限）并重读摘要。 */
async function handleCleanupCapacity(): Promise<void> {
  if (!account.value || isBusy.value) return
  const parsed = parseCleanupCapacityInput(cleanupCapacityInput.value)
  if (!parsed.ok) {
    cleanupCapacityError.value = parsed.message
    return
  }
  if (parsed.value === null && host.value?.sharingEnabled && account.value.cleanupCapacityGb) {
    cleanupCapacityError.value = '共享期间不能清空容量上限'
    return
  }
  cleanupCapacityError.value = ''
  activeAction.value = 'capacity'
  try {
    await updatePersonalP115CleanupCapacity(parsed.value)
    ElMessage.success('容量上限已保存')
    await loadAccount()
  } catch (error) {
    if (isHTTPStatus(error, 409)) await loadAccount()
  } finally {
    activeAction.value = null
  }
}

/** 启用时依赖后端再次原子校验完整账号和当前套餐。 */
async function handleEnabled(enabled: boolean): Promise<void> {
  if (!account.value || isBusy.value) return
  if (enabled && !canEnable.value) return
  activeAction.value = 'enabled'
  try {
    await setPersonalP115Enabled(enabled)
    ElMessage.success(enabled ? '115 账号已启用' : '115 账号已停用')
    await loadAccount()
  } catch (error) {
    if (isHTTPStatus(error, 409)) await loadAccount()
  } finally {
    activeAction.value = null
  }
}

/** 解绑是不可逆凭证擦除，确认后由后端保留无凭证 tombstone。 */
async function handleRevoke(): Promise<void> {
  if (!account.value || isBusy.value) return
  const token = auth.token
  const userId = auth.currentUserId
  const accountId = account.value.id
  try {
    await ElMessageBox.confirm(
      host.value?.sharingEnabled ? '解绑将擦除凭证并暂停共享，已有车队成员会保留。确定继续吗？' : '解绑后 Cookie 和账号配置会被永久擦除，确定继续吗？',
      '解绑 115 账号',
      { confirmButtonText: '解绑', cancelButtonText: '取消', type: 'warning', confirmButtonClass: 'el-button--danger' },
    )
  } catch {
    return
  }

  if (disposed || token !== auth.token || userId !== auth.currentUserId || accountId !== account.value?.id || isBusy.value) return
  activeAction.value = 'revoke'
  try {
    await revokePersonalP115Account()
    resetBinding()
    ElMessage.success('115 账号已解绑')
    await loadAccount()
  } catch {
    // request 拦截器已展示解绑失败原因，当前账号保持不变。
  } finally {
    activeAction.value = null
  }
}

onMounted(() => {
  void loadAccount()
})
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard
      v-if="!props.embedded"
      title="115 网盘"
    >
      <template v-if="account" #titleSuffix>
        <span
          class="rounded-full border px-2.5 py-1 text-xs font-medium"
          :class="statusPresentation[account.status].className"
        >
          {{ statusPresentation[account.status].label }}
        </span>
      </template>
    </EmberPageHeaderCard>

    <P115SeatPanel v-if="host && seat" :host="host" :seat="seat" :failed="seatsFailed" :default-source="playbackModeLabel" :disabled="isBusy" @refresh="loadAccount" />
    <div v-if="seatsFailed" class="flex items-center justify-between rounded-xl bg-amber-50 p-4 text-sm text-amber-700">
      车队信息暂不可用
      <button type="button" class="cursor-pointer text-ember" @click="loadAccount">重试</button>
    </div>

    <section v-if="!seatsFailed" v-loading="loading" class="min-h-40">
      <EmberEmptyStateCard
        v-if="loadFailed"
        title="115 账号加载失败"
        description="请稍后重试。"
        tone="danger"
        :icon="Key"
      >
        <template #actions>
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-red-200 bg-white px-4 py-2.5 text-sm font-medium text-red-600"
            @click="loadAccount"
          >
            重新加载
          </button>
        </template>
      </EmberEmptyStateCard>

      <div v-else-if="account || !loading" class="space-y-6">
        <div v-if="account && !passenger" class="grid grid-cols-1 gap-3 md:grid-cols-4">
          <div
            v-for="step in [
              { label: '绑定账号', done: true },
              { label: '验证 Cookie', done: isValidated },
              { label: '配置账号', done: isConfigured },
              { label: '启用账号', done: account.enabled },
            ]"
            :key="step.label"
            class="flex items-center gap-3 rounded-2xl border bg-white px-4 py-3 shadow-sm"
            :class="step.done ? 'border-emerald-100' : 'border-gray-100'"
          >
            <span
              class="flex h-8 w-8 shrink-0 items-center justify-center rounded-full"
              :class="step.done ? 'bg-emerald-50 text-emerald-600' : 'bg-gray-100 text-gray-400'"
            >
              <el-icon><Check v-if="step.done" /><Loading v-else /></el-icon>
            </span>
            <span class="text-sm font-medium" :class="step.done ? 'text-gray-900' : 'text-gray-500'">{{ step.label }}</span>
          </div>
        </div>

        <div class="grid grid-cols-1 gap-5" :class="{ 'xl:grid-cols-[minmax(0,1.3fr)_minmax(18rem,0.7fr)]': showUsage && !passenger }">
          <article v-if="!passenger" class="rounded-2xl border border-gray-100 bg-white p-6 shadow-sm">
            <h2 v-if="!account" class="text-lg font-semibold text-gray-900">绑定个人账号</h2>
            <div v-else class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
              <div>
                <h2 class="text-lg font-semibold text-gray-900">个人账号状态</h2>
                <p class="mt-1 text-sm text-gray-500">套餐默认来源 · {{ playbackModeLabel }}<span v-if="host?.sharingEnabled">　当前来源 · 个人账号</span></p>
              </div>
              <div class="flex flex-wrap items-center gap-2">
                <span
                  v-if="props.embedded"
                  class="w-fit rounded-full border px-2.5 py-1 text-xs font-medium"
                  :class="statusPresentation[account.status].className"
                >
                  {{ statusPresentation[account.status].label }}
                </span>
                <span
                  class="w-fit rounded-full border px-2.5 py-1 text-xs font-medium"
                  :class="account.enabled
                    ? 'border-emerald-100 bg-emerald-50 text-emerald-700'
                    : 'border-gray-200 bg-gray-50 text-gray-600'"
                >
                  {{ activationLabel }}
                </span>
              </div>
            </div>

            <dl v-if="account" class="mt-5 grid grid-cols-1 gap-4 text-sm sm:grid-cols-2">
              <div>
                <dt class="text-xs text-gray-500">115 UID</dt>
                <dd class="mt-1 font-medium text-gray-900">{{ account.providerUserId || '待验证' }}</dd>
              </div>
              <div>
                <dt class="text-xs text-gray-500">客户端</dt>
                <dd class="mt-1 font-medium text-gray-900">{{ clientLabel }}</dd>
              </div>
              <div>
                <dt class="text-xs text-gray-500">目标目录</dt>
                <dd class="mt-1 break-all font-medium text-gray-900">{{ account.targetParentPath || '未配置' }}</dd>
              </div>
              <div>
                <dt class="text-xs text-gray-500">播放路数</dt>
                <dd class="mt-1 font-medium tabular-nums text-gray-900">
                  <template v-if="account.maxConcurrentStreams">
                    配置 {{ account.maxConcurrentStreams }} 路
                    <span v-if="account.effectiveMaxConcurrentStreams !== undefined" class="text-gray-500">
                      · 当前有效 {{ account.effectiveMaxConcurrentStreams }} 路
                    </span>
                  </template>
                  <template v-else>未配置</template>
                </dd>
              </div>
              <div class="sm:col-span-2" data-test="cleanup-capacity">
                <dt class="text-xs text-gray-500">转存容量</dt>
                <dd class="mt-1 font-medium tabular-nums text-gray-900">
                  {{ formatCleanupCapacityUsage(account.transferUsageBytes, account.cleanupCapacityGb) }}
                </dd>
                <dd v-if="lastCleanupLabel" class="mt-1 text-xs text-gray-500">{{ lastCleanupLabel }}</dd>
              </div>
            </dl>

            <div v-if="account" class="mt-6 flex flex-wrap gap-2 border-t border-gray-100 pt-5">
              <button
                type="button"
                class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
                :disabled="isBusy || account.status === 'revoked'"
                @click="handleValidate"
              >
                {{ activeAction === 'validate' ? '验证中' : '验证 Cookie' }}
              </button>
              <button
                type="button"
                class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 disabled:cursor-not-allowed disabled:opacity-50"
                :disabled="isBusy"
                @click="showReplacement ? resetBinding() : (showReplacement = true)"
              >
                {{ showReplacement ? '收起' : '更新凭证' }}
              </button>
              <button
                type="button"
                class="cursor-pointer rounded-xl border border-red-200 bg-red-50 px-4 py-2.5 text-sm font-medium text-red-600 disabled:cursor-not-allowed disabled:opacity-50"
                :disabled="isBusy"
                @click="handleRevoke"
              >
                {{ activeAction === 'revoke' ? '解绑中' : '解绑账号' }}
              </button>
            </div>

            <div v-if="!account || showReplacement" class="mt-4 max-w-2xl space-y-4">
              <EmberSegmentTabs :tabs="bindingTabs" :model-value="bindingMode" ariaLabel="115 绑定方式" @update:model-value="switchBinding" />
              <P115QRBinding v-if="bindingMode === 'qr'" :input="bindingInput" :device="account?.appType" :disabled="isBusy" @completed="handleBound" />
              <div v-else class="space-y-3">
                <label class="block space-y-2 text-sm font-medium text-gray-700">
                  <span>{{ account ? '新 Cookie' : 'Cookie' }}</span>
                  <el-input
                    v-model="manualCookie"
                    type="password"
                    show-password
                    autocomplete="off"
                    :disabled="isBusy"
                    :placeholder="account ? '粘贴新的完整 Cookie' : '粘贴完整 Cookie'"
                    class="input-ember"
                  />
                </label>
                <p class="text-sm text-gray-500">Cookie 只在提交时写入，保存后不会回显。</p>
                <button
                  type="button"
                  @click="handleManualBinding"
                  class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
                  :disabled="!manualCookie.trim() || isBusy"
                >
                  {{ isBusy ? '验证中' : account ? '确认替换' : '绑定账号' }}
                </button>
              </div>
            </div>
            <div v-if="!account && usage?.p115PlaybackMode === 'system' && !host?.sharingEnabled" class="mt-6 border-t border-gray-100 pt-5 text-sm text-gray-600">
              套餐默认使用管理员账号<template v-if="host?.hostEnabled">，开启共享后使用个人账号</template>。
            </div>
          </article>

          <aside v-if="showUsage" :class="passenger ? 'grid gap-5 md:grid-cols-2' : 'space-y-5'">
            <div class="rounded-2xl border border-gray-100 bg-white p-5 shadow-sm">
              <div class="flex items-center gap-2 text-sm font-semibold text-gray-900">
                <el-icon class="text-ember"><Setting /></el-icon>
                {{ account && !passenger ? '个人账号播放用量' : '本人播放用量' }}
              </div>
              <div v-if="account?.usageAvailable && !passenger" class="mt-4 grid grid-cols-3 gap-3 text-center">
                <div><div class="text-xl font-semibold tabular-nums text-gray-900">{{ account.reservedStreams ?? '—' }}</div><div class="mt-1 text-xs text-gray-500">准备中</div></div>
                <div><div class="text-xl font-semibold tabular-nums text-gray-900">{{ account.activeStreams ?? '—' }}</div><div class="mt-1 text-xs text-gray-500">播放中</div></div>
                <div><div class="text-xl font-semibold tabular-nums text-gray-900">{{ account.occupiedStreams ?? '—' }}</div><div class="mt-1 text-xs text-gray-500">总占用</div></div>
              </div>
              <p v-else-if="(account && !passenger) || !usage?.usageAvailable" class="mt-4 text-sm font-medium text-amber-700">用量不可用</p>
              <div v-if="usage?.usageAvailable" class="mt-4" :class="{ 'border-t border-gray-100 pt-4': account && !passenger }">
                <div class="grid grid-cols-3 gap-3 text-center">
                  <div><div class="text-lg font-semibold tabular-nums text-gray-900">{{ usage.userReservedStreams ?? '—' }}</div><div class="mt-1 text-xs text-gray-500">本人准备中</div></div>
                  <div><div class="text-lg font-semibold tabular-nums text-gray-900">{{ usage.userActiveStreams ?? '—' }}</div><div class="mt-1 text-xs text-gray-500">本人播放中</div></div>
                  <div><div class="text-lg font-semibold tabular-nums text-gray-900">{{ usage.userOccupiedStreams ?? '—' }}</div><div class="mt-1 text-xs text-gray-500">本人总占用</div></div>
                </div>
              </div>
            </div>

            <div class="rounded-2xl border border-gray-100 bg-white p-5 shadow-sm">
              <h2 class="text-sm font-semibold text-gray-900">套餐限制</h2>
              <dl class="mt-4 space-y-3 text-sm">
                <div v-if="account" class="flex items-center justify-between gap-4"><dt class="text-gray-500">同时播放</dt><dd class="font-medium tabular-nums text-gray-900">{{ account.simultaneousStreamLimit === 0 ? '无有限上限' : `${account.simultaneousStreamLimit ?? '-'} 路` }}</dd></div>
                <div class="flex items-center justify-between gap-4"><dt class="text-gray-500">滚动小时转存</dt><dd class="font-medium tabular-nums text-gray-900">{{ usage?.usageAvailable ? `${usage.transferHourlyUsed ?? '—'} / ${usage.transferHourlyLimit}` : '-' }}</dd></div>
                <div class="flex items-center justify-between gap-4"><dt class="text-gray-500">每日转存</dt><dd class="font-medium tabular-nums text-gray-900">{{ usage?.usageAvailable ? `${usage.transferDailyUsed ?? '—'} / ${usage.transferDailyLimit}` : '-' }}</dd></div>
                <div v-if="usage?.usageAvailable && (usage.transferPending ?? 0) > 0" class="flex items-center justify-between gap-4"><dt class="text-gray-500">转存处理中</dt><dd class="font-medium tabular-nums text-gray-900">{{ usage.transferPending }}</dd></div>
              </dl>
            </div>
          </aside>
        </div>

        <article v-if="account && !passenger" class="rounded-2xl border border-gray-100 bg-white p-6 shadow-sm">
          <h2 class="text-lg font-semibold text-gray-900">账号配置</h2>
          <div v-if="isValidated" class="mt-5 grid grid-cols-1 gap-6 lg:grid-cols-2">
            <div>
              <label class="block space-y-2 text-sm font-medium text-gray-700">
                <span>目标目录路径</span>
                <el-input
                  v-model="targetParentPath"
                  placeholder="例如：/Ember/Playback"
                  maxlength="4096"
                  class="input-ember"
                />
              </label>
              <button
                type="button"
                class="btn-ember mt-3 cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
                :disabled="!targetParentPath.trim() || isBusy"
                @click="handleDirectory"
              >
                {{ activeAction === 'directory' ? '保存中' : recheckingDirectory ? '重新核实目录' : '保存目录' }}
              </button>
              <p v-if="account.targetParentPath && account.directoryVerified === false" class="mt-2 text-sm text-amber-700">目标目录待核实</p>
            </div>

            <div>
              <label class="block space-y-2 text-sm font-medium text-gray-700">
                <span>账号最大播放路数</span>
                <el-input-number
                  v-model="maxConcurrentStreams"
                  :min="1"
                  :max="concurrencyUpperBound"
                  :step="1"
                  :precision="0"
                  class="w-full !w-full form-number"
                />
              </label>
              <button
                type="button"
                class="btn-ember mt-3 cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
                :disabled="maxConcurrentStreams < 1 || maxConcurrentStreams > concurrencyUpperBound || invalidReduction || isBusy"
                @click="handleConcurrency"
              >
                {{ activeAction === 'concurrency' ? '保存中' : '保存播放路数' }}
              </button>
              <p v-if="invalidReduction && host" class="mt-2 text-sm text-red-600">当前车队至少需要 {{ host.passengerCount + 1 }} 路，请先移除部分乘客。</p>
            </div>

            <div>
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
              <p v-if="cleanupCapacityError" class="mt-2 text-sm text-red-600" data-test="cleanup-capacity-error">
                {{ cleanupCapacityError }}
              </p>
              <p class="mt-2 text-xs text-gray-500">超出后每日 04:00 自动删除最久未访问的 Ember 转存文件，{{ host?.sharingEnabled ? '共享期间需保留上限。' : '留空不清理。' }}</p>
              <button
                type="button"
                class="btn-ember mt-3 cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
                :disabled="isBusy"
                @click="handleCleanupCapacity"
              >
                {{ activeAction === 'capacity' ? '保存中' : '保存容量上限' }}
              </button>
            </div>
          </div>
          <p v-else class="mt-4 text-sm text-gray-500">请先验证 Cookie。</p>

          <div class="mt-6 flex flex-wrap gap-2 border-t border-gray-100 pt-5">
            <button
              type="button"
              class="cursor-pointer rounded-xl px-5 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
              :class="account.enabled
                ? 'border border-gray-200 bg-white text-gray-700'
                : 'btn-ember'"
              :disabled="isBusy || (!account.enabled && !canEnable)"
              @click="handleEnabled(!account.enabled)"
            >
              {{ activeAction === 'enabled' ? '处理中' : (account.enabled ? '停用账号' : '启用账号') }}
            </button>
            <button
              v-if="awaitingEnable"
              type="button"
              class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 disabled:cursor-not-allowed disabled:opacity-50"
              :disabled="isBusy"
              @click="handleEnabled(false)"
            >
              取消自动恢复
            </button>
          </div>
        </article>
      </div>
    </section>
  </div>
</template>
