<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Calendar, CollectionTag, RefreshRight, Search, Upload, VideoPlay } from '@element-plus/icons-vue'

import { getP115TransferFailureSummary, getP115TransferTasks } from '@/api/admin'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberDateRangeField from '@/components/ember/filters/EmberDateRangeField.vue'
import EmberSearchInput from '@/components/ember/filters/EmberSearchInput.vue'
import EmberSelectField from '@/components/ember/filters/EmberSelectField.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { emberRangePickerPopperClass } from '@/constants/datePicker'
import type {
  P115Account,
  P115TransferFailureSummaryItem,
  P115TransferTask,
  P115TransferTaskFilter,
  P115TransferTaskStatus,
} from '@/types/api'
import { formatDateTime } from '@/utils/date'
import { formatByteSize } from '@/utils/format'

interface TransferFilterForm {
  username: string
  status: P115TransferTaskStatus | ''
  playbackAccountId: string
  sourceAccountId: string
}

const props = defineProps<{
  accounts: P115Account[]
}>()

const DEFAULT_PAGE_SIZE = 20

const statusMeta: Record<P115TransferTaskStatus, { label: string; className: string }> = {
  pending: { label: '等待中', className: 'border-gray-200 bg-gray-50 text-gray-600' },
  initializing: { label: '初始化中', className: 'border-sky-100 bg-sky-50 text-sky-700' },
  challenging: { label: '挑战验证', className: 'border-amber-100 bg-amber-50 text-amber-700' },
  verifying: { label: '验证中', className: 'border-sky-100 bg-sky-50 text-sky-700' },
  succeeded: { label: '成功', className: 'border-emerald-100 bg-emerald-50 text-emerald-700' },
  failed: { label: '失败', className: 'border-red-100 bg-red-50 text-red-700' },
}
const statusOptions = Object.entries(statusMeta) as Array<[P115TransferTaskStatus, { label: string }]>

const filterForm = ref<TransferFilterForm>(newFilterForm())
const dateRange = ref<[string, string] | null>(null)
const appliedFilter = ref<P115TransferTaskFilter>({})
const page = ref(1)
const pageSize = ref(DEFAULT_PAGE_SIZE)

const tasks = ref<P115TransferTask[]>([])
const total = ref(0)
const tasksLoading = ref(false)
let tasksRequestVersion = 0

const failureSummary = ref<P115TransferFailureSummaryItem[]>([])
const summaryLoading = ref(false)
const summaryFailed = ref(false)
let summaryRequestVersion = 0

const playbackAccounts = computed(() => props.accounts.filter(account => account.role === 'playback'))
const sourceAccounts = computed(() => props.accounts.filter(account => account.role === 'source'))
const failureTotal = computed(() => failureSummary.value.reduce((sum, item) => sum + item.count, 0))
const failureMaxCount = computed(() => failureSummary.value.reduce((max, item) => Math.max(max, item.count), 0))

/** 返回空白筛选表单。 */
function newFilterForm(): TransferFilterForm {
  return { username: '', status: '', playbackAccountId: '', sourceAccountId: '' }
}

/** 把表单与日期范围收口为请求筛选条件，空值不下发。 */
function buildFilter(): P115TransferTaskFilter {
  const form = filterForm.value
  const filter: P115TransferTaskFilter = {}
  const username = form.username.trim()
  if (username) filter.username = username
  if (form.status) filter.status = form.status
  if (form.playbackAccountId) filter.playbackAccountId = form.playbackAccountId
  if (form.sourceAccountId) filter.sourceAccountId = form.sourceAccountId
  if (dateRange.value?.length === 2) {
    filter.startDate = dateRange.value[0]
    filter.endDate = dateRange.value[1]
  }
  return filter
}

/** 按已生效筛选和当前分页拉取任务列表；只让最后一次请求写回页面。 */
async function loadTasks(): Promise<void> {
  const requestVersion = ++tasksRequestVersion
  tasksLoading.value = true
  try {
    const response = await getP115TransferTasks({
      ...appliedFilter.value,
      page: page.value,
      pageSize: pageSize.value,
    })
    if (requestVersion !== tasksRequestVersion) return
    tasks.value = response.data
    total.value = response.total
  } catch {
    // request 拦截器已提示参数错误或服务暂不可用，保留上一页数据。
  } finally {
    if (requestVersion === tasksRequestVersion) {
      tasksLoading.value = false
    }
  }
}

