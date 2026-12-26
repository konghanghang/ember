<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import { getMySubmissions, getSubmission, getSubmissions } from '@/api/resourceSubmissions'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberSearchInput from '@/components/ember/filters/EmberSearchInput.vue'
import EmberSelectField from '@/components/ember/filters/EmberSelectField.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { useAuthStore } from '@/store/auth'
import type { PersonalSubmissionPage, Submission, SubmissionStatus } from '@/types/api'
import { formatDateTimeInTimezone } from '@/utils/date'
import SubmitResourceDialog from './SubmitResourceDialog.vue'
import ReviewSubmissionDialog from './ReviewSubmissionDialog.vue'

const props = defineProps<{ review?: boolean }>()
const emit = defineEmits<{ points: [row: Submission] }>()
const auth = useAuthStore()
const allowed = computed(() => props.review ? auth.can('submission.review') : auth.isUser)
const mediaTypes = { movie: '电影', tv: '剧集', other: '其他' }
const statuses: Record<SubmissionStatus, string> = {
  pending: '待审核', transferring: '转存中', transfer_failed: '转存失败', needs_review: '待核对',
  awaiting_import: '待确认入库', rejected: '已驳回', approved: '已通过',
}
const memberLabels: Partial<typeof statuses> = {
  transferring: '审核中', transfer_failed: '审核中', needs_review: '审核中', awaiting_import: '资源整理中',
}
const keyword = ref('')
const status = ref<SubmissionStatus>()
const page = ref(1)
const pageSize = ref(20)
const rows = ref<Submission[]>([])
const total = ref(0)
const businessTimezone = ref('')
const quota = ref<Pick<PersonalSubmissionPage, 'enabled' | 'basePoints' | 'remaining' | 'dailyLimit'>>()
const maySubmit = computed(() => !props.review && auth.isUser && quota.value?.enabled && quota.value.remaining > 0)
const loading = ref(false)
const failed = ref(false)
const composing = ref(false)
const opening = ref('')
const detail = ref<Submission>()
let revision = 0

/** 运营不能审核自己的投稿，即使旧列表还保留操作标识。 */
function mayReview(row: Submission) {
  return props.review && auth.can('submission.review') && row.canReview === true && !!auth.currentUserId && row.userId !== auth.currentUserId
}

/** 表格翻页、身份变更和重新筛选都使之前的列表和详情响应失效。 */
async function load() {
  const current = ++revision
  opening.value = ''
  if (!allowed.value) return
  loading.value = true
  failed.value = false
  try {
    const params = { page: page.value, pageSize: pageSize.value }
    const result = props.review
      ? await getSubmissions({ ...params, keyword: keyword.value.trim() || undefined, status: status.value || undefined })
      : await getMySubmissions(params)
    if (current !== revision) return
    rows.value = result.data
    total.value = result.total
    businessTimezone.value = result.businessTimezone
    if (!props.review && 'remaining' in result) {
      const { enabled, remaining, dailyLimit, basePoints } = result as PersonalSubmissionPage
      quota.value = { enabled, remaining, dailyLimit, basePoints }
    }
  } catch {
    if (current !== revision) return
    rows.value = []
    quota.value = undefined
    total.value = 0
    failed.value = true
  } finally {
    if (current === revision) loading.value = false
  }
}

/** 变更筛选或每页条数后从首屏重新查询。 */
function search() {
  page.value = 1
  void load()
}

/** 角色、账号与路由切换时销毁包含分享凭据的弹窗和草稿。 */
function reset() {
  keyword.value = ''
  status.value = undefined
  composing.value = false
  detail.value = undefined
  quota.value = undefined
  rows.value = []
  total.value = 0
  search()
}

watch([allowed, () => props.review, () => auth.currentUserId, () => auth.isAdmin, () => auth.token], reset, { immediate: true })
onBeforeUnmount(() => { revision++ })

/** 详情按需读取，加载期间翻页或被撤权时禁止回显。 */
async function openReview(row: Submission) {
  if (!mayReview(row) || loading.value || opening.value) return
  opening.value = row.id
  const current = revision
  try {
    const result = await getSubmission(row.id)
    if (current === revision && result.id === row.id && mayReview(result)) detail.value = result
  } catch {
    if (current === revision) void load()
  } finally {
    if (current === revision) opening.value = ''
  }
}

/** 审核后刷新当前筛选，已移出列表的最后一条回到上一页。 */
function reviewed() {
  detail.value = undefined
  if (rows.value.length === 1 && page.value > 1 && status.value) page.value--
  void load()
}
</script>

