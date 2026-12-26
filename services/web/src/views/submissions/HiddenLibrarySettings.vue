<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { getAdminMediaLibraries } from '@/api/admin'
import { getHiddenLibraries, saveHiddenLibrary } from '@/api/hiddenLibraries'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { isConflictError } from '@/utils/api-error'
import { useAuthStore } from '@/store/auth'
import type { ManagedHiddenLibrary, MediaLibraryOption } from '@/types/api'

const auth = useAuthStore()
const allowed = computed(() => auth.isAdmin && !!auth.currentUserId)
const list = ref<Awaited<ReturnType<typeof getHiddenLibraries>>>()
const loading = ref(false)
const selecting = ref(false)
const saving = ref(false)
const options = ref<MediaLibraryOption[]>([])
const draft = ref<{
  original?: ManagedHiddenLibrary; libraryName: string; libraryIds: string[]; pointsPerMonth?: number
  sortOrder: number; description: string; enabled: boolean
}>()
const confirmed = ref(false)
const changes = computed(() => {
  const form = draft.value
  if (!form?.original) return
  const before = new Set(form.original.members.map(member => member.libraryId))
  const after = new Set(form.libraryIds)
  const added = options.value.filter(item => after.has(item.id) && !before.has(item.id)).map(item => item.name)
  const removed = form.original.members.filter(item => !after.has(item.libraryId)).map(item => item.libraryName)
  if (added.length || removed.length) return { added, removed, count: form.original.activeCount ?? 0 }
})
// 每次调整成员都需要重新确认当前差异。
watch(changes, () => { confirmed.value = false })
let revision = 0
onBeforeUnmount(() => { revision++ })

/** 切换账号或刷新后丢弃旧配置和候选库。 */
async function load() {
  const current = ++revision
  list.value = undefined
  draft.value = undefined
  options.value = []
  saving.value = selecting.value = false
  if (!allowed.value) return
  loading.value = true
  try {
    const result = await getHiddenLibraries()
    if (current === revision) list.value = result
  } catch {
    // 请求层显示错误，空表保留手动重试入口。
  } finally {
    if (current === revision) loading.value = false
  }
}

watch([allowed, () => auth.token, () => auth.currentUserId], load, { immediate: true })

/** 各包可重叠，按本次 Emby 目录提供有效候选库。 */
async function edit(row?: ManagedHiddenLibrary) {
  if (!allowed.value || !list.value || selecting.value || draft.value) return
  const current = revision
  selecting.value = true
  try {
    const { data } = await getAdminMediaLibraries()
    if (current !== revision) return
    options.value = data.filter(item => item.id && item.type.toLowerCase() !== 'boxsets')
    if (!row && !options.value.length) return ElMessage.warning('暂无可添加的资料库')
    draft.value = {
      original: row, libraryName: row?.libraryName ?? '', pointsPerMonth: row?.pointsPerMonth,
      libraryIds: row?.members.map(member => member.libraryId) ?? [],
      description: row?.description ?? '', enabled: row?.enabled ?? true, sortOrder: row?.sortOrder ?? 0,
    }
  } catch {
    // 候选库读取失败时不开放新建。
  } finally {
    if (current === revision) selecting.value = false
  }
}

/** 仅成员变更提交确认时的人数。配置版本或授权人数冲突后必须重新打开核对。 */
async function save() {
  const form = draft.value
  if (!allowed.value || !form || saving.value) return
  const libraryName = form.libraryName.trim()
  if (!libraryName || libraryName.length > 200) return ElMessage.warning('请填写兑换包名称')
  const libraryIds = [...new Set(form.libraryIds)]
  if (!libraryIds.length) return ElMessage.warning('请选择资料库')
  const available = new Set(options.value.map(option => option.id))
  if ((form.enabled || changes.value || !form.original) && libraryIds.some(id => !available.has(id))) {
    return ElMessage.warning('请移除不可用的资料库')
  }
  if (changes.value && !confirmed.value) return ElMessage.warning('请确认资料库变更')
  const pointsPerMonth = Number(form.pointsPerMonth)
  const sortOrder = Number(form.sortOrder)
  if (!Number.isInteger(pointsPerMonth) || pointsPerMonth < 1 || pointsPerMonth > 1000000 ||
      !Number.isInteger(sortOrder) || sortOrder < 0 || sortOrder > 1000000) return ElMessage.warning('请检查兑换积分和排序')
  const current = revision
  saving.value = true
  try {
    await saveHiddenLibrary(form.original?.libraryId, {
      libraryName, libraryIds, configVersion: form.original?.configVersion ?? 0,
      ...(changes.value ? { confirmedActiveCount: changes.value.count } : {}),
      pointsPerMonth, sortOrder, enabled: form.enabled, description: form.description.trim(),
    })
    if (current !== revision) return
    ElMessage.success(changes.value ? '配置已保存，可在兑换包授权中查看同步状态' : '兑换包配置已保存')
    await load()
  } catch (error) {
    if (current !== revision) return
    const status = (error as { response?: { status?: number } })?.response?.status
    // 新建没有可重放的包 ID，结果未知时先刷新，防止再次创建。
    if (isConflictError(error) || (!form.original && (!status || status >= 500))) await load()
  } finally {
    if (current === revision) saving.value = false
  }
}
</script>

