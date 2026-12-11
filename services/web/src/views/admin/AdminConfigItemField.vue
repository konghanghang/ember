<script setup lang="ts">
import { computed } from 'vue'
import { QuestionFilled } from '@element-plus/icons-vue'
import type { AdminConfigItem } from '@/types/api'
import {
  configStateHint,
  hasExplicitEmptyDatabaseValue,
  itemExtraTooltipSections,
  readOnlyHint,
  riskBadgeClass,
  riskBadgeText,
  shouldShowInlineStateHint
} from './settings-center.utils'
import { isDependentConfigItem } from './settings-center.layout'

const props = defineProps<{
  item: AdminConfigItem
  modelValue: any
  dirty: boolean
  dimmed: boolean
  clearing?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: any]
  clear: [item: AdminConfigItem]
}>()

const value = computed({
  get: () => props.modelValue,
  set: (next) => emit('update:modelValue', next)
})
</script>

<template>
  <div
    class="px-4 py-3.5 transition lg:px-5"
    :class="[
      item.error ? 'bg-red-50/20' : '',
      dimmed ? 'opacity-60' : ''
    ]"
  >
    <div class="flex flex-col gap-2 lg:grid lg:grid-cols-[210px_minmax(0,1fr)] lg:items-start lg:gap-4">
      <div
        class="min-w-0 lg:pt-2"
        :class="isDependentConfigItem(item.key) ? 'lg:border-l-2 lg:border-gray-200 lg:pl-2.5' : ''"
      >
        <div class="flex flex-wrap items-center gap-1.5">
          <label class="text-sm font-semibold text-gray-900">{{ item.label }}</label>

          <span
            v-if="item.editable && dirty"
            class="rounded-full bg-amber-50 px-2 py-0.5 text-[11px] font-medium text-amber-700"
          >
            已修改
          </span>
          <span
            v-if="riskBadgeText(item)"
            class="rounded-full px-2 py-0.5 text-[11px] font-medium"
            :class="riskBadgeClass(item)"
          >
            {{ riskBadgeText(item) }}
          </span>
          <span
            v-if="item.restartRequired"
            class="rounded-full bg-rose-50 px-2 py-0.5 text-[11px] font-medium text-rose-700"
          >
            需重启
          </span>
          <span
            v-if="item.source === 'env'"
            class="rounded-full bg-amber-50 px-2 py-0.5 text-[11px] font-medium text-amber-700"
          >
            环境变量
          </span>
          <span
            v-if="hasExplicitEmptyDatabaseValue(item)"
            class="rounded-full bg-gray-100 px-2 py-0.5 text-[11px] font-medium text-gray-600"
          >
            显式空值
          </span>

          <el-tooltip
            v-if="itemExtraTooltipSections(item).length > 0"
            placement="top-start"
            effect="light"
            :show-after="150"
          >
            <template #content>
              <div class="max-w-[280px] space-y-2 text-xs leading-5">
                <div
                  v-for="section in itemExtraTooltipSections(item)"
                  :key="`${item.key}-${section.label}`"
                >
                  <p class="font-semibold text-gray-700">{{ section.label }}</p>
                  <p class="mt-0.5 text-gray-600">{{ section.text }}</p>
                </div>
              </div>
            </template>
            <button
              type="button"
              class="inline-flex h-4 w-4 cursor-help items-center justify-center rounded-full text-gray-400 transition hover:text-gray-600"
              :aria-label="`查看${item.label}说明`"
            >
              <el-icon><QuestionFilled /></el-icon>
            </button>
          </el-tooltip>
        </div>
      </div>

      <div class="min-w-0 w-full space-y-1.5">
        <div
          v-if="item.error"
          class="rounded-xl border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700"
        >
          {{ item.error }}
        </div>

        <div
          v-else-if="item.editable && item.type === 'enum'"
          role="group"
          :aria-label="item.label"
          class="flex min-h-[42px] items-center rounded-xl border border-gray-200 bg-gray-50 p-1"
        >
          <div class="flex flex-wrap gap-1">
            <button
              v-for="option in item.options || []"
              :key="option.value"
              type="button"
              :aria-pressed="value === option.value"
              class="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-lg border px-3 text-sm font-medium leading-none transition"
              :class="
                value === option.value
                  ? 'border-ember/30 bg-white text-ember shadow-sm ring-2 ring-ember/10'
                  : 'border-transparent bg-transparent text-gray-600 hover:border-gray-200 hover:bg-white hover:text-gray-900'
              "
              @click="value = option.value"
            >
              <span>{{ option.label }}</span>
              <span
                v-if="option.value !== option.label"
                class="rounded-md px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide"
                :class="
                  value === option.value
                    ? 'bg-ember/10 text-ember/80'
                    : 'bg-gray-200/80 text-gray-400'
                "
              >
                {{ option.value }}
              </span>
            </button>
          </div>
        </div>

        <div
          v-else-if="item.editable && item.type === 'boolean'"
          class="flex h-[42px] items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3.5"
        >
          <span class="text-sm font-medium text-gray-700">{{ value ? '已开启' : '未开启' }}</span>
          <el-switch
            v-model="value"
            :aria-label="item.label"
            inline-prompt
            active-text="开"
            inactive-text="关"
          />
        </div>

        <el-checkbox-group
          v-else-if="item.editable && item.type === 'json_list'"
          v-model="value"
          :aria-label="item.label"
          class="flex flex-wrap gap-2"
        >
          <el-checkbox
            v-for="option in item.options || []"
            :key="option.value"
            :value="option.value"
            class="!mr-0 !h-[42px] rounded-xl border border-gray-200 bg-gray-50 px-3"
          >
            {{ option.label }}
          </el-checkbox>
        </el-checkbox-group>

        <el-input-number
          v-else-if="item.editable && item.type === 'integer'"
          v-model="value"
          :min="item.minValue"
          :max="item.maxValue"
          :aria-label="item.label"
          class="w-full !w-full form-number"
          controls-position="right"
        />

        <div
          v-else-if="item.editable && item.sensitive"
          class="flex items-center gap-2"
        >
          <el-input
            v-model="value"
            :aria-label="item.label"
            show-password
            :placeholder="item.hasValue ? (item.maskedValue ? `${item.maskedValue}（输入新值以覆盖）` : '已设置，输入新值以覆盖') : (item.placeholder || '请输入配置值')"
            clearable
            class="input-ember"
          />
          <button
            v-if="item.allowEmpty && item.hasValue"
            type="button"
            @click="emit('clear', item)"
            :disabled="clearing"
            class="h-[42px] shrink-0 cursor-pointer rounded-xl border border-gray-200 bg-white px-3.5 text-sm font-medium text-gray-700 transition hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-60"
          >
            {{ clearing ? '清空中...' : '清空' }}
          </button>
        </div>

        <el-input
          v-else-if="item.editable && item.multiline"
          v-model="value"
          type="textarea"
          :aria-label="item.label"
          :rows="3"
          :placeholder="item.placeholder || '请输入配置值'"
          class="input-ember"
        />

        <el-input
          v-else-if="item.editable"
          v-model="value"
          :aria-label="item.label"
          :placeholder="item.placeholder || '请输入配置值'"
          clearable
          class="input-ember"
        />

        <div
          v-else
          class="rounded-xl border border-gray-200 bg-gray-50 px-3.5 py-2.5 text-xs text-gray-600"
        >
          <p class="leading-5">{{ readOnlyHint(item) }}</p>
        </div>

        <p
          v-if="item.description"
          :title="item.description"
          class="line-clamp-1 text-xs leading-5 text-gray-500"
        >
          {{ item.description }}
        </p>

        <p
          v-if="shouldShowInlineStateHint(item)"
          :title="configStateHint(item)"
          class="line-clamp-1 text-xs leading-5"
          :class="!item.hasValue && item.missingValueLevel === 'critical' ? 'text-red-600' : 'text-gray-400'"
        >
          {{ configStateHint(item) }}
        </p>
      </div>
    </div>
  </div>
</template>
