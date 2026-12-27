<script setup lang="ts">
import { useAuthStore } from '@/store/auth'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ChatDotRound,
  Checked,
  CircleClose,
  CollectionTag,
  Delete,
  EditPen,
  Plus,
  RefreshRight,
  Search,
  Setting
} from '@element-plus/icons-vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberSearchInput from '@/components/ember/filters/EmberSearchInput.vue'
import EmberSelectField from '@/components/ember/filters/EmberSelectField.vue'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import { formatDateTime } from '@/utils/date'
import { joinRequestStatuses } from '@/utils/telegram-join-status'
import TelegramGroupSettingsPanel from './TelegramGroupSettingsPanel.vue'
import {
  createTelegramKeywordRule,
  deleteTelegramKeywordRule,
  getTelegramGroupBans,
  getTelegramGroupVerifications,
  getTelegramKeywordRules,
  unbanTelegramGroupMember,
  updateTelegramKeywordRule
} from '@/api/admin'
import type {
  TelegramGroupBan,
  TelegramGroupVerification,
  TelegramKeywordRule,
  UpsertTelegramKeywordRulePayload
} from '@/types/api'

type ModerationTab = 'settings' | 'keywords' | 'verifications' | 'bans'

const authStore = useAuthStore()
const route = useRoute()
const router = useRouter()

const allTabs: Array<{ key: ModerationTab; label: string; permission?: string; icon: typeof ChatDotRound }> = [
  { key: 'settings', label: '入群设置', icon: Setting },
  { key: 'keywords', permission: 'telegram.keyword.manage', label: '关键词回复', icon: ChatDotRound },
  { key: 'verifications', permission: 'telegram.verification.read', label: '验证记录', icon: Checked },
  { key: 'bans', permission: 'telegram.ban.manage', label: '封禁名单', icon: CircleClose }
]
const tabs = computed(() => allTabs.filter(tab => authStore.isAdmin || (tab.permission && authStore.can(tab.permission))))

const isModerationTab = (value: unknown): value is ModerationTab =>
  typeof value === 'string' && tabs.value.some((tab) => tab.key === value)

const activeTab = computed<ModerationTab>(() =>
  isModerationTab(route.query.tab) ? route.query.tab : tabs.value[0]?.key
)

const keywordsLoading = ref(false)
const keywordRules = ref<TelegramKeywordRule[]>([])

const verificationsLoading = ref(false)
const verifications = ref<TelegramGroupVerification[]>([])
const verifyPage = ref(1)
const verifyPageSize = ref(20)
const verifyTotal = ref(0)
const verifyFilter = reactive({ status: '', keyword: '' })

const bansLoading = ref(false)
const bans = ref<TelegramGroupBan[]>([])
const banPage = ref(1)
const banPageSize = ref(20)
const banTotal = ref(0)
const banFilter = reactive({ status: '', keyword: '' })
const unbanningId = ref('')

const ruleDialogVisible = ref(false)
const ruleSubmitting = ref(false)
const editingRuleId = ref('')
const ruleForm = reactive<UpsertTelegramKeywordRulePayload>({
  name: '',
  matchType: 'contains',
  pattern: '',
  replyText: '',
  replyButtons: [],
  cooldownSeconds: 10,
  deleteAfterSeconds: 0,
  priority: 100,
  enabled: true
})

const matchTypeLabel = (type: string) => ({ exact: '精确', contains: '包含', regex: '正则' }[type] || type)
const verifyStatusLabel = (status: string) =>
  joinRequestStatuses[status]?.label || ({
    pending: '待验证',
    passed: '已通过',
    manual_passed: '管理员放行',
    manual_banned: '管理员封禁',
    expired_kicked: '超时移出',
    expired_banned: '超时封禁',
    left: '已退群'
  }[status] || status)

const verifyStatusTagType = (status: string) => {
  if (joinRequestStatuses[status]) return joinRequestStatuses[status].type
  if (status === 'passed' || status === 'manual_passed') return 'success'
  if (status === 'pending') return 'warning'
  if (status === 'expired_banned' || status === 'manual_banned') return 'danger'
  return 'info'
}

