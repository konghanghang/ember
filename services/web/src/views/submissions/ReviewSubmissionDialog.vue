<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { ElMessage } from 'element-plus'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import { approveSubmission, reconcileSubmission, rejectSubmission, transferSubmission } from '@/api/resourceSubmissions'
import { useAuthStore } from '@/store/auth'
import type { Submission, SubmissionActionResult } from '@/types/api'
import { formatGapCandidateSize } from '@/utils/format'

const props = defineProps<{ submission: Submission }>()
const emit = defineEmits<{ close: []; refresh: [] }>()
const auth = useAuthStore()
const row = props.submission
const items = row.items ?? []
const received = new Set(row.receivedIds)
const failed = new Set(row.failedIds)
const unknown = (row.selectedIds ?? []).filter(id => !received.has(id) && !failed.has(id))
const retry = row.status === 'transfer_failed'
const canReject = ['pending', 'transfer_failed', 'awaiting_import'].includes(row.status)
const rejecting = ref(false)
const bonusPoints = ref<number | undefined>(0)
const bonusLimit = row.bonusLimit ?? 0
const reviewNote = ref('')
const canApprove = computed(() => row.status === 'awaiting_import' && !!row.attemptId &&
  bonusPoints.value != null && Number.isInteger(bonusPoints.value) && bonusPoints.value >= 0 && bonusPoints.value <= bonusLimit)
const reason = ref('')
const evidence = ref('')
const conclusions = ref<Record<string, 'received' | 'failed'>>({})
const selected = ref(items.map(item => item.id))
const saving = ref(false)
let active = true
onBeforeUnmount(() => { active = false })

// 全选仅用于首次接收，重试只覆盖服务端已经确认失败的条目。
const allSelected = computed({
  get: () => items.length > 0 && selected.value.length === items.length,
  set: (all: boolean) => { selected.value = all ? items.map(item => item.id) : [] },
})
const transferIds = computed(() => retry ? [...failed] : selected.value)
const canReconcile = computed(() => !!row.attemptId && unknown.length > 0 && !!evidence.value.trim() &&
  unknown.every(id => !!conclusions.value[id]))

/** 保留原选择范围，避免将未选的文件误报为失败。 */
function progress(id: string) {
  if (received.has(id)) return '已接收'
  if (failed.has(id)) return '未接收'
  if (!row.selectedIds?.includes(id)) return '未选中'
  if (row.status === 'needs_review') return '待核对'
  return '已选中'
}