<template>
  <div v-if="allowed" class="space-y-5">
    <EmberPageHeaderCard hide-title title="兑换包管理">
      <template #titleSuffix>
        <span v-if="list" class="text-sm text-gray-600">共 {{ list.data.length }} 个兑换包 · 每期 {{ list.durationDays }} 天</span>
      </template>
      <template #actions>
        <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm" :disabled="loading || selecting || saving" @click="load">刷新</button>
        <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:opacity-50" :disabled="!list || selecting || saving" @click="edit()">{{ selecting ? '读取中' : '新增兑换包' }}</button>
      </template>
    </EmberPageHeaderCard>
    <EmberTableCard :loading="loading" :data="list?.data ?? []" row-key="libraryId" :empty-text="list ? '暂无兑换包' : '加载失败，请刷新重试'">
      <el-table-column label="兑换包" min-width="220">
        <template #default="{ row }: { row: ManagedHiddenLibrary }">
          <p class="break-all font-medium">{{ row.libraryName }}</p>
          <p class="break-all text-sm">{{ row.members.map(item => item.libraryName).join('、') }}</p>
          <p class="break-words text-xs text-gray-500">{{ row.description }}</p>
        </template>
      </el-table-column>
      <el-table-column prop="pointsPerMonth" label="每期积分" width="110" />
      <el-table-column label="有效授权" width="110"><template #default="{ row }">{{ row.activeCount ?? 0 }}</template></el-table-column>
      <el-table-column prop="sortOrder" label="排序" width="90" />
      <el-table-column label="状态" min-width="130">
        <template #default="{ row }">
          <span :class="row.enabled && !row.unavailable ? 'text-green-700' : 'text-gray-500'">{{ row.enabled ? '开放兑换' : '暂停兑换' }}</span>
          <p v-if="row.unavailable" class="text-xs text-amber-700">含不可用资料库</p>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="90" fixed="right">
        <template #default="{ row }"><button type="button" class="cursor-pointer text-ember" :disabled="selecting || saving" @click="edit(row)">编辑</button></template>
      </el-table-column>
    </EmberTableCard>

    <EmberFormDialog v-if="draft" :model-value="true" :title="draft.original ? '编辑兑换包' : '新增兑换包'" width="520px"
      :close-on-click-modal="false" :show-close="!saving" :close-on-press-escape="!saving" @update:model-value="!saving && (draft = undefined)">
      <el-form label-position="top" :disabled="saving" @submit.prevent="save">
        <el-form-item label="兑换包名称" required>
          <el-input v-model="draft.libraryName" data-test="package-name" maxlength="200" class="input-ember" />
        </el-form-item>
        <el-form-item label="包含资料库" required>
          <el-select v-model="draft.libraryIds" data-test="library-id" multiple filterable clearable placeholder="请选择资料库" class="form-select w-full">
            <el-option v-for="item in options" :key="item.id" :value="item.id" :label="item.name" />
          </el-select>
        </el-form-item>
        <div v-if="changes" class="mb-4 space-y-2 break-all rounded-xl bg-amber-50 p-3 text-sm text-amber-900">
          <p v-if="changes.added.length">新增 {{ changes.added.join('、') }}</p>
          <p v-if="changes.removed.length">移除 {{ changes.removed.join('、') }}</p>
          <label class="flex cursor-pointer items-center gap-2">
            <input v-model="confirmed" type="checkbox" data-test="confirm-change" class="accent-ember" :disabled="saving" />
            确认变更，立即影响 {{ changes.count }} 人，到期时间不变
          </label>
        </div>
        <div class="grid gap-x-4 sm:grid-cols-2">
          <el-form-item :label="'每期积分（' + list?.durationDays + ' 天）'" required>
            <el-input-number v-model="draft.pointsPerMonth" data-test="price" class="form-number w-full" :min="1" :max="1000000" :precision="0" controls-position="right" />
          </el-form-item>
          <el-form-item label="排序">
            <el-input-number v-model="draft.sortOrder" class="form-number w-full" :min="0" :max="1000000" :precision="0" controls-position="right" />
          </el-form-item>
        </div>
        <el-form-item label="说明"><el-input v-model="draft.description" class="input-ember" type="textarea" maxlength="500" show-word-limit :rows="3" /></el-form-item>
        <el-form-item label="开放兑换"><el-switch v-model="draft.enabled" /></el-form-item>
      </el-form>
      <template #footer>
        <div class="flex justify-end gap-3 text-sm">
          <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5" :disabled="saving" @click="draft = undefined">取消</button>
          <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold" :disabled="saving || (!!changes && !confirmed)" @click="save">保存配置</button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>