/** 按已生效筛选拉取失败原因分布；失败时与"没有失败"区分展示。 */
async function loadFailureSummary(): Promise<void> {
  const requestVersion = ++summaryRequestVersion
  summaryLoading.value = true
  summaryFailed.value = false
  try {
    const response = await getP115TransferFailureSummary({ ...appliedFilter.value })
    if (requestVersion !== summaryRequestVersion) return
    failureSummary.value = response.data
  } catch {
    if (requestVersion === summaryRequestVersion) {
      failureSummary.value = []
      summaryFailed.value = true
    }
  } finally {
    if (requestVersion === summaryRequestVersion) {
      summaryLoading.value = false
    }
  }
}

/** 列表与失败分布共用同一份筛选，一起刷新。 */
function reloadAll(): void {
  void loadTasks()
  void loadFailureSummary()
}

/** 应用当前筛选并回到第一页。 */
function handleSearch(): void {
  appliedFilter.value = buildFilter()
  page.value = 1
  reloadAll()
}

/** 清空筛选、恢复默认分页并回到第一页。 */
function handleReset(): void {
  filterForm.value = newFilterForm()
  dateRange.value = null
  appliedFilter.value = {}
  page.value = 1
  pageSize.value = DEFAULT_PAGE_SIZE
  reloadAll()
}

/** 翻页只刷新列表，失败分布与分页无关。 */
function handlePageChange(value: number): void {
  page.value = value
  void loadTasks()
}

/** 调整每页条数后回到第一页。 */
function handlePageSizeChange(value: number): void {
  pageSize.value = value
  page.value = 1
  void loadTasks()
}

/** 失败计数条宽度按最大计数归一，最少保留可见宽度。 */
function failureBarWidth(count: number): string {
  if (failureMaxCount.value <= 0) return '0%'
  return `${Math.max(4, Math.round((count / failureMaxCount.value) * 100))}%`
}