const banSourceLabel = (source: string) =>
  ({ command: '命令 /ban', verify_manual: '入群封禁', verify_timeout: '验证超时', telegram_native: '客户端封禁' }[source] || source)
const banStatusLabel = (status: string) => ({ active: '封禁中', unbanned: '已解封', expired: '已到期' }[status] || status)
const banStatusTagType = (status: string) => (status === 'active' ? 'danger' : status === 'unbanned' ? 'success' : 'info')

const fetchKeywordRules = async () => {
  keywordsLoading.value = true
  try {
    const res = await getTelegramKeywordRules()
    keywordRules.value = res.data || []
  } catch (err: any) {
    ElMessage.error(err?.response?.data?.error || '加载关键词规则失败')
  } finally {
    keywordsLoading.value = false
  }
}

const fetchVerifications = async (page = verifyPage.value) => {
  verifyPage.value = page
  verificationsLoading.value = true
  try {
    const res = await getTelegramGroupVerifications({
      page,
      pageSize: verifyPageSize.value,
      ...(verifyFilter.status ? { status: verifyFilter.status } : {}),
      ...(verifyFilter.keyword.trim() ? { keyword: verifyFilter.keyword.trim() } : {})
    })
    verifications.value = res.data || []
    verifyTotal.value = res.total || 0
  } catch (err: any) {
    ElMessage.error(err?.response?.data?.error || '加载验证记录失败')
  } finally {
    verificationsLoading.value = false
  }
}

const resetVerifyFilters = () => {
  verifyFilter.status = ''
  verifyFilter.keyword = ''
  verifyPageSize.value = 20
  void fetchVerifications(1)
}

const handleVerifySizeChange = (size: number) => {
  verifyPageSize.value = size
  void fetchVerifications(1)
}

const fetchBans = async (page = banPage.value) => {
  banPage.value = page
  bansLoading.value = true
  try {
    const res = await getTelegramGroupBans({
      page,
      pageSize: banPageSize.value,
      ...(banFilter.status ? { status: banFilter.status } : {}),
      ...(banFilter.keyword.trim() ? { keyword: banFilter.keyword.trim() } : {})
    })
    bans.value = res.data || []
    banTotal.value = res.total || 0
  } catch (err: any) {
    ElMessage.error(err?.response?.data?.error || '加载封禁名单失败')
  } finally {
    bansLoading.value = false
  }
}

const resetBanFilters = () => {
  banFilter.status = ''
  banFilter.keyword = ''
  banPageSize.value = 20
  void fetchBans(1)
}

const handleBanSizeChange = (size: number) => {
  banPageSize.value = size
  void fetchBans(1)
}

// 入群设置由面板自行加载配置
const loadTabData = (tab: ModerationTab) => {
  if (!tab) return
  if (tab === 'settings') return
  if (tab === 'keywords') return void fetchKeywordRules()
  if (tab === 'verifications') return void fetchVerifications(1)
  return void fetchBans(1)
}

const setTab = async (tab: string) => {
  if (!isModerationTab(tab) || tab === activeTab.value) return
  await router.replace({
    query: {
      ...route.query,
      tab
    }
  })
}

watch(
  () => route.query.tab,
  async (tab) => {
    if (tab !== undefined && !isModerationTab(tab)) {
      await router.replace({
        query: {
          ...route.query,
          tab: tabs.value[0]?.key
        }
      })
      return
    }
    loadTabData(activeTab.value)
  }
)

const openCreateRuleDialog = () => {
  editingRuleId.value = ''
  Object.assign(ruleForm, {
    name: '',
    matchType: 'contains',
    pattern: '',
    replyText: '',
    replyButtons: [],
    cooldownSeconds: 10,
    deleteAfterSeconds: 0,
    priority: 100,
    enabled: true
  })
  ruleDialogVisible.value = true
}

