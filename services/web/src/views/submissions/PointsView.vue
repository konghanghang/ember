<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { getUsers } from '@/api/admin'
import { getMemberPoints, getMyPoints } from '@/api/resourceSubmissions'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import { useAuthStore } from '@/store/auth'
import type { PointAdjustment, PointEntry, PointPage } from '@/types/api'
import { formatDateTimeInTimezone } from '@/utils/date'
import AdjustPointsDialog from './AdjustPointsDialog.vue'

type Member = { id: string; username: string }
const props = defineProps<{ review: boolean; initialMember?: Member }>()
const auth = useAuthStore()
const reasons = { submission_approved: '投稿奖励', admin_adjust: '人工调账', hidden_library_redeem: '积分兑换' }
const allowed = computed(() => props.review ? auth.can('submission.review') : auth.isUser)
const canSearch = computed(() => allowed.value && props.review && auth.can('user.read'))
const member = ref<Member>()
const options = ref<Member[]>([])
const searching = ref(false)
const account = ref<PointPage>()
const loading = ref(false)
const failed = ref(false)
const page = ref(1)
const pageSize = ref(20)
const adjusting = ref(false)
// 关闭弹窗和切换目标仍能按会员取回未确认的原始请求。
const unresolved = reactive(new Map<string, PointAdjustment>())
let requestID = 0
let searchID = 0
onBeforeUnmount(() => { requestID++; searchID++ })

/** 只从当前有权查看的会员里选取对象，清除搜索时丢弃未完成的旧请求。 */
async function findMembers(query: string) {
  const id = ++searchID
  options.value = []
  searching.value = false
  if (!canSearch.value || !query.trim()) return
  searching.value = true
  try {
    const result = await getUsers({ page: 1, pageSize: 20, search: query.trim() })
    if (id !== searchID || !canSearch.value) return
    options.value = result.data
      .filter(user => user.role === 'user' && user.id !== auth.currentUserId)
      .map(({ id, username }) => ({ id, username }))
  } catch {
    // 请求层提示错误，保留当前已选会员。
  } finally {
    if (id === searchID) searching.value = false
  }
}

/** 身份或目标变化立即清空上一人的余额和流水。 */
function selectMember(id?: string) {
  member.value = canSearch.value ? options.value.find(user => user.id === id) : undefined
  adjusting.value = false
  account.value = undefined
  firstPage()
}

/** 切换分页大小或调账完成后从首页展示最新记录。 */
function firstPage() {
  page.value = 1
  void load()
}

/** 个人流水只读本人接口。管理查询须明确选中其他会员，响应也要匹配目标。 */
async function load() {
  const current = ++requestID
  const target = props.review ? member.value?.id : auth.currentUserId
  failed.value = false
  loading.value = false
  if (!allowed.value || !target || (props.review && target === auth.currentUserId)) return
  loading.value = true
  try {
    const params = { page: page.value, pageSize: pageSize.value }
    const result = props.review ? await getMemberPoints(target, params) : await getMyPoints(params)
    if (current !== requestID || !allowed.value) return
    if (result.userId !== target) throw new Error('积分账户已变化')
    account.value = result
  } catch {
    if (current !== requestID) return
    failed.value = true
    account.value = undefined
  } finally {
    if (current === requestID) loading.value = false
  }
}

/** 核对中途退出也刷新首页，不能仅凭余额推断某笔交易已经执行。 */
function closeAdjustment(userId: string) {
  adjusting.value = false
  if (unresolved.has(userId)) firstPage()
}

watch([allowed, canSearch, () => props.review, () => auth.currentUserId, () => auth.token, () => auth.isAdmin], () => {
  searchID++
  unresolved.clear()
  searching.value = false
  options.value = []
  const initial = props.initialMember
  member.value = props.review && initial && initial.id !== auth.currentUserId ? initial : undefined
  adjusting.value = false
  account.value = undefined
  firstPage()
}, { immediate: true })
</script>

