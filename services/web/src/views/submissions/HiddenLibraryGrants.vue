<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Search } from '@element-plus/icons-vue'
import { getHiddenLibraries, getLibraryGrants, revokeLibraryGrant } from '@/api/hiddenLibraries'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberSearchInput from '@/components/ember/filters/EmberSearchInput.vue'
import EmberSelectField from '@/components/ember/filters/EmberSelectField.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { useAuthStore } from '@/store/auth'
import type { LibraryGrant, LibraryGrantPage, LibraryGrantStatus, ManagedHiddenLibrary } from '@/types/api'
import { formatDateTimeInTimezone } from '@/utils/date'
import { librarySyncLabel } from './librarySync'

const auth = useAuthStore()
const allowed = computed(() => auth.isAdmin && !!auth.currentUserId)
const labels = { active: '有效', expired: '已过期', revoked: '已撤销' }
const libraries = ref<ManagedHiddenLibrary[]>([])
const result = ref<LibraryGrantPage>()
const username = ref('')
const libraryId = ref('')
const status = ref<LibraryGrantStatus>()
const page = ref(1)
const pageSize = ref(10)
const loading = ref(false)
const saving = ref(false)
const target = ref<LibraryGrant>()
const reason = ref('')
let revision = 0
let session = 0
onBeforeUnmount(() => { revision++; session++ })

/** 按最近一次查询更新列表，失败时清空旧的可操作记录。 */
async function load() {
  if (!allowed.value || saving.value) return
  const current = ++revision
  loading.value = true
  target.value = undefined
  try {
    const response = await getLibraryGrants({
      page: page.value, pageSize: pageSize.value, username: username.value.trim() || undefined,
      libraryId: libraryId.value || undefined, status: status.value || undefined,
    })
    if (current === revision) result.value = response
  } catch {
    if (current === revision) result.value = undefined
  } finally {
    if (current === revision) loading.value = false
  }
}

/** 过滤条件和每页数量变化统一回到首页。 */
function search() {
  page.value = 1
  void load()
}

/** 恢复无筛选记录。 */
function reset() {
  username.value = libraryId.value = ''
  status.value = undefined
  search()
}

/** 权限或账号变化时失效所有查询和撤销对话框。 */
async function start() {
  const current = ++session
  revision++
  target.value = result.value = undefined
  saving.value = false
  reason.value = ''
  libraries.value = []
  reset()
  if (!allowed.value) return
  try {
    const { data } = await getHiddenLibraries()
    if (current === session) libraries.value = data
  } catch {
    // 库筛选不可用时仍允许按用户和状态查询。
  }
}

watch([allowed, () => auth.token, () => auth.currentUserId], start, { immediate: true })

/** 仅允许对当前有效授权发起撤销。 */
function open(row: LibraryGrant) {
  if (!allowed.value || saving.value || loading.value || row.status !== 'active') return
  reason.value = ''
  target.value = row
}

/** 提交确认时的版本，冲突或超时后重查，不能自动撤销刚续期的授权。 */
async function revoke() {
  const grant = target.value
  if (!allowed.value || !grant || !reason.value.trim() || saving.value) return
  const current = revision
  saving.value = true
  try {
    const receipt = await revokeLibraryGrant(grant.id, grant.version, reason.value.trim())
    if (current !== revision) return
    const message = '授权已撤销，' + librarySyncLabel(receipt.syncStatus)
    if (receipt.syncStatus === 'synced') ElMessage.success(message)
    else ElMessage.warning(message)
  } catch {
    // 请求层提示失败，保留服务端实际生效的授权。
  } finally {
    if (current === revision) {
      saving.value = false
      await load()
    }
  }
}
</script>

<template>
  <div v-if="allowed" class="space-y-5">
    <EmberPageHeaderCard hide-title title="兑换包授权">
      <EmberFilterPanel content-class="grid grid-cols-1 gap-3 md:grid-cols-3">
        <EmberSearchInput v-model="username" data-test="username" :icon="Search" label="用户名" placeholder="搜索用户名" @enter="search" />
        <EmberSelectField v-model="libraryId" label="兑换包" placeholder="全部兑换包" filterable clearable>
          <el-option v-for="lib in libraries" :key="lib.libraryId" :label="lib.libraryName" :value="lib.libraryId" />
        </EmberSelectField>
        <EmberSelectField v-model="status" label="授权状态" placeholder="全部状态" clearable>
          <el-option v-for="(label, value) in labels" :key="value" :label="label" :value="value" />
        </EmberSelectField>
        <template #actions>
          <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm" @click="reset">重置</button>
          <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold" @click="search">查询</button>
        </template>
      </EmberFilterPanel>
    </EmberPageHeaderCard>
    <EmberTableCard :loading="loading" :data="result?.data ?? []" row-key="id" :empty-text="result ? '暂无兑换包授权' : '加载失败，请重试'">
      <el-table-column prop="username" label="用户名" min-width="130" />
      <el-table-column prop="libraryName" label="兑换包" min-width="150" />
      <el-table-column label="授权状态" min-width="130">
        <template #default="{ row }: { row: LibraryGrant }">
          {{ labels[row.status] }}
          <p v-if="row.revokeReason" class="break-all text-xs text-gray-500">{{ row.revokeReason }}</p>
        </template>
      </el-table-column>
      <el-table-column label="到期时间" width="180">
        <template #default="{ row }">{{ result && formatDateTimeInTimezone(row.expiresAt, result.businessTimezone) }}</template>
      </el-table-column>
      <el-table-column label="同步状态" min-width="170">
        <template #default="{ row }">{{ librarySyncLabel(row.syncStatus) }}</template>
      </el-table-column>
      <el-table-column label="操作" fixed="right" width="110">
        <template #default="{ row }">
          <button v-if="row.status === 'active'" type="button" class="cursor-pointer text-red-600" :disabled="loading || saving" @click="open(row)">撤销授权</button>
        </template>
      </el-table-column>
      <template #pagination>
        <el-pagination v-model:current-page="page" v-model:page-size="pageSize" background layout="total, sizes, prev, pager, next"
          :total="result?.total ?? 0" :page-sizes="[10, 20, 50, 100]" @current-change="load" @size-change="search" />
      </template>
    </EmberTableCard>

    <EmberFormDialog v-if="target" :model-value="true" title="撤销授权" width="400px" :close-on-click-modal="false"
      :show-close="!saving" :close-on-press-escape="!saving" @update:model-value="!saving && (target = undefined)">
      <p class="mb-4 break-all text-sm text-gray-700">撤销 {{ target.username }} 的「{{ target.libraryName }}」授权，积分不退回。</p>
      <el-input v-model="reason" data-test="reason" type="textarea" class="input-ember" placeholder="请输入撤销原因" aria-label="撤销原因" :rows="3" maxlength="500" show-word-limit :disabled="saving" />
      <template #footer>
        <div class="flex justify-end gap-3 text-sm">
          <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5" :disabled="saving" @click="target = undefined">取消</button>
          <button type="button" data-test="revoke" class="cursor-pointer rounded-xl bg-red-600 px-4 py-2.5 font-semibold text-white disabled:opacity-50" :disabled="!reason.trim() || saving" @click="revoke">确认撤销</button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>
