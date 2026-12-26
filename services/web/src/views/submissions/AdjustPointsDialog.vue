<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { adjustMemberPoints } from '@/api/resourceSubmissions'
import { useAuthStore } from '@/store/auth'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import type { PointAdjustment } from '@/types/api'

const props = defineProps<{ member: { id: string; username: string }; balance?: number; refreshing: boolean; pending?: PointAdjustment }>()
const emit = defineEmits<{ close: []; saved: []; rejected: []; refresh: []; pending: [body: PointAdjustment] }>()
const auth = useAuthStore()
const deltaText = ref(String(props.pending?.delta ?? ''))
const reason = ref(props.pending?.reason ?? '')
const saving = ref(false)
const delta = computed(() => Number(deltaText.value.trim()))
const valid = computed(() => !!props.pending || !props.refreshing && props.balance !== undefined && /^[+-]?\d+$/.test(deltaText.value.trim()) && delta.value !== 0 &&
  Math.abs(delta.value) <= 1_000_000 && props.balance + delta.value >= 0 && !!reason.value.trim())
let active = true
onBeforeUnmount(() => { active = false })

/** 网络结果未知时锁定这次输入，重试原请求不会再次增减余额。 */
async function submit() {
  if (!active || !auth.isAdmin || saving.value || !valid.value || props.member.id === auth.currentUserId) return
  const body = props.pending ?? {
    delta: delta.value, reason: reason.value.trim(),
    idempotencyKey: Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join(''),
  }
  saving.value = true
  try {
    await adjustMemberPoints(props.member.id, body)
    if (!active) return
    ElMessage.success('积分已调整')
    emit('saved')
  } catch (error) {
    if (!active) return
    const { status, data } = (error as { response?: { status?: number; data?: { code?: string } } })?.response ?? {}
    // 仅明确未入账时释放原请求，幂等键冲突仍需核对。
    if ((status === 400 && data?.code === 'invalid_adjustment') ||
        (status === 409 && data?.code === 'point_balance_out_of_range')) {
      emit('rejected')
    } else if (!status || status >= 500) {
      emit('pending', body)
    }
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <EmberFormDialog :model-value="true" title="调整积分" :close-on-click-modal="false"
    :show-close="!saving" :close-on-press-escape="!saving" @update:model-value="emit('close')">
    <div class="mb-4 break-all rounded-xl bg-gray-50 px-4 py-3 text-sm">
      <strong>{{ member.username }}</strong> ·
      <span v-if="refreshing">余额刷新中</span>
      <span v-else-if="balance !== undefined">当前余额 {{ balance }} 积分</span>
      <button v-else type="button" class="cursor-pointer text-ember" @click="emit('refresh')">刷新余额</button>
    </div>
    <el-form label-position="top" :disabled="saving || !!pending" @submit.prevent>
      <el-form-item label="变动积分" required>
        <el-input v-model="deltaText" data-test="delta" class="input-ember" placeholder="正数增加，负数扣减，单次最多 1000000" />
      </el-form-item>
      <el-form-item label="调账原因" required>
        <el-input v-model="reason" data-test="reason" class="input-ember" type="textarea" :rows="3" :maxlength="500" />
      </el-form-item>
      <p v-if="pending" class="text-sm text-amber-700">上次调账结果未知，请重试原请求或关闭后核对流水。</p>
      <p v-else-if="valid && balance !== undefined" class="text-sm text-gray-600">预计调整后余额 {{ balance + delta }} 积分</p>
      <p v-else-if="!refreshing && balance !== undefined && balance + delta < 0" class="text-sm text-red-600">扣减积分不能超过当前余额</p>
    </el-form>
    <template #footer>
      <div class="flex justify-end gap-3 text-sm">
        <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5"
          :disabled="saving" @click="emit('close')">取消</button>
        <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold disabled:opacity-50"
          data-test="save-points" :disabled="saving || !valid" @click="submit">{{ pending ? '重试调账' : '确认调整' }}</button>
      </div>
    </template>
  </EmberFormDialog>
</template>
