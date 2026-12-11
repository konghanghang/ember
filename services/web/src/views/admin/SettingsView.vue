<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import type { ComponentPublicInstance } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { onBeforeRouteLeave } from 'vue-router'
import { useAuthStore } from '@/store/auth'
import { CopyDocument, Key, Monitor, Search, Setting } from '@element-plus/icons-vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import {
  deleteExternalApiKey,
  generateExternalApiKey,
  getExternalApiKeyStatus,
  runCronJob,
  testConfigGroup
} from '@/api/admin'
import type { AdminConfigItem } from '@/types/api'
import { copyToClipboard as copyTextToClipboard } from '@/utils/clipboard'
import AdminConfigItemField from './AdminConfigItemField.vue'
import { readOnlyHint, riskBadgeText } from './settings-center.utils'
import {
  buildViewGroups,
  isDependentConfigDimmed,
  type SettingsViewGroup,
  type SettingsViewGroupKey
} from './settings-center.layout'
import { useAdminConfigEditor } from './useAdminConfigEditor'

const authStore = useAuthStore()
const loading = ref(false)
const runningCron = ref(false)
const activeGroup = ref<SettingsViewGroupKey>('registration')
const searchQuery = ref('')
const {
  configs,
  draftValues,
  savingScopes: savingGroups,
  clearingItems,
  isItemDirty,
  dirtyItemsOf,
  totalDirtyCount,
  hasUnsavedChanges,
  fetchConfigs: fetchConfigItems,
  saveScope,
  resetScope,
  clearSensitiveItem
} = useAdminConfigEditor()
const testingGroups = ref<Record<string, boolean>>({})
const groupTabRefs = ref<Partial<Record<SettingsViewGroupKey, HTMLButtonElement | null>>>({})
const apiKeyConfigured = ref(false)
const apiKeyMutating = ref(false)
const generatedApiKey = ref('')
const apiKeyDialogVisible = ref(false)

const groupSections = computed<SettingsViewGroup[]>(() => buildViewGroups(configs.value))

const activeGroupSection = computed(() => groupSections.value.find(group => group.key === activeGroup.value) ?? null)
const groupKeys = computed(() => groupSections.value.map(group => group.key))

const normalizedSearch = computed(() => searchQuery.value.trim().toLowerCase())
const isSearching = computed(() => normalizedSearch.value.length > 0)

const searchResultGroups = computed<SettingsViewGroup[]>(() => {
  const q = normalizedSearch.value
  if (!q) return []
  return groupSections.value
    .map(group => ({
      ...group,
      items: group.items.filter(item =>
        item.label.toLowerCase().includes(q)
        || item.key.toLowerCase().includes(q)
        || (item.description || '').toLowerCase().includes(q)
        || group.label.toLowerCase().includes(q)
      )
    }))
    .filter(group => group.items.length > 0)
})

const activeReadOnlyDeploymentItems = computed(() => {
  if (activeGroupSection.value?.key !== 'deployment') return []
  return activeGroupSection.value.items.filter(item => !item.editable)
})

const activeSubSections = computed(() => activeGroupSection.value?.subSections ?? [])

const getCriticalMissingItems = (items: AdminConfigItem[]) =>
  items.filter(item => !item.hasValue && item.missingValueLevel === 'critical')

const visibleConfigCount = computed(() => groupSections.value.reduce((sum, group) => sum + group.items.length, 0))

const totalCriticalMissingCount = computed(() =>
  groupSections.value.reduce((sum, group) => sum + getCriticalMissingItems(group.items).length, 0)
)

const activeGroupRiskItems = computed(() =>
  activeGroupSection.value ? getCriticalMissingItems(activeGroupSection.value.items) : []
)

const groupDirtyItems = (group: SettingsViewGroup) => dirtyItemsOf(group.items)

const groupHasChanges = (group: SettingsViewGroup) => groupDirtyItems(group).length > 0

const activeGroupDirtyCount = computed(() =>
  activeGroupSection.value ? groupDirtyItems(activeGroupSection.value).length : 0
)

const fetchConfigs = async () => {
  await fetchConfigItems()

  if (!groupSections.value.some(group => group.key === activeGroup.value) && groupSections.value.length > 0) {
    activeGroup.value = groupSections.value[0].key
  }
}

