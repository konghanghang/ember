import type { AdminConfigItem, UpdateAdminConfigRequest } from '../../types/api.js'

export type ConfigDraftValue = boolean | number | string | string[]

export function parseDraftValue(item: AdminConfigItem): ConfigDraftValue {
  if (item.sensitive) {
    return ''
  }

  switch (item.type) {
    case 'boolean':
      return item.value === 'true'
    case 'integer':
      return Number(item.value ?? 0)
    case 'json_list':
      if (!item.value) {
        return []
      }
      try {
        const parsed = JSON.parse(item.value)
        return Array.isArray(parsed) ? parsed : []
      } catch {
        return []
      }
    default:
      return item.value ?? ''
  }
}

export function buildDraftValues(items: AdminConfigItem[]): Record<string, ConfigDraftValue> {
  const next: Record<string, ConfigDraftValue> = {}

  for (const item of items) {
    next[item.key] = parseDraftValue(item)
  }

  return next
}

export function normalizeComparableValue(item: AdminConfigItem, value: unknown): string | number | boolean {
  switch (item.type) {
    case 'boolean':
      return value === true
    case 'integer':
      return Number(value ?? 0)
    case 'json_list':
      return JSON.stringify([...(Array.isArray(value) ? value : [])].sort())
    default:
      return String(value ?? '')
  }
}

export function currentComparableValue(item: AdminConfigItem): string | number | boolean {
  return normalizeComparableValue(item, parseDraftValue(item))
}

export function isConfigItemDirty(item: AdminConfigItem, draftValue: unknown): boolean {
  if (item.sensitive) {
    return String(draftValue ?? '').trim() !== ''
  }
  return normalizeComparableValue(item, draftValue) !== currentComparableValue(item)
}

export function buildConfigUpdatePayload(
  item: AdminConfigItem,
  draftValue: unknown
): UpdateAdminConfigRequest | null {
  if (item.sensitive) {
    const raw = String(draftValue ?? '')
    if (raw.trim() === '') {
      return null
    }
    return { value: raw }
  }

  switch (item.type) {
    case 'boolean':
      return { value: String(Boolean(draftValue)) }
    case 'integer':
      return { value: String(Number(draftValue ?? 0)) }
    case 'json_list': {
      const values = Array.isArray(draftValue) ? draftValue : []
      return { value: values.length === 0 ? '' : JSON.stringify(values) }
    }
    default:
      return { value: String(draftValue ?? '') }
  }
}

export function hasExplicitEmptyDatabaseValue(item: AdminConfigItem): boolean {
  return item.allowEmpty && item.source === 'database' && !item.hasValue
}

export function configStateHint(item: AdminConfigItem): string {
  if (hasExplicitEmptyDatabaseValue(item) && item.emptyValueHint) {
    return item.emptyValueHint
  }
  if (!item.hasValue && item.missingValueHint) {
    return item.missingValueHint
  }
  return ''
}

export function editableHint(item: AdminConfigItem): string {
  if (item.sensitive) {
    if (item.maskedValue) {
      return `当前脱敏值：${item.maskedValue}，仅输入新值时覆盖。`
    }
    return '敏感值不回显，仅输入新值时覆盖。'
  }
  if (hasExplicitEmptyDatabaseValue(item)) {
    return item.emptyValueHint
      ? `${item.emptyValueHint} 当前值来自数据库显式空值。`
      : '当前值来自数据库显式空值。'
  }
  if (item.allowEmpty && item.emptyValueHint) {
    return `可留空。${item.emptyValueHint}`
  }
  if (item.source === 'env') {
    return '当前跟随环境变量；保存后将切换为数据库托管。'
  }
  if (item.restartRequired) {
    return '启动期配置，修改保存后需重启对应服务生效。'
  }
  return ''
}

export function readOnlyHint(item: AdminConfigItem): string {
  if (item.editable) return ''
  if (item.readOnlyHint) return item.readOnlyHint
  if (item.restartRequired) {
    return '部署期或启动期边界配置，需通过部署环境修改并重启服务。'
  }
  return '仅展示当前状态，不支持在线编辑。'
}

export function riskBadgeText(item: AdminConfigItem): string {
  if (item.hasValue || item.missingValueLevel === 'none') return ''
  switch (item.missingValueLevel) {
    case 'critical':
      return '高风险缺失'
    case 'warning':
      return '风险提示'
    case 'info':
      return '配置提示'
    default:
      return ''
  }
}

export function riskBadgeClass(item: AdminConfigItem): string {
  switch (item.missingValueLevel) {
    case 'critical':
      return 'bg-red-100 text-red-700'
    case 'warning':
      return 'bg-amber-100 text-amber-700'
    case 'info':
      return 'bg-sky-50 text-sky-700'
    default:
      return 'bg-gray-100 text-gray-600'
  }
}

/** 高风险缺失或数据库显式空值时，状态提示直接显示在控件下方，否则收进说明浮层。 */
export function shouldShowInlineStateHint(item: AdminConfigItem): boolean {
  return Boolean(
    configStateHint(item)
    && (
      (!item.hasValue && item.missingValueLevel === 'critical')
      || hasExplicitEmptyDatabaseValue(item)
    )
  )
}

export function itemExtraTooltipSections(item: AdminConfigItem): Array<{ label: string; text: string }> {
  const sections: Array<{ label: string; text: string }> = []
  const stateHint = configStateHint(item)
  if (stateHint && !shouldShowInlineStateHint(item)) {
    sections.push({ label: '状态提示', text: stateHint })
  }
  const modeHint = item.editable ? editableHint(item) : readOnlyHint(item)
  if (modeHint) {
    sections.push({ label: item.editable ? '编辑提示' : '只读原因', text: modeHint })
  }
  return sections
}