const openEditRuleDialog = (row: TelegramKeywordRule) => {
  editingRuleId.value = row.id
  Object.assign(ruleForm, {
    name: row.name,
    matchType: row.matchType,
    pattern: row.pattern,
    replyText: row.replyText,
    replyButtons: (row.replyButtons || []).map((item) => ({ text: item.text, url: item.url })),
    cooldownSeconds: row.cooldownSeconds,
    deleteAfterSeconds: row.deleteAfterSeconds,
    priority: row.priority,
    enabled: row.enabled
  })
  ruleDialogVisible.value = true
}

const handleSaveRule = async () => {
  if (!ruleForm.name.trim() || !ruleForm.pattern.trim() || !ruleForm.replyText.trim()) {
    ElMessage.warning('请填写规则名称、匹配关键词和回复文案')
    return
  }
  ruleSubmitting.value = true
  try {
    const payload: UpsertTelegramKeywordRulePayload = {
      ...ruleForm,
      name: ruleForm.name.trim(),
      pattern: ruleForm.pattern.trim(),
      replyText: ruleForm.replyText.trim(),
      replyButtons: ruleForm.replyButtons.filter((b) => b.text.trim() && b.url.trim())
    }
    if (editingRuleId.value) {
      await updateTelegramKeywordRule(editingRuleId.value, payload)
      ElMessage.success('规则已更新')
    } else {
      await createTelegramKeywordRule(payload)
      ElMessage.success('规则已创建')
    }
    ruleDialogVisible.value = false
    await fetchKeywordRules()
  } catch (err: any) {
    ElMessage.error(err?.response?.data?.error || '保存规则失败')
  } finally {
    ruleSubmitting.value = false
  }
}

const handleDeleteRule = async (row: TelegramKeywordRule) => {
  try {
    await ElMessageBox.confirm(`确认删除规则「${row.name}」？删除后将立即停止群内自动回复。`, '删除确认', {
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      type: 'warning',
      confirmButtonClass: 'el-button--danger'
    })
    await deleteTelegramKeywordRule(row.id)
    ElMessage.success('已删除')
    await fetchKeywordRules()
  } catch (err: any) {
    if (err !== 'cancel' && err !== 'close') {
      ElMessage.error(err?.response?.data?.error || '删除规则失败')
    }
  }
}

const handleUnban = async (row: TelegramGroupBan) => {
  try {
    await ElMessageBox.confirm(`确认将 ${row.telegramDisplayName || row.telegramUserIdMasked || row.telegramUserId} 移出群黑名单？`, '解封确认', {
      confirmButtonText: '确认解封',
      cancelButtonText: '取消',
      type: 'warning'
    })
    unbanningId.value = row.id
    await unbanTelegramGroupMember(row.id)
    ElMessage.success('已解除封禁')
    await fetchBans()
  } catch (err: any) {
    if (err !== 'cancel' && err !== 'close') {
      ElMessage.error(err?.response?.data?.error || '解封失败')
    }
  } finally {
    unbanningId.value = ''
  }
}

