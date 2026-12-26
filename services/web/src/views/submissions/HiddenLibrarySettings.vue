<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { getAdminMediaLibraries } from '@/api/admin'
import { getHiddenLibraries, saveHiddenLibrary } from '@/api/hiddenLibraries'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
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
  libraryId: string; libraryName?: string; pointsPerMonth?: number
  sortOrder: number; description: string; enabled: boolean
}>()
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

/** 编辑只允许变更本库配置，新增才向 Emby 读取候选库。 */
async function edit(row?: ManagedHiddenLibrary) {
  if (!allowed.value || !list.value || selecting.value || draft.value) return
  if (row) {
    draft.value = { ...row }
    return
  }
  const current = revision
  selecting.value = true
  try {
    const { data } = await getAdminMediaLibraries()
    if (current !== revision) return
    const existing = new Set(list.value.data.map(item => item.libraryId))
    options.value = data.filter(item => item.id && item.type.toLowerCase() !== 'boxsets' && !existing.has(item.id))
    if (!options.value.length) return ElMessage.warning('暂无可添加的媒体库')
    draft.value = { libraryId: '', sortOrder: 0, description: '', enabled: true }
  } catch {
    // 候选库读取失败时不开放新建。
  } finally {
    if (current === revision) selecting.value = false
  }
}

/** 仅发送可配置字段，媒体库与授权人数由服务端维护。 */
async function save() {
  const form = draft.value
  if (!allowed.value || !form || saving.value) return
  if (!form.libraryName && !options.value.some(option => option.id === form.libraryId)) return ElMessage.warning('请选择媒体库')
  const pointsPerMonth = Number(form.pointsPerMonth)
  const sortOrder = Number(form.sortOrder)
  if (!Number.isInteger(pointsPerMonth) || pointsPerMonth < 1 || pointsPerMonth > 1000000 ||
      !Number.isInteger(sortOrder) || sortOrder < 0 || sortOrder > 1000000) return ElMessage.warning('请检查兑换积分和排序')
  const current = revision
  saving.value = true
  try {
    await saveHiddenLibrary(form.libraryId, { pointsPerMonth, sortOrder, enabled: form.enabled, description: form.description.trim() })
    if (current !== revision) return
    ElMessage.success('隐藏库配置已保存')
    await load()
  } catch {
    // 保留输入以便修正。
  } finally {
    if (current === revision) saving.value = false
  }
}
</script>

<template>
  <div v-if="allowed" class="space-y-5">
    <EmberPageHeaderCard hide-title title="隐藏库管理">
      <template #titleSuffix>
        <span v-if="list" class="text-sm text-gray-600">共 {{ list.data.length }} 个隐藏库 · 每期 {{ list.durationDays }} 天</span>
      </template>
      <template #actions>
        <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm" :disabled="loading || selecting || saving" @click="load">刷新</button>
        <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:opacity-50" :disabled="!list || selecting || saving" @click="edit()">{{ selecting ? '读取中' : '新增隐藏库' }}</button>
      </template>
    </EmberPageHeaderCard>
    <EmberTableCard :loading="loading" :data="list?.data ?? []" row-key="libraryId" :empty-text="list ? '暂无隐藏库' : '加载失败，请刷新重试'">
      <el-table-column label="媒体库" min-width="180">
        <template #default="{ row }">
          <p class="break-all font-medium">{{ row.libraryName }}</p>
          <p class="break-words text-xs text-gray-500">{{ row.description }}</p>
        </template>
      </el-table-column>
      <el-table-column prop="pointsPerMonth" label="每期积分" width="110" />
      <el-table-column label="有效授权" width="110"><template #default="{ row }">{{ row.activeCount ?? 0 }}</template></el-table-column>
      <el-table-column prop="sortOrder" label="排序" width="90" />
      <el-table-column label="状态" min-width="130">
        <template #default="{ row }">
          <span :class="row.enabled && !row.unavailable ? 'text-green-700' : 'text-gray-500'">{{ row.enabled ? '开放兑换' : '暂停兑换' }}</span>
          <p v-if="row.unavailable" class="text-xs text-amber-700">媒体库不可用</p>
        </template>
      </el-table-column>
      <el-table-column label="操作" width="90" fixed="right">
        <template #default="{ row }"><button type="button" class="cursor-pointer text-ember" :disabled="selecting || saving" @click="edit(row)">编辑</button></template>
      </el-table-column>
    </EmberTableCard>

    <EmberFormDialog v-if="draft" :model-value="true" :title="draft.libraryName ? '编辑隐藏库' : '新增隐藏库'" width="520px"
      :close-on-click-modal="false" :show-close="!saving" :close-on-press-escape="!saving" @update:model-value="!saving && (draft = undefined)">
      <el-form label-position="top" :disabled="saving" @submit.prevent="save">
        <el-form-item label="媒体库" required>
          <strong v-if="draft.libraryName" class="break-all">{{ draft.libraryName }}</strong>
          <el-select v-else v-model="draft.libraryId" data-test="library-id" filterable placeholder="请选择媒体库" class="form-select w-full">
            <el-option v-for="item in options" :key="item.id" :value="item.id" :label="item.name" />
          </el-select>
        </el-form-item>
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
          <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold" :disabled="saving" @click="save">保存配置</button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>