onMounted(() => {
  reloadAll()
})
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard hide-title title="转存任务">
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">
          当前结果 {{ total }} 条
        </span>
      </template>

      <EmberFilterPanel content-class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-5">
        <EmberSearchInput
          v-model="filterForm.username"
          label="转存用户"
          placeholder="输入用户名"
          :icon="Search"
          @enter="handleSearch"
        />

        <EmberSelectField
          v-model="filterForm.status"
          label="状态"
          placeholder="全部状态"
          clearable
          :icon="CollectionTag"
        >
          <el-option
            v-for="[value, meta] in statusOptions"
            :key="value"
            :label="meta.label"
            :value="value"
          />
        </EmberSelectField>

        <EmberSelectField
          v-model="filterForm.playbackAccountId"
          label="播放账号"
          placeholder="全部播放账号"
          clearable
          filterable
          :icon="VideoPlay"
        >
          <el-option
            v-for="account in playbackAccounts"
            :key="account.id"
            :label="account.alias"
            :value="account.id"
          />
        </EmberSelectField>

        <EmberSelectField
          v-model="filterForm.sourceAccountId"
          label="源账号"
          placeholder="全部源账号"
          clearable
          filterable
          :icon="Upload"
        >
          <el-option
            v-for="account in sourceAccounts"
            :key="account.id"
            :label="account.alias"
            :value="account.id"
          />
        </EmberSelectField>

        <EmberDateRangeField
          v-model="dateRange"
          label="日期范围"
          type="daterange"
          start-placeholder="开始日期"
          end-placeholder="结束日期"
          value-format="YYYY-MM-DD"
          :popper-class="emberRangePickerPopperClass"
          unlink-panels
          :icon="Calendar"
        />

        <template #actions>
          <button
            type="button"
            class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100"
            @click="handleReset"
          >
            <el-icon><RefreshRight /></el-icon>
            重置
          </button>
          <button
            type="button"
            class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
            @click="handleSearch"
          >
            <el-icon><Search /></el-icon>
            查询
          </button>
        </template>
      </EmberFilterPanel>
    </EmberPageHeaderCard>

    <section
      v-loading="summaryLoading"
      class="rounded-2xl border border-gray-100 bg-white px-5 py-4 shadow-sm"
      aria-label="失败原因分布"
    >
      <h2 class="flex items-center gap-2 text-base font-semibold text-gray-900">
        失败原因
        <span
          v-if="failureTotal > 0"
          class="rounded-full bg-gray-100 px-2 py-0.5 text-xs font-normal tabular-nums text-gray-500"
        >
          {{ failureTotal }} 次
        </span>
      </h2>

      <div class="mt-3">
        <EmberEmptyStateCard
          v-if="summaryFailed"
          title="失败分布加载失败"
          tone="danger"
          compact
        />
        <EmberEmptyStateCard
          v-else-if="!summaryLoading && failureSummary.length === 0"
          title="没有失败任务"
          compact
        />
        <ul v-else class="space-y-2">
          <li
            v-for="item in failureSummary"
            :key="item.code"
            data-test="failure-item"
            class="grid grid-cols-[minmax(0,14rem)_minmax(0,1fr)_auto] items-center gap-3 text-sm"
          >
            <code class="truncate font-mono text-xs text-gray-700" :title="item.code">{{ item.code }}</code>
            <div class="h-2 overflow-hidden rounded-full bg-gray-100">
              <div class="h-full rounded-full bg-red-400" :style="{ width: failureBarWidth(item.count) }" />
            </div>
            <span class="text-right font-medium tabular-nums text-gray-900">{{ item.count }}</span>
          </li>
        </ul>
      </div>
    </section>

    <EmberTableCard :data="tasks" :loading="tasksLoading">
      <el-table-column prop="fileName" label="文件名" min-width="240" show-overflow-tooltip />
      <el-table-column label="大小" width="110" align="right">
        <template #default="{ row }">
          <span class="tabular-nums">{{ formatByteSize(row.size) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="转存用户" min-width="120" show-overflow-tooltip>
        <template #default="{ row }">
          <span v-if="row.userId && row.username">{{ row.username }}</span>
          <span v-else class="text-gray-400">{{ row.userId ? '用户已删除' : '—' }}</span>
        </template>
      </el-table-column>
      <el-table-column prop="sourceAccountAlias" label="源账号" min-width="120" show-overflow-tooltip />
      <el-table-column prop="playbackAccountAlias" label="播放账号" min-width="120" show-overflow-tooltip />
      <el-table-column label="状态" width="110">
        <template #default="{ row }">
          <span
            class="inline-flex rounded-full border px-2.5 py-0.5 text-xs font-medium"
            :class="statusMeta[row.status as P115TransferTaskStatus]?.className ?? 'border-gray-200 bg-gray-50 text-gray-600'"
          >
            {{ statusMeta[row.status as P115TransferTaskStatus]?.label ?? row.status }}
          </span>
        </template>
      </el-table-column>
      <el-table-column prop="attemptCount" label="尝试次数" width="96" align="right" />
      <el-table-column label="错误码" min-width="150" show-overflow-tooltip>
        <template #default="{ row }">
          <code v-if="row.lastErrorCode" class="font-mono text-xs text-red-600">{{ row.lastErrorCode }}</code>
          <span v-else class="text-gray-400">-</span>
        </template>
      </el-table-column>
      <el-table-column label="开始时间" width="160">
        <template #default="{ row }">{{ formatDateTime(row.startedAt) }}</template>
      </el-table-column>
      <el-table-column label="完成时间" width="160">
        <template #default="{ row }">{{ formatDateTime(row.completedAt) }}</template>
      </el-table-column>
      <el-table-column label="最近访问" width="160">
        <template #default="{ row }">{{ formatDateTime(row.lastAccessedAt) }}</template>
      </el-table-column>

      <template #pagination>
        <el-pagination
          :current-page="page"
          :page-size="pageSize"
          :total="total"
          :page-sizes="[20, 50, 100]"
          layout="total, sizes, prev, pager, next, jumper"
          background
          @current-change="handlePageChange"
          @size-change="handlePageSizeChange"
        />
      </template>
    </EmberTableCard>
  </div>
</template>
