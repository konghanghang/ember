import { computed, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getConfigs, updateConfig } from '@/api/admin'
import { useAuthStore } from '@/store/auth'
import type { AdminConfigItem } from '@/types/api'
import {
  buildConfigUpdatePayload,
  buildDraftValues,
  isConfigItemDirty,
  parseDraftValue
} from './settings-center.utils'
import { LOGIN_PROTECTION_AFFECTING_KEYS } from './settings-center.layout'

/** 一组可整体保存 / 重置的配置项，`key` 用于记录保存中状态，`label` 用于提示文案。 */
export interface AdminConfigSaveScope {
  key: string
  label: string
  items: AdminConfigItem[]
}

/**
 * 设置类页面共用的配置草稿编辑：拉取配置、维护草稿与脏状态、按组逐项保存、重置和敏感项清空。
 */
export function useAdminConfigEditor() {
  const authStore = useAuthStore()
  const configs = ref<AdminConfigItem[]>([])
  const draftValues = ref<Record<string, any>>({})
  const savingScopes = ref<Record<string, boolean>>({})
  const clearingItems = ref<Record<string, boolean>>({})

  const isItemDirty = (item: AdminConfigItem) => isConfigItemDirty(item, draftValues.value[item.key])

  const dirtyItemsOf = (items: AdminConfigItem[]) =>
    items.filter(item => item.editable && isItemDirty(item))

  const totalDirtyCount = computed(() => dirtyItemsOf(configs.value).length)
  const hasUnsavedChanges = computed(() => totalDirtyCount.value > 0)

  const fetchConfigs = async () => {
    const res = await getConfigs()
    configs.value = res.data
    draftValues.value = buildDraftValues(res.data)
  }

  /** 重新拉取配置，同时保留尚未提交成功的草稿。 */
  const refetchConfigsKeepingDrafts = async (savedKeys: Set<string>) => {
    const pendingDrafts = configs.value
      .filter(item => item.editable && !savedKeys.has(item.key) && isItemDirty(item))
      .map(item => [item.key, draftValues.value[item.key]] as const)

    await fetchConfigs()

    for (const [key, value] of pendingDrafts) {
      if (key in draftValues.value) {
        draftValues.value[key] = value
      }
    }
  }

  /** 逐项保存分组内变更；请求失败时保留未保存草稿并恢复操作状态，便于修正后重试。 */
  const saveScope = async (scope: AdminConfigSaveScope) => {
    const changedItems = dirtyItemsOf(scope.items)
    if (changedItems.length === 0) {
      ElMessage.info('当前分组没有未保存修改')
      return
    }

    savingScopes.value[scope.key] = true
    const savedKeys = new Set<string>()
    let allSaved = false
    try {
      for (const item of changedItems) {
        const payload = buildConfigUpdatePayload(item, draftValues.value[item.key])
        if (!payload) continue
        await updateConfig(item.key, payload)
        savedKeys.add(item.key)
      }
      allSaved = true

      if ([...savedKeys].some(key => LOGIN_PROTECTION_AFFECTING_KEYS.has(key))) {
        authStore.invalidateProtectionConfig()
      }

      ElMessage.success(`${scope.label}保存成功`)
      await refetchConfigsKeepingDrafts(savedKeys)
    } catch {
      if (!allSaved && savedKeys.size > 0) {
        await refetchConfigsKeepingDrafts(savedKeys).catch(() => undefined)
        ElMessage.warning(`${scope.label}已保存 ${savedKeys.size}/${changedItems.length} 项，其余未保存`)
      }
    } finally {
      savingScopes.value[scope.key] = false
    }
  }

  const resetScope = (scope: AdminConfigSaveScope) => {
    for (const item of scope.items) {
      draftValues.value[item.key] = parseDraftValue(item)
    }
    ElMessage.success(`${scope.label}已恢复到当前生效值`)
  }

  /** 二次确认后清空允许留空的敏感配置项，恢复默认直连行为；取消确认时不发请求。 */
  const clearSensitiveItem = async (item: AdminConfigItem) => {
    try {
      await ElMessageBox.confirm(
        '清空后将立即生效，已保存的值无法恢复。',
        `清空${item.label}`,
        {
          confirmButtonText: '清空',
          cancelButtonText: '取消',
          type: 'warning',
        }
      )
    } catch {
      return
    }

    clearingItems.value[item.key] = true
    try {
      await updateConfig(item.key, { value: '' })
      ElMessage.success(`${item.label}已清空`)
      await refetchConfigsKeepingDrafts(new Set([item.key]))
    } catch {
      // 请求层已经展示服务端错误
    } finally {
      clearingItems.value[item.key] = false
    }
  }

  return {
    configs,
    draftValues,
    savingScopes,
    clearingItems,
    isItemDirty,
    dirtyItemsOf,
    totalDirtyCount,
    hasUnsavedChanges,
    fetchConfigs,
    saveScope,
    resetScope,
    clearSensitiveItem
  }
}