onMounted(() => {
  loadTabData(activeTab.value)
})
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard title="Telegram 群管">
      <template #actions>
        <EmberSegmentTabs
          :model-value="activeTab"
          :tabs="tabs"
          ariaLabel="Telegram 群管分段切换"
          @change="setTab"
        />
      </template>
    </EmberPageHeaderCard>

    <TelegramGroupSettingsPanel v-if="activeTab === 'settings'" />

    <template v-else-if="activeTab === 'keywords'">
      <EmberPageHeaderCard hide-title title="关键词回复">
        <template #titleSuffix>
          <span class="rounded-full bg-gray-100 px-2.5 py-1 text-xs font-normal text-gray-500">
            共 {{ keywordRules.length }} 条规则
          </span>
        </template>

        <template #actions>
          <div class="flex flex-wrap items-center gap-2.5">
            <button
              type="button"
              :disabled="keywordsLoading"
              class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100 disabled:cursor-not-allowed disabled:opacity-60"
              @click="fetchKeywordRules"
            >
              <el-icon><RefreshRight /></el-icon>
              <span>刷新</span>
            </button>
            <button
              type="button"
              class="btn-ember inline-flex cursor-pointer items-center gap-2 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
              @click="openCreateRuleDialog"
            >
              <el-icon><Plus /></el-icon>
              <span>新增规则</span>
            </button>
          </div>
        </template>
      </EmberPageHeaderCard>

      <div
        v-if="!keywordsLoading && keywordRules.length === 0"
        class="rounded-2xl border border-gray-100 bg-white p-6 shadow-sm"
      >
        <EmberEmptyStateCard
          title="暂无关键词规则"
          description="新增规则后，群内消息命中关键词将自动触发回复。"
          action-label="新增规则"
          @action="openCreateRuleDialog"
        />
      </div>

      <EmberTableCard v-else :data="keywordRules" :loading="keywordsLoading">
        <el-table-column label="规则名称" min-width="180">
          <template #default="{ row }">
            <div class="space-y-0.5">
              <div class="font-semibold text-gray-900">{{ row.name }}</div>
              <div v-if="row.replyButtons?.length" class="text-xs text-gray-500">
                附带 {{ row.replyButtons.length }} 个跳转按钮
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="匹配方式" width="110" align="center">
          <template #default="{ row }">
            <el-tag size="small" effect="light" round>{{ matchTypeLabel(row.matchType) }}</el-tag>
          </template>
        </el-table-column>

        <el-table-column prop="pattern" label="匹配词 / 正则" min-width="200" show-overflow-tooltip>
          <template #default="{ row }">
            <code class="text-xs text-gray-700">{{ row.pattern }}</code>
          </template>
        </el-table-column>

        <el-table-column label="优先级" width="90" align="center">
          <template #default="{ row }">
            <span class="font-medium text-gray-700">{{ row.priority }}</span>
          </template>
        </el-table-column>

        <el-table-column label="冷却 / 撤回" width="140">
          <template #default="{ row }">
            <span class="text-xs text-gray-600">
              {{ row.cooldownSeconds }}s / {{ row.deleteAfterSeconds > 0 ? `${row.deleteAfterSeconds}s` : '不撤回' }}
            </span>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="100" align="center">
          <template #default="{ row }">
            <el-tag size="small" :type="row.enabled ? 'success' : 'info'" effect="light" round>
              {{ row.enabled ? '启用' : '停用' }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="120" fixed="right" align="center">
          <template #default="{ row }">
            <button
              type="button"
              class="cursor-pointer rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-blue-50 hover:text-blue-600"
              aria-label="编辑关键词规则"
              title="编辑"
              @click="openEditRuleDialog(row)"
            >
              <el-icon :size="18"><EditPen /></el-icon>
            </button>
            <button
              type="button"
              class="cursor-pointer rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-red-50 hover:text-red-600"
              aria-label="删除关键词规则"
              title="删除"
              @click="handleDeleteRule(row)"
            >
              <el-icon :size="18"><Delete /></el-icon>
            </button>
          </template>
        </el-table-column>
      </EmberTableCard>
    </template>

    <template v-else-if="activeTab === 'verifications'">
      <EmberPageHeaderCard hide-title title="验证记录">
        <template #titleSuffix>
          <span class="rounded-full bg-gray-100 px-2.5 py-1 text-xs font-normal text-gray-500">
            当前结果 {{ verifyTotal }} 条
          </span>
        </template>

        <EmberFilterPanel
          wrapper-class="grid grid-cols-1 gap-3 xl:grid-cols-[minmax(0,1fr)_auto]"
          content-class="grid grid-cols-1 gap-3 md:grid-cols-2"
        >
          <EmberSearchInput
            v-model="verifyFilter.keyword"
            label="成员检索"
            aria-label="按成员关键词筛选验证记录"
            :placeholder="authStore.isAdmin ? '搜索用户名 / 昵称 / Telegram ID' : '搜索用户名 / 昵称'"
            :icon="Search"
            @enter="fetchVerifications(1)"
          />

          <EmberSelectField
            v-model="verifyFilter.status"
            label="验证状态"
            placeholder="全部状态"
            clearable
            :icon="CollectionTag"
            @change="fetchVerifications(1)"
          >
            <el-option label="待验证" value="pending" />
            <el-option label="已通过" value="passed" />
            <el-option label="管理员放行" value="manual_passed" />
            <el-option label="管理员封禁" value="manual_banned" />
            <el-option label="超时移出" value="expired_kicked" />
            <el-option label="超时封禁" value="expired_banned" />
            <el-option label="已退群" value="left" />
            <el-option
              v-for="(item, status) in joinRequestStatuses"
              :key="status"
              :label="item.label"
              :value="status"
            />
          </EmberSelectField>

          <template #actions>
            <button
              type="button"
              class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100"
              @click="resetVerifyFilters"
            >
              <el-icon><RefreshRight /></el-icon>
              <span>重置</span>
            </button>
            <button
              type="button"
              class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
              @click="fetchVerifications(1)"
            >
              <el-icon><Search /></el-icon>
              <span>查询</span>
            </button>
          </template>
        </EmberFilterPanel>
      </EmberPageHeaderCard>

      <div
        v-if="!verificationsLoading && verifications.length === 0"
        class="rounded-2xl border border-gray-100 bg-white p-6 shadow-sm"
      >
        <EmberEmptyStateCard title="暂无验证记录" description="当前筛选条件下没有入群验证记录。" />
      </div>

      <EmberTableCard v-else :data="verifications" :loading="verificationsLoading">
        <el-table-column label="成员" min-width="200">
          <template #default="{ row }">
            <div class="space-y-0.5">
              <div class="font-semibold text-gray-900">{{ row.telegramDisplayName || '-' }}</div>
              <div class="text-xs text-gray-500">
                <span>{{ row.telegramUsername ? `@${row.telegramUsername} · ` : '' }}</span>
                <code>{{ row.telegramUserIdMasked || row.telegramUserId }}</code>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="来源" width="110" align="center">
          <template #default="{ row }">
            {{ row.source === 'join_request' ? '入群申请' : '直接入群' }}
          </template>
        </el-table-column>

        <el-table-column label="状态" width="120" align="center">
          <template #default="{ row }">
            <el-tag size="small" :type="verifyStatusTagType(row.status)" effect="light" round>
              {{ verifyStatusLabel(row.status) }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="创建时间" width="180">
          <template #default="{ row }">
            <span class="text-sm text-gray-600">{{ formatDateTime(row.createdAt, 'long') }}</span>
          </template>
        </el-table-column>

        <el-table-column label="过期时间" width="180">
          <template #default="{ row }">
            <span class="text-sm text-gray-600">{{ formatDateTime(row.expiresAt, 'long') }}</span>
          </template>
        </el-table-column>

        <el-table-column label="完成时间" width="180">
          <template #default="{ row }">
            <span class="text-sm text-gray-600">{{ row.resolvedAt ? formatDateTime(row.resolvedAt, 'long') : '-' }}</span>
          </template>
        </el-table-column>

        <template v-if="verifyTotal > 0" #pagination>
          <el-pagination
            v-model:current-page="verifyPage"
            v-model:page-size="verifyPageSize"
            :page-sizes="[10, 20, 50]"
            :total="verifyTotal"
            layout="total, sizes, prev, pager, next, jumper"
            background
            @current-change="fetchVerifications"
            @size-change="handleVerifySizeChange"
          />
        </template>
      </EmberTableCard>
    </template>

    <template v-else-if="activeTab === 'bans'">
      <EmberPageHeaderCard hide-title title="封禁名单">
        <template #titleSuffix>
          <span class="rounded-full bg-gray-100 px-2.5 py-1 text-xs font-normal text-gray-500">
            当前结果 {{ banTotal }} 条
          </span>
        </template>

        <EmberFilterPanel
          wrapper-class="grid grid-cols-1 gap-3 xl:grid-cols-[minmax(0,1fr)_auto]"
          content-class="grid grid-cols-1 gap-3 md:grid-cols-2"
        >
          <EmberSearchInput
            v-model="banFilter.keyword"
            label="成员 / 原因"
            aria-label="按成员或原因筛选封禁名单"
            :placeholder="authStore.isAdmin ? '搜索用户名 / 原因 / Telegram ID' : '搜索用户名 / 原因'"
            :icon="Search"
            @enter="fetchBans(1)"
          />

          <EmberSelectField
            v-model="banFilter.status"
            label="封禁状态"
            placeholder="全部状态"
            clearable
            :icon="CollectionTag"
            @change="fetchBans(1)"
          >
            <el-option label="封禁中" value="active" />
            <el-option label="已解封" value="unbanned" />
            <el-option label="已到期" value="expired" />
          </EmberSelectField>

          <template #actions>
            <button
              type="button"
              class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100"
              @click="resetBanFilters"
            >
              <el-icon><RefreshRight /></el-icon>
              <span>重置</span>
            </button>
            <button
              type="button"
              class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
              @click="fetchBans(1)"
            >
              <el-icon><Search /></el-icon>
              <span>查询</span>
            </button>
          </template>
        </EmberFilterPanel>
      </EmberPageHeaderCard>

      <div
        v-if="!bansLoading && bans.length === 0"
        class="rounded-2xl border border-gray-100 bg-white p-6 shadow-sm"
      >
        <EmberEmptyStateCard title="暂无封禁记录" description="当前筛选条件下没有群封禁记录。" />
      </div>

      <EmberTableCard v-else :data="bans" :loading="bansLoading">
        <el-table-column label="成员" min-width="200">
          <template #default="{ row }">
            <div class="space-y-0.5">
              <div class="font-semibold text-gray-900">{{ row.telegramDisplayName || '-' }}</div>
              <div class="text-xs text-gray-500">
                <span>{{ row.telegramUsername ? `@${row.telegramUsername} · ` : '' }}</span>
                <code>{{ row.telegramUserIdMasked || row.telegramUserId }}</code>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="来源" width="120" align="center">
          <template #default="{ row }">
            <el-tag size="small" effect="light" round>{{ banSourceLabel(row.source) }}</el-tag>
          </template>
        </el-table-column>

        <el-table-column prop="reason" label="原因" min-width="160" show-overflow-tooltip>
          <template #default="{ row }">
            <span class="text-sm text-gray-700">{{ row.reason || '-' }}</span>
          </template>
        </el-table-column>

        <el-table-column prop="operatorName" label="操作者" width="120">
          <template #default="{ row }">
            <span class="text-sm text-gray-600">{{ row.operatorName || '-' }}</span>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="100" align="center">
          <template #default="{ row }">
            <el-tag size="small" :type="banStatusTagType(row.status)" effect="light" round>
              {{ banStatusLabel(row.status) }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="封禁时间" width="180">
          <template #default="{ row }">
            <span class="text-sm text-gray-600">{{ formatDateTime(row.createdAt, 'long') }}</span>
          </template>
        </el-table-column>

        <el-table-column label="操作" width="110" fixed="right" align="center">
          <template #default="{ row }">
            <button
              v-if="row.status === 'active' && (authStore.isAdmin || row.canUnban)"
              type="button"
              :disabled="unbanningId === row.id"
              class="cursor-pointer rounded-lg border border-gray-200 bg-white px-3 py-1 text-xs font-medium text-gray-700 transition-colors hover:border-ember/30 hover:bg-ember/5 hover:text-ember disabled:cursor-not-allowed disabled:opacity-60"
              @click="handleUnban(row)"
            >
              {{ unbanningId === row.id ? '解封中...' : '解封' }}
            </button>
            <span v-else class="text-xs text-gray-400">-</span>
          </template>
        </el-table-column>

        <template v-if="banTotal > 0" #pagination>
          <el-pagination
            v-model:current-page="banPage"
            v-model:page-size="banPageSize"
            :page-sizes="[10, 20, 50]"
            :total="banTotal"
            layout="total, sizes, prev, pager, next, jumper"
            background
            @current-change="fetchBans"
            @size-change="handleBanSizeChange"
          />
        </template>
      </EmberTableCard>
    </template>

    <EmberFormDialog
      v-model="ruleDialogVisible"
      :title="editingRuleId ? '编辑关键词规则' : '新增关键词规则'"
      width="680px"
    >
      <el-form label-position="top" :model="ruleForm" class="space-y-4">
        <el-form-item label="规则名称" required>
          <el-input v-model="ruleForm.name" placeholder="例如：续费引导" maxlength="100" class="input-ember" />
        </el-form-item>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <el-form-item label="匹配方式" required>
            <el-select v-model="ruleForm.matchType" class="w-full form-select">
              <el-option label="包含匹配" value="contains" />
              <el-option label="精确匹配" value="exact" />
              <el-option label="正则匹配" value="regex" />
            </el-select>
          </el-form-item>

          <el-form-item label="优先级（越小越先匹配）">
            <el-input-number v-model="ruleForm.priority" :min="1" :max="9999" class="w-full form-number" />
          </el-form-item>
        </div>

        <el-form-item label="匹配关键词 / 正则" required>
          <el-input
            v-model="ruleForm.pattern"
            type="textarea"
            :rows="3"
            placeholder="精确/包含模式每行一个关键词；正则模式填写单条正则"
            class="input-ember"
          />
        </el-form-item>

        <el-form-item label="回复文案（支持 Telegram HTML）" required>
          <el-input
            v-model="ruleForm.replyText"
            type="textarea"
            :rows="4"
            placeholder="输入自动回复内容"
            class="input-ember"
          />
        </el-form-item>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <el-form-item label="冷却时间（秒）">
            <el-input-number v-model="ruleForm.cooldownSeconds" :min="0" :max="86400" class="w-full form-number" />
          </el-form-item>

          <el-form-item label="自动撤回（秒，0 不撤回）">
            <el-input-number v-model="ruleForm.deleteAfterSeconds" :min="0" :max="86400" class="w-full form-number" />
          </el-form-item>

          <el-form-item label="启用状态">
            <div class="flex h-[42px] w-full items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
              <span class="text-sm text-gray-600">{{ ruleForm.enabled ? '已启用' : '已停用' }}</span>
              <el-switch v-model="ruleForm.enabled" aria-label="启用关键词规则" />
            </div>
          </el-form-item>
        </div>

        <el-form-item label="跳转按钮（可选）">
          <div class="w-full space-y-2.5">
            <div v-for="(btn, idx) in ruleForm.replyButtons" :key="idx" class="flex flex-col gap-2 sm:flex-row sm:items-center">
              <el-input v-model="btn.text" placeholder="按钮文案" class="input-ember sm:w-40" />
              <!-- 占位符中的双斜杠以实体书写：vue-tsc 3.3.12+ 在 v-for 内会把静态属性里的双斜杠误判为注释 -->
              <el-input v-model="btn.url" placeholder="https:&#47;&#47;..." class="input-ember flex-1" />
              <button
                type="button"
                class="self-end cursor-pointer rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs font-medium text-red-600 transition-colors hover:bg-red-100 sm:self-auto"
                aria-label="移除跳转按钮"
                @click="ruleForm.replyButtons.splice(idx, 1)"
              >
                移除
              </button>
            </div>
            <button
              v-if="ruleForm.replyButtons.length < 6"
              type="button"
              class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-xs font-medium text-gray-700 transition-colors hover:bg-gray-100"
              @click="ruleForm.replyButtons.push({ text: '', url: '' })"
            >
              <el-icon><Plus /></el-icon>
              <span>添加按钮</span>
            </button>
          </div>
        </el-form-item>
      </el-form>

      <template #footer>
        <div class="flex items-center justify-end gap-2.5">
          <button
            type="button"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100"
            @click="ruleDialogVisible = false"
          >
            取消
          </button>
          <button
            type="button"
            :disabled="ruleSubmitting"
            class="btn-ember cursor-pointer rounded-xl px-5 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99] disabled:cursor-not-allowed disabled:opacity-60"
            @click="handleSaveRule"
          >
            {{ ruleSubmitting ? '保存中...' : editingRuleId ? '保存修改' : '创建规则' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>