const fetchExternalApiKeyStatus = async () => {
  const res = await getExternalApiKeyStatus()
  apiKeyConfigured.value = res.data.configured
}

const sourceLabelMap: Record<string, string> = {
  database: '数据库',
  env: '环境变量',
  default: '默认值',
  unset: '未设置'
}

const canTestGroup = (group: SettingsViewGroup) => Boolean(group.testTarget)

const handleSaveGroup = (group: SettingsViewGroup) => saveScope(group)

const handleResetGroup = (group: SettingsViewGroup) => resetScope(group)

const handleTestGroup = async (group: SettingsViewGroup) => {
  if (!group.testTarget) return
  testingGroups.value[group.key] = true
  try {
    const result = await testConfigGroup(group.testTarget)
    if (result.success) {
      ElMessage.success(result.message)
      return
    }
    ElMessage.warning(result.details.map(detail => `${detail.target}: ${detail.message}`).join('；'))
  } finally {
    testingGroups.value[group.key] = false
  }
}

const handleRunCron = async () => {
  runningCron.value = true
  try {
    await runCronJob()
    ElMessage.success('任务执行成功')
  } finally {
    runningCron.value = false
  }
}

const jumpToFirstRiskGroup = () => {
  const firstRiskGroup = groupSections.value.find(g => getCriticalMissingItems(g.items).length > 0)
  if (firstRiskGroup) {
    searchQuery.value = ''
    activeGroup.value = firstRiskGroup.key
  }
}

const copyApiKey = async () => {
  if (!generatedApiKey.value) return
  const ok = await copyTextToClipboard(generatedApiKey.value)
  if (ok) {
    ElMessage.success('复制成功')
  } else {
    ElMessage.error('复制失败')
  }
}

const handleGenerateApiKey = async () => {
  if (apiKeyConfigured.value) {
    try {
      await ElMessageBox.confirm(
        '重新生成会立即替换旧 Key，旧 Key 将失效。',
        '重新生成 Admin API Key',
        {
          confirmButtonText: '重新生成',
          cancelButtonText: '取消',
          type: 'warning',
        }
      )
    } catch {
      return
    }
  }

  apiKeyMutating.value = true
  try {
    const res = await generateExternalApiKey()
    apiKeyConfigured.value = res.data.configured
    generatedApiKey.value = res.data.apiKey
    apiKeyDialogVisible.value = true
  } finally {
    apiKeyMutating.value = false
  }
}

const handleDisableApiKey = async () => {
  try {
    await ElMessageBox.confirm(
      '禁用后，所有正在使用该 Key 的外部脚本会立即失效。',
      '禁用 Admin API Key',
      {
        confirmButtonText: '禁用',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'el-button--danger',
      }
    )
  } catch {
    return
  }

  apiKeyMutating.value = true
  try {
    const res = await deleteExternalApiKey()
    apiKeyConfigured.value = res.data.configured
    generatedApiKey.value = ''
    apiKeyDialogVisible.value = false
    ElMessage.success('Admin API Key 已禁用')
  } finally {
    apiKeyMutating.value = false
  }
}

const handleApiKeyDialogClosed = () => {
  generatedApiKey.value = ''
}

const setGroupTabRef = (groupKey: SettingsViewGroupKey, element: Element | ComponentPublicInstance | null) => {
  groupTabRefs.value[groupKey] = element instanceof HTMLButtonElement ? element : null
}

const focusGroupTab = (groupKey: SettingsViewGroupKey) => {
  nextTick(() => {
    groupTabRefs.value[groupKey]?.focus()
  })
}

const activateGroup = (groupKey: SettingsViewGroupKey, options?: { focus?: boolean }) => {
  searchQuery.value = ''
  activeGroup.value = groupKey
  if (options?.focus) {
    focusGroupTab(groupKey)
  }
}

const moveGroupFocus = (currentKey: SettingsViewGroupKey, offset: number) => {
  const keys = groupKeys.value
  const currentIndex = keys.indexOf(currentKey)
  if (currentIndex === -1 || keys.length === 0) return
  const nextIndex = (currentIndex + offset + keys.length) % keys.length
  activateGroup(keys[nextIndex], { focus: true })
}

const jumpGroupFocus = (target: 'first' | 'last') => {
  const keys = groupKeys.value
  if (keys.length === 0) return
  activateGroup(target === 'first' ? keys[0] : keys[keys.length - 1], { focus: true })
}

