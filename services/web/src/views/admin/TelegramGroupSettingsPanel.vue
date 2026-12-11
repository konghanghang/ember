<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessageBox } from 'element-plus'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { RefreshRight } from '@element-plus/icons-vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import { useAuthStore } from '@/store/auth'
import AdminConfigItemField from './AdminConfigItemField.vue'
import { buildTelegramGroupSettingsSections, isDependentConfigDimmed } from './settings-center.layout'
import { useAdminConfigEditor, type AdminConfigSaveScope } from './useAdminConfigEditor'

const authStore = useAuthStore()
const loading = ref(false)
const {
  configs,
  draftValues,
  savingScopes,
  clearingItems,
  isItemDirty,
  dirtyItemsOf,
  fetchConfigs,
  saveScope,
  resetScope,
  clearSensitiveItem
} = useAdminConfigEditor()

const sections = computed(() => buildTelegramGroupSettingsSections(configs.value))

const scope = computed<AdminConfigSaveScope>(() => ({
  key: 'telegram-group-settings',
  label: '入群设置',
  items: sections.value.flatMap(section => section.items)
}))

const dirtyCount = computed(() => dirtyItemsOf(scope.value.items).length)
const saving = computed(() => Boolean(savingScopes.value[scope.value.key]))

const loadConfigs = async () => {
  loading.value = true
  try {
    await fetchConfigs()
  } finally {
    loading.value = false
  }
}

/** 有未保存修改时，离开页面或切走当前分段前确认；登出或会话失效直接放行。 */
const confirmDiscard = async () => {
  if (dirtyCount.value === 0 || !authStore.isAuthenticated) return true
  try {
    await ElMessageBox.confirm('有未保存的入群设置修改，离开后将丢失。', '离开入群设置', {
      confirmButtonText: '离开',
      cancelButtonText: '留下',
      type: 'warning',
    })
    return true
  } catch {
    return false
  }
}

onBeforeRouteLeave((to) => (to.name === 'login' ? true : confirmDiscard()))

onBeforeRouteUpdate((to, from) => (to.query.tab === from.query.tab ? true : confirmDiscard()))

onMounted(loadConfigs)
</script>

<template>
  <div class="space-y-4" v-loading="loading">
    <EmberPageHeaderCard hide-title title="入群设置">
      <template #titleSuffix>
        <span
          v-if="dirtyCount > 0"
          class="rounded-full bg-amber-50 px-2.5 py-1 text-xs font-semibold text-amber-700"
        >
          {{ dirtyCount }} 项未保存
        </span>
      </template>

      <template #actions>
        <div class="flex flex-wrap items-center gap-2.5">
          <button
            type="button"
            :disabled="loading || dirtyCount > 0"
            class="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100 disabled:cursor-not-allowed disabled:opacity-60"
            @click="loadConfigs"
          >
            <el-icon><RefreshRight /></el-icon>
            <span>刷新</span>
          </button>
          <button
            type="button"
            :disabled="dirtyCount === 0"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 transition hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
            @click="resetScope(scope)"
          >
            重置未保存修改
          </button>
          <button
            type="button"
            :disabled="saving || dirtyCount === 0"
            class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-60"
            @click="saveScope(scope)"
          >
            {{ saving ? '保存中...' : '保存入群设置' }}
          </button>
        </div>
      </template>
    </EmberPageHeaderCard>

    <EmberEmptyStateCard
      v-if="!loading && sections.length === 0"
      title="暂无入群设置"
    />

    <div
      v-for="section in sections"
      :key="section.id"
      class="overflow-hidden rounded-2xl border border-gray-100 bg-white shadow-sm"
    >
      <div class="border-b border-gray-100 bg-gray-50/60 px-5 py-3">
        <h3 class="text-xs font-semibold uppercase tracking-wider text-gray-500">{{ section.title }}</h3>
      </div>

      <div class="divide-y divide-gray-100">
        <AdminConfigItemField
          v-for="item in section.items"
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

    <div
      v-if="dirtyCount > 0"
      class="sticky bottom-4 z-20 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-ember/20 bg-white/95 px-4 py-3 shadow-lg backdrop-blur"
      data-testid="telegram-group-settings-save-bar"
    >
      <p class="text-sm font-medium text-gray-800">
        有 <span class="font-bold text-ember">{{ dirtyCount }}</span> 项未保存修改
      </p>
      <div class="flex items-center gap-2">
        <button
          type="button"
          class="cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 py-2 text-sm font-medium text-gray-700 transition hover:bg-gray-50"
          @click="resetScope(scope)"
        >
          重置
        </button>
        <button
          type="button"
          :disabled="saving"
          class="btn-ember cursor-pointer rounded-xl px-4 py-2 text-sm font-semibold disabled:opacity-60"
          @click="saveScope(scope)"
        >
          {{ saving ? '保存中...' : '保存入群设置' }}
        </button>
      </div>
    </div>
  </div>
</template>