<template>
  <div v-if="allowed" class="space-y-6">
    <EmberPageHeaderCard hide-title :title="review ? '投稿管理' : '资源投稿'">
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">{{ total }} 条</span>
      </template>
      <template v-if="!review" #actions>
        <div class="flex flex-wrap items-center gap-3 text-sm">
          <span v-if="quota" class="text-gray-600">
            {{ quota.enabled ? `今日剩余 ${quota.remaining} / ${quota.dailyLimit} 次` : '投稿已关闭' }}
          </span>
          <button class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5" type="button"
            :disabled="loading" @click="load">刷新</button>
          <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold disabled:opacity-50"
            :disabled="loading || !maySubmit" @click="composing = true">新建投稿</button>
        </div>
      </template>
      <EmberFilterPanel v-if="review" content-class="grid grid-cols-1 gap-3 md:grid-cols-2">
        <EmberSearchInput data-test="keyword" v-model="keyword" :icon="Search" label="关键词" placeholder="搜索资源名称或投稿人" @enter="search" />
        <EmberSelectField data-test="status" v-model="status" label="投稿状态" placeholder="全部状态" clearable>
          <el-option v-for="(label, value) in statuses" :key="value" :value="value" :label="label" />
        </EmberSelectField>
        <template #actions>
          <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm" @click="reset">重置</button>
          <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold" @click="search">查询</button>
        </template>
      </EmberFilterPanel>
    </EmberPageHeaderCard>

    <EmberTableCard :data="rows" :loading="loading" row-key="id" :empty-text="failed ? '加载失败，请重试' : '暂无投稿'">
      <el-table-column label="资源名称" min-width="190">
        <template #default="{ row }: { row: Submission }">
          <p class="break-words font-medium">{{ row.title }}</p>
          <p class="text-xs text-gray-500">{{ mediaTypes[row.mediaType] }} <span v-if="row.tmdbId">· TMDB {{ row.tmdbId }}</span></p>
          <span v-if="review && row.duplicateTmdb" class="text-xs text-amber-700">已有同 TMDB 投稿或求片</span>
        </template>
      </el-table-column>
      <el-table-column v-if="review" prop="username" label="投稿人" min-width="110" />
      <el-table-column label="来源" width="100">
        <template #default="{ row }">{{ row.source === 'telegram' ? 'Telegram' : 'Web' }}</template>
      </el-table-column>
      <el-table-column label="状态" min-width="145">
        <template #default="{ row }: { row: Submission }">
          <span :class="{ 'text-red-600': row.status === 'rejected' || (review && row.status === 'transfer_failed') }">
            {{ review ? statuses[row.status] : memberLabels[row.status] ?? statuses[row.status] }}
          </span>
          <p v-if="row.status === 'rejected'" class="break-words text-xs text-gray-500">{{ row.reviewNote }}</p>
          <div v-else-if="row.status === 'approved'" class="text-xs text-gray-600">
            <p>获得 {{ row.awardedPoints }} 积分</p>
            <p v-if="row.bonusPoints">其中额外奖励 {{ row.bonusPoints }}</p>
          </div>
          <p v-else class="text-xs text-gray-500">审核通过后获得 {{ row.basePoints }} 积分</p>
        </template>
      </el-table-column>
      <el-table-column label="投稿时间" min-width="150">
        <template #default="{ row }">{{ formatDateTimeInTimezone(row.createdAt, businessTimezone) }}</template>
      </el-table-column>
      <el-table-column v-if="review" label="操作" width="150" fixed="right">
        <template #default="{ row }">
          <button v-if="mayReview(row)" type="button" class="cursor-pointer py-1 text-sm font-medium text-ember"
            :disabled="!!opening || loading" @click="openReview(row)">{{ opening === row.id ? '读取中' : '查看详情' }}</button>
          <button v-if="mayReview(row)" class="ml-3 cursor-pointer py-1 text-sm font-medium text-ember" type="button"
            @click="emit('points', row)">积分</button>
          <span v-else class="text-gray-400">{{ row.userId === auth.currentUserId ? '本人投稿' : '—' }}</span>
        </template>
      </el-table-column>
      <template #pagination>
        <el-pagination v-model:current-page="page" v-model:page-size="pageSize" background :total="total" :page-sizes="[10, 20, 50, 100]"
          layout="total, sizes, prev, pager, next" @size-change="search" @current-change="load" />
      </template>
    </EmberTableCard>

    <SubmitResourceDialog v-if="composing && maySubmit && quota" :base-points="quota.basePoints" :refreshing="loading"
      @close="composing = false" @submitted="composing = false; search()" @refresh="load" />
    <ReviewSubmissionDialog v-if="detail && mayReview(detail)" :submission="detail"
      @close="detail = undefined" @refresh="reviewed" />
  </div>
</template>