<template>
  <div v-if="allowed" class="space-y-6">
    <EmberPageHeaderCard hide-title :title="review ? '积分管理' : '积分明细'">
      <template #titleSuffix>
        <div class="flex flex-wrap items-center gap-4">
          <label v-if="canSearch" class="flex flex-wrap items-center gap-2 text-sm">
            <span>会员</span>
            <el-select :model-value="member?.id" :remote-method="findMembers" :loading="searching" filterable remote clearable
              class="form-select max-w-64" placeholder="输入用户名搜索" @update:model-value="selectMember">
              <el-option v-if="member && !options.some(o => o.id === member?.id)" :value="member.id" :label="member.username" />
              <el-option v-for="user in options" :key="user.id" :label="user.username" :value="user.id" />
            </el-select>
          </label>
          <span v-if="member" class="break-all font-semibold text-gray-700">{{ member.username }}</span>
          <span v-if="account" class="text-sm text-gray-600">可用积分
            <strong class="ml-1 text-2xl tabular-nums text-gray-900">{{ account.balance }}</strong>
          </span>
        </div>
      </template>
      <template v-if="!review || member" #actions>
        <div class="flex gap-3 text-sm">
          <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5"
            :disabled="loading" @click="load">刷新</button>
          <button v-if="auth.isAdmin && review && account" type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold"
            :disabled="loading" @click="adjusting = true">{{ member && unresolved.has(member.id) ? '核对上次调账' : '调整积分' }}</button>
        </div>
      </template>
    </EmberPageHeaderCard>

    <EmberEmptyStateCard v-if="review && !member" :title="canSearch ? '请选择会员' : '请从投稿审核中选择会员'" />
    <EmberTableCard v-else :data="account?.data ?? []" :loading="loading" row-key="id"
      :empty-text="failed ? '加载失败，请刷新重试' : '暂无积分记录'">
      <el-table-column label="时间" min-width="150">
        <template #default="{ row }: { row: PointEntry }">{{ formatDateTimeInTimezone(row.createdAt, account?.businessTimezone ?? '') }}</template>
      </el-table-column>
      <el-table-column label="来源" min-width="126">
        <template #default="{ row }: { row: PointEntry }">{{ reasons[row.reasonType] }}</template>
      </el-table-column>
      <el-table-column label="变动" min-width="140">
        <template #default="{ row }: { row: PointEntry }">
          <span class="font-semibold tabular-nums" :class="row.delta > 0 ? 'text-emerald-700' : 'text-red-600'">{{ row.delta > 0 ? '+' : '' }}{{ row.delta }}</span>
          <p v-if="row.bonusPoints" class="text-xs text-gray-500">其中额外奖励 {{ row.bonusPoints }}</p>
        </template>
      </el-table-column>
      <el-table-column label="变动后余额" prop="balanceAfter" width="104" />
      <el-table-column label="关联记录" min-width="180">
        <template #default="{ row }: { row: PointEntry }">
          <div v-if="row.redemption" class="break-all text-xs">
            <strong>{{ row.redemption.libraryName }}</strong>
            <p v-if="row.redemption.members?.length">{{ row.redemption.members.map(item => item.libraryName).join('、') }}</p>
            <p class="text-gray-500">{{ row.redemption.durationDays }} 天 · 至 {{ formatDateTimeInTimezone(row.redemption.expiresAt, account?.businessTimezone ?? '') }}</p>
          </div>
          <span class="break-all text-xs">{{ row.refId || '—' }}</span>
        </template>
      </el-table-column>
      <el-table-column v-if="review" label="流水 ID" min-width="180" prop="id" />
      <template #pagination>
        <el-pagination v-model:current-page="page" v-model:page-size="pageSize" background :total="account?.total ?? 0"
          :page-sizes="[10, 20, 50, 100]" layout="total, sizes, prev, pager, next" @size-change="firstPage" @current-change="load" />
      </template>
    </EmberTableCard>
    <AdjustPointsDialog v-if="adjusting && auth.isAdmin && review && member" :member="member" :balance="account?.balance" :refreshing="loading"
      :pending="unresolved.get(member.id)" @pending="unresolved.set(member.id, $event)"
      @rejected="unresolved.delete(member.id); firstPage()" @refresh="firstPage"
      @close="closeAdjustment(member.id)" @saved="unresolved.delete(member.id); adjusting = false; firstPage()" />
  </div>
</template>