/** 按当前状态限制可提交的动作，转存结果以响应状态为准。 */
async function save(action: 'transfer' | 'reject' | 'reconcile' | 'approve') {
  if (!active || saving.value || !auth.can('submission.review') || !row.canReview || row.userId === auth.currentUserId) return
  saving.value = true
  try {
    let result: SubmissionActionResult
    if (action === 'approve') {
      if (!canApprove.value || bonusPoints.value === undefined) return
      result = await approveSubmission(row, bonusPoints.value, reviewNote.value.trim() || undefined)
    } else if (action === 'reject') {
      if (!canReject || !reason.value.trim()) return
      result = await rejectSubmission(row, reason.value.trim())
    } else if (action === 'reconcile') {
      if (row.status !== 'needs_review' || !canReconcile.value || !row.attemptId) return
      result = await reconcileSubmission(row.id, {
        attemptId: row.attemptId, evidence: evidence.value.trim(),
        receivedIds: unknown.filter(id => conclusions.value[id] === 'received'),
        failedIds: unknown.filter(id => conclusions.value[id] === 'failed'),
      })
    } else {
      if (!(row.status === 'pending' || retry) || !transferIds.value.length) return
      result = await transferSubmission(row, transferIds.value)
    }
    if (!active) return
    if (result.status === 'approved' && result.awardedPoints !== undefined) ElMessage.success(`入库已确认，已发放 ${result.awardedPoints} 积分`)
    else if (result.status === 'rejected') ElMessage.success('投稿已驳回')
    else if (result.status === 'awaiting_import') ElMessage.success('已接收，待确认入库')
    else if (result.status === 'transfer_failed') ElMessage.warning(result.transferError || '存在未接收的条目')
    else if (result.status === 'needs_review') ElMessage.warning('转存结果待核对')
    else ElMessage.warning('请刷新并核对最新状态')
    emit('refresh')
  } catch {
    // 写入可能已到达服务端，丢弃旧详情后重新获取权威状态。
    if (active) emit('refresh')
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <EmberFormDialog :model-value="true" title="投稿详情" width="680px" :close-on-click-modal="false"
    :show-close="!saving" :close-on-press-escape="!saving" @update:model-value="emit('close')">
    <div class="space-y-4 break-words text-sm text-gray-700">
      <div>
        <h3 class="font-semibold text-gray-900">{{ row.title }}</h3>
        <p class="mt-1 text-gray-500">{{ row.username }} <span v-if="row.tmdbId">· TMDB {{ row.tmdbId }}</span></p>
        <p v-if="row.duplicateTmdb" class="mt-1 text-amber-700">已有同 TMDB 投稿或求片</p>
        <p v-if="row.note" class="mt-2 whitespace-pre-wrap">{{ row.note }}</p>
      </div>
      <template v-if="rejecting">
        <el-form label-position="top" :disabled="saving">
          <el-form-item required label="驳回原因">
            <el-input v-model="reason" type="textarea" class="input-ember" data-test="reason" :maxlength="500" :rows="3" placeholder="原因将展示给投稿人" />
          </el-form-item>
        </el-form>
      </template>
      <template v-else>
        <div v-if="row.shareUrl || row.password" class="space-y-1 break-all rounded-xl bg-gray-50 p-3">
          <p v-if="row.shareUrl">分享链接 <span class="select-all">{{ row.shareUrl }}</span></p>
          <p v-if="row.password">提取码 <span class="select-all font-mono">{{ row.password }}</span></p>
        </div>
        <p v-if="row.transferError" class="text-amber-700">{{ row.transferError }}</p>
        <p v-if="row.status === 'rejected' && row.reviewNote">驳回原因 · {{ row.reviewNote }}</p>
        <fieldset :disabled="saving" class="overflow-hidden rounded-xl border border-gray-200">
          <label v-if="row.status === 'pending'" class="flex cursor-pointer items-center gap-2 bg-gray-50 px-3 py-2">
            <input v-model="allSelected" type="checkbox" class="cursor-pointer accent-ember"
              :indeterminate="selected.length > 0 && !allSelected" />
            全选（{{ selected.length }} / {{ items.length }}）
          </label>
          <p v-else class="bg-gray-50 px-3 py-2">分享内容 · {{ items.length }} 项</p>
          <ul class="max-h-64 divide-y divide-gray-100 overflow-y-auto">
            <li v-for="item in items" :key="item.id" class="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5">
              <label class="flex min-w-0 flex-1 items-center gap-2" :class="{ 'cursor-pointer': row.status === 'pending' }">
                <input v-if="row.status === 'pending'" v-model="selected" type="checkbox" :value="item.id" class="cursor-pointer accent-ember" />
                <span class="min-w-0 break-all">{{ item.name }}
                  <span class="block text-xs text-gray-500">{{ item.isDir ? '文件夹' : '文件' }} {{ formatGapCandidateSize(item.size) }}</span>
                </span>
              </label>
              <div v-if="row.status === 'needs_review' && unknown.includes(item.id)" class="flex gap-2">
                <label class="cursor-pointer"><input v-model="conclusions[item.id]" :name="item.id" type="radio" value="received" class="cursor-pointer accent-ember" /> 已接收</label>
                <label class="cursor-pointer"><input v-model="conclusions[item.id]" :name="item.id" type="radio" value="failed" class="cursor-pointer accent-ember" /> 未接收</label>
              </div>
              <span v-else-if="row.status !== 'pending'" class="text-xs text-gray-500">{{ progress(item.id) }}</span>
            </li>
          </ul>
        </fieldset>
        <el-form v-if="row.status === 'awaiting_import'" label-position="top" :disabled="saving">
          <div class="mb-4 flex flex-wrap justify-between gap-2 rounded-xl bg-gray-50 px-3 py-3">
            <span>基础积分 {{ row.basePoints }}</span>
            <strong v-if="canApprove">合计发放 {{ row.basePoints + (bonusPoints ?? 0) }} 积分</strong>
          </div>
          <el-form-item v-if="bonusLimit > 0" :label="`额外奖励（0 至 ${bonusLimit}）`">
            <el-input-number v-model="bonusPoints" data-test="bonus" class="form-number" :min="0" :max="bonusLimit" :precision="0" />
          </el-form-item>
          <el-form-item label="审核备注（选填）">
            <el-input v-model="reviewNote" data-test="review-note" class="input-ember" type="textarea" :rows="2" :maxlength="500" />
          </el-form-item>
          <p class="text-sm text-amber-700">请先核对实际入库结果，确认后将立即发放积分。</p>
        </el-form>
        <el-form v-if="row.status === 'needs_review'" label-position="top" :disabled="saving">
          <el-form-item required label="核对依据">
            <el-input v-model="evidence" class="input-ember" data-test="evidence" type="textarea" :rows="2" :maxlength="500" placeholder="按接收回执或整理记录核对，不含凭据" />
          </el-form-item>
        </el-form>
      </template>
    </div>
    <template #footer>
      <div class="flex flex-wrap justify-end gap-2 text-sm">
        <button v-if="canReject && !rejecting" type="button" class="mr-auto cursor-pointer rounded-xl border border-red-200 bg-red-50 px-4 py-2.5 text-red-600"
          :disabled="saving" @click="rejecting = true">驳回投稿</button>
        <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5"
          :disabled="saving" @click="rejecting ? rejecting = false : emit('close')">{{ rejecting ? '返回' : '取消' }}</button>
        <button v-if="rejecting" type="button" data-test="reject" class="cursor-pointer rounded-xl bg-red-600 px-4 py-2.5 text-white disabled:opacity-50"
          :disabled="saving || !reason.trim()" @click="save('reject')">确认驳回</button>
        <button v-else-if="row.status === 'awaiting_import'" type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold disabled:opacity-50"
          data-test="approve" :disabled="saving || !canApprove" @click="save('approve')">确认入库并发分</button>
        <button v-else-if="row.status === 'pending' || retry" type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold disabled:opacity-50"
          data-test="transfer" :disabled="saving || !transferIds.length" @click="save('transfer')">
          {{ saving ? '转存中' : retry ? '重试转存' : '确认转存' }}（{{ transferIds.length }}）
        </button>
        <button v-else-if="row.status === 'needs_review'" type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold disabled:opacity-50"
          data-test="reconcile" :disabled="saving || !canReconcile" @click="save('reconcile')">确认核对</button>
      </div>
    </template>
  </EmberFormDialog>
</template>