const handleGroupTabKeydown = (event: KeyboardEvent, groupKey: SettingsViewGroupKey) => {
  switch (event.key) {
    case 'ArrowDown':
    case 'ArrowRight':
      event.preventDefault()
      moveGroupFocus(groupKey, 1)
      break
    case 'ArrowUp':
    case 'ArrowLeft':
      event.preventDefault()
      moveGroupFocus(groupKey, -1)
      break
    case 'Home':
      event.preventDefault()
      jumpGroupFocus('first')
      break
    case 'End':
      event.preventDefault()
      jumpGroupFocus('last')
      break
    default:
      break
  }
}

onBeforeRouteLeave(async (to) => {
  if (!hasUnsavedChanges.value) return true
  if (to.name === 'login' || !authStore.isAuthenticated) return true
  try {
    await ElMessageBox.confirm('有未保存的配置修改，离开后将丢失。', '离开设置中心', {
      confirmButtonText: '离开',
      cancelButtonText: '留下',
      type: 'warning',
    })
    return true
  } catch {
    return false
  }
})

onMounted(async () => {
  loading.value = true
  try {
    await Promise.all([fetchConfigs(), fetchExternalApiKeyStatus()])
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="space-y-5" v-loading="loading">
    <EmberPageHeaderCard title="设置中心">
      <template #titleSuffix>
        <span class="rounded-full border border-gray-200 bg-gray-50 px-2.5 py-0.5 text-xs font-medium text-gray-600">
          {{ visibleConfigCount }} 项
        </span>
      </template>

      <template #actions>
        <div class="flex flex-wrap items-center gap-2">
          <span
            v-if="totalDirtyCount > 0"
            class="rounded-full bg-amber-50 px-3 py-1 text-xs font-semibold text-amber-700"
          >
            {{ totalDirtyCount }} 项未保存
          </span>
          <button
            v-if="totalCriticalMissingCount > 0"
            type="button"
            @click="jumpToFirstRiskGroup"
            class="cursor-pointer rounded-full bg-red-100 px-3 py-1 text-xs font-semibold text-red-700 transition hover:bg-red-200"
          >
            {{ totalCriticalMissingCount }} 项高风险缺失
          </button>
          <div class="relative w-full sm:w-64 group">
            <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-3">
              <el-icon class="text-gray-400 transition-colors group-focus-within:text-ember"><Search /></el-icon>
            </div>
            <input
              v-model="searchQuery"
              type="search"
              inputmode="search"
              autocomplete="off"
              aria-label="搜索配置项"
              placeholder="搜索名称、Key 或说明"
              class="filter-input w-full pl-9 pr-3"
            />
          </div>
        </div>
      </template>
    </EmberPageHeaderCard>

    <div class="grid grid-cols-1 gap-5 xl:grid-cols-[208px_minmax(0,1fr)]">
      <aside class="xl:sticky xl:top-6 xl:self-start">
        <div class="rounded-2xl border border-gray-100 bg-white p-3 shadow-sm">
          <div class="mb-2 flex items-center gap-2 px-2 text-xs font-semibold uppercase tracking-wider text-gray-500">
            <el-icon><Setting /></el-icon>
            配置分组
          </div>

          <div class="space-y-1" role="tablist" aria-label="设置分组" aria-orientation="vertical">
            <button
              v-for="group in groupSections"
              :key="group.key"
              :ref="(element) => setGroupTabRef(group.key, element)"
              type="button"
              :id="`settings-tab-${group.key}`"
              :aria-selected="!isSearching && activeGroup === group.key"
              :aria-controls="`settings-panel-${group.key}`"
              :tabindex="activeGroup === group.key ? 0 : -1"
              role="tab"
              @click="activateGroup(group.key)"
              @keydown="handleGroupTabKeydown($event, group.key)"
              class="flex w-full cursor-pointer items-center justify-between rounded-xl px-3 py-2.5 text-left text-sm font-medium transition"
              :class="
                !isSearching && activeGroup === group.key
                  ? 'bg-ember/10 text-ember ring-1 ring-ember/20'
                  : 'text-gray-600 hover:bg-gray-50 hover:text-gray-900'
              "
            >
              <span class="truncate">{{ group.label }}</span>
              <div class="ml-2 flex items-center gap-1.5">
                <span
                  v-if="groupHasChanges(group)"
                  class="whitespace-nowrap rounded-full bg-amber-50 px-1.5 py-0.5 text-[11px] font-medium text-amber-700"
                >
                  未保存
                </span>
                <span
                  v-if="getCriticalMissingItems(group.items).length > 0"
                  class="rounded-full px-1.5 py-0.5 text-[11px] font-semibold"
                  :class="activeGroup === group.key ? 'bg-red-500/90 text-white' : 'bg-red-100 text-red-700'"
                >
                  {{ getCriticalMissingItems(group.items).length }}
                </span>
              </div>
            </button>
          </div>
        </div>
      </aside>

      <main class="space-y-4">
        <!-- 全局搜索视图 -->
        <section
          v-if="isSearching"
          class="rounded-2xl border border-gray-100 bg-white p-5 shadow-sm"
          data-testid="settings-search-results"
        >
          <div class="flex items-center justify-between border-b border-gray-100 pb-3">
            <h2 class="text-lg font-bold text-gray-900">
              搜索结果（{{ searchResultGroups.reduce((sum, g) => sum + g.items.length, 0) }} 项）
            </h2>
            <button
              type="button"
              @click="searchQuery = ''"
              class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3 py-1.5 text-xs font-medium text-gray-600 transition hover:bg-gray-50"
            >
              清空搜索
            </button>
          </div>

          <div v-if="searchResultGroups.length === 0" class="py-10 text-center text-sm text-gray-500">
            未找到匹配「{{ searchQuery }}」的配置项
          </div>

          <div v-else class="mt-4 space-y-5">
            <div v-for="group in searchResultGroups" :key="group.key" class="space-y-2">
              <div class="flex items-center justify-between">
                <h3 class="text-xs font-semibold uppercase tracking-wider text-gray-500">{{ group.label }}</h3>
                <button
                  type="button"
                  @click="activateGroup(group.key)"
                  class="cursor-pointer text-xs font-medium text-ember hover:underline"
                >
                  进入该分组
                </button>
              </div>
              <div class="divide-y divide-gray-100 rounded-2xl border border-gray-100 bg-gray-50/40">
                <div
                  v-for="item in group.items"
                  :key="item.key"
                  class="flex flex-col gap-1 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
                >
                  <div class="min-w-0">
                    <div class="flex flex-wrap items-center gap-2">
                      <span class="text-sm font-semibold text-gray-900">{{ item.label }}</span>
                      <code class="rounded bg-gray-100 px-1.5 py-0.5 text-[11px] text-gray-500">{{ item.key }}</code>
                    </div>
                    <p v-if="item.description" class="mt-0.5 text-xs text-gray-500">{{ item.description }}</p>
                  </div>
                  <button
                    type="button"
                    @click="activateGroup(group.key)"
                    class="shrink-0 cursor-pointer self-start rounded-lg border border-gray-200 bg-white px-3 py-1.5 text-xs font-medium text-gray-700 hover:bg-gray-50 sm:self-center"
                  >
                    去编辑
                  </button>
                </div>
              </div>
            </div>
          </div>
        </section>

        <!-- 分组详情视图 -->
        <section
          v-else-if="activeGroupSection"
          :id="`settings-panel-${activeGroupSection.key}`"
          :aria-labelledby="`settings-tab-${activeGroupSection.key}`"
          role="tabpanel"
          class="space-y-4"
        >
          <div class="rounded-2xl border border-gray-100 bg-white p-4 shadow-sm md:p-5">
            <div class="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
              <div class="flex flex-wrap items-center gap-2">
                <h2 class="text-xl font-bold text-gray-900">{{ activeGroupSection.label }}</h2>
                <span
                  v-if="activeGroupRiskItems.length > 0"
                  class="rounded-full bg-red-100 px-2.5 py-0.5 text-xs font-medium text-red-700"
                >
                  {{ activeGroupRiskItems.length }} 项高风险缺失
                </span>
              </div>

              <div class="flex flex-wrap gap-2">
                <button
                  v-if="activeGroupSection.key === 'schedule'"
                  type="button"
                  @click="handleRunCron"
                  :disabled="runningCron"
                  class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition hover:bg-gray-50 disabled:opacity-60"
                >
                  <el-icon><Monitor /></el-icon>
                  {{ runningCron ? '执行中...' : '立即执行过期检查' }}
                </button>

                <button
                  v-if="canTestGroup(activeGroupSection)"
                  type="button"
                  @click="handleTestGroup(activeGroupSection)"
                  :disabled="testingGroups[activeGroupSection.key]"
                  class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition hover:bg-gray-50 disabled:opacity-60"
                >
                  {{ testingGroups[activeGroupSection.key] ? '测试中...' : '测试连接' }}
                </button>

                <button
                  v-if="activeGroupSection.items.some(item => item.editable)"
                  type="button"
                  @click="handleResetGroup(activeGroupSection)"
                  class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition hover:bg-gray-50"
                >
                  重置未保存修改
                </button>

                <button
                  v-if="activeGroupSection.items.some(item => item.editable)"
                  type="button"
                  @click="handleSaveGroup(activeGroupSection)"
                  :disabled="savingGroups[activeGroupSection.key] || !groupHasChanges(activeGroupSection)"
                  class="btn-ember cursor-pointer rounded-xl px-4 py-2 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-60"
                >
                  {{ savingGroups[activeGroupSection.key] ? '保存中...' : '保存本组配置' }}
                </button>
              </div>
            </div>

            <div
              v-if="activeGroupRiskItems.length > 0"
              class="mt-4 rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700"
            >
              当前分组缺少 <span class="font-semibold">{{ activeGroupRiskItems.map(item => item.label).join('、') }}</span>，请通过部署环境补齐。
            </div>
          </div>

          <!-- 部署组专属：Admin API Key 卡片 -->
          <div
            v-if="activeGroupSection.key === 'deployment'"
            class="rounded-2xl border border-gray-100 bg-white p-4 shadow-sm md:p-5"
          >
            <div class="flex flex-col gap-4 lg:flex-row lg:items-center lg:justify-between">
              <div class="flex items-center gap-3">
                <span class="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-ember/10 text-ember">
                  <el-icon><Key /></el-icon>
                </span>
                <div>
                  <h3 class="text-base font-bold text-gray-900">Admin API Key</h3>
                  <p class="mt-0.5 text-xs text-gray-500">生成后只展示一次明文，请立即复制保存。</p>
                </div>
              </div>

              <div class="flex flex-wrap items-center gap-2">
                <span
                  class="rounded-full px-2.5 py-1 text-xs font-semibold"
                  :class="apiKeyConfigured ? 'bg-emerald-50 text-emerald-700' : 'bg-gray-100 text-gray-600'"
                >
                  {{ apiKeyConfigured ? '已启用' : '未启用' }}
                </span>
                <button
                  type="button"
                  @click="handleGenerateApiKey"
                  :disabled="apiKeyMutating"
                  class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-60"
                >
                  <el-icon><Key /></el-icon>
                  {{ apiKeyMutating ? '处理中...' : (apiKeyConfigured ? '重新生成' : '生成') }}
                </button>
                <button
                  type="button"
                  @click="handleDisableApiKey"
                  :disabled="apiKeyMutating || !apiKeyConfigured"
                  class="inline-flex cursor-pointer items-center rounded-xl border border-red-200 bg-white px-4 py-2 text-sm font-semibold text-red-600 transition hover:bg-red-50 disabled:cursor-not-allowed disabled:opacity-50"
                >
                  禁用
                </button>
              </div>
            </div>
          </div>

          <!-- 按子区块分组渲染可编辑配置 -->
          <div
            v-for="subSection in activeSubSections"
            :key="subSection.id"
            class="overflow-hidden rounded-2xl border border-gray-100 bg-white shadow-sm"
          >
            <div
              v-if="subSection.title"
              class="border-b border-gray-100 bg-gray-50/60 px-5 py-3"
            >
              <h3 class="text-xs font-semibold uppercase tracking-wider text-gray-500">{{ subSection.title }}</h3>
            </div>

            <div class="divide-y divide-gray-100">
              <AdminConfigItemField
                v-for="item in subSection.items"
                :key="item.key"
                v-model="draftValues[item.key]"
                :item="item"
                :dirty="isItemDirty(item)"
                :dimmed="isDependentConfigDimmed(item.key, draftValues)"
                :clearing="clearingItems[item.key]"
                @clear="clearSensitiveItem"
              />
            </div>
          </div>

          <!-- 部署期只读边界：紧凑双列状态卡片 -->
          <div
            v-if="activeReadOnlyDeploymentItems.length > 0"
            class="overflow-hidden rounded-2xl border border-gray-100 bg-white shadow-sm"
          >
            <div class="border-b border-gray-100 bg-gray-50/60 px-5 py-3">
              <h3 class="text-xs font-semibold uppercase tracking-wider text-gray-500">
                部署期只读边界（仅展示状态，需在部署环境修改并重启）
              </h3>
            </div>
            <div class="grid grid-cols-1 gap-3 p-4 md:grid-cols-2 md:p-5">
              <div
                v-for="item in activeReadOnlyDeploymentItems"
                :key="item.key"
                class="rounded-xl border border-gray-100 bg-gray-50/60 p-3.5"
                :class="!item.hasValue && item.missingValueLevel === 'critical' ? 'border-red-200 bg-red-50/40' : ''"
              >
                <div class="flex items-start justify-between gap-2">
                  <div class="min-w-0">
                    <p class="text-sm font-semibold text-gray-900">{{ item.label }}</p>
                    <code class="text-[11px] text-gray-400">{{ item.key }}</code>
                  </div>
                  <span
                    class="shrink-0 rounded-full px-2 py-0.5 text-[11px] font-semibold"
                    :class="
                      item.hasValue
                        ? 'bg-emerald-50 text-emerald-700'
                        : (item.missingValueLevel === 'critical' ? 'bg-red-100 text-red-700' : 'bg-gray-200/70 text-gray-600')
                    "
                  >
                    {{ item.hasValue ? `已配置（${sourceLabelMap[item.source]}）` : (riskBadgeText(item) || '未配置') }}
                  </span>
                </div>
                <p class="mt-2 text-xs leading-5 text-gray-500">
                  {{ !item.hasValue && item.missingValueHint ? item.missingValueHint : readOnlyHint(item) }}
                </p>
              </div>
            </div>
          </div>

          <!-- 底部粘性保存栏：仅当前组存在未保存修改时浮现 -->
          <div
            v-if="activeGroupDirtyCount > 0"
            class="sticky bottom-4 z-20 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-ember/20 bg-white/95 px-4 py-3 shadow-lg backdrop-blur"
            data-testid="settings-sticky-save-bar"
          >
            <p class="text-sm font-medium text-gray-800">
              当前分组有 <span class="font-bold text-ember">{{ activeGroupDirtyCount }}</span> 项未保存修改
            </p>
            <div class="flex items-center gap-2">
              <button
                type="button"
                @click="handleResetGroup(activeGroupSection)"
                class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition hover:bg-gray-50"
              >
                重置
              </button>
              <button
                type="button"
                @click="handleSaveGroup(activeGroupSection)"
                :disabled="savingGroups[activeGroupSection.key]"
                class="btn-ember cursor-pointer rounded-xl px-4 py-2 text-sm font-semibold disabled:opacity-60"
              >
                {{ savingGroups[activeGroupSection.key] ? '保存中...' : '保存本组配置' }}
              </button>
            </div>
          </div>
        </section>
      </main>
    </div>

    <EmberFormDialog
      v-model="apiKeyDialogVisible"
      title="Admin API Key"
      width="520px"
      :destroy-on-close="true"
      @closed="handleApiKeyDialogClosed"
    >
      <div class="space-y-3">
        <p class="text-sm leading-6 text-gray-600">
          这是唯一一次明文展示，关闭后无法再次查看。
        </p>
        <div class="rounded-2xl border border-gray-200 bg-gray-50 p-3">
          <code class="block break-all font-mono text-sm leading-6 text-gray-900">{{ generatedApiKey }}</code>
        </div>
      </div>

      <template #footer>
        <div class="flex justify-end gap-2">
          <button
            type="button"
            @click="copyApiKey"
            class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2 text-sm font-semibold text-gray-700 transition hover:bg-gray-50"
          >
            <el-icon><CopyDocument /></el-icon>
            复制
          </button>
          <button
            type="button"
            @click="apiKeyDialogVisible = false"
            class="btn-ember cursor-pointer rounded-xl px-4 py-2 text-sm font-semibold"
          >
            我已保存
          </button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>
