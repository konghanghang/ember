<script setup lang="ts">
import { useAuthStore } from '@/store/auth'
import { computed, onMounted, ref } from 'vue'
import { planEntitlementText, validateSinglePlan } from '@/utils/entitlements'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus, Delete, EditPen, Goods, Search } from '@element-plus/icons-vue'
import { createPlan, deletePlan, getPlanGroups, getPlans, updatePlan } from '@/api/admin'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberSelectField from '@/components/ember/filters/EmberSelectField.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import type { CreatePlanRequest, ManagedPlanGroup, Plan, PlanGroup, UpdatePlanRequest } from '@/types/api'

const authStore = useAuthStore()
const props = withDefaults(defineProps<{
  embedded?: boolean
}>(), {
  embedded: false
})

const planGroups = ref<ManagedPlanGroup[]>([])

const tableData = ref<Plan[]>([])
const total = ref(0)
const loading = ref(false)
const creating = ref(false)
const updating = ref(false)

const queryParams = ref({
  page: 1,
  pageSize: 10,
  showAll: true,
  planGroup: '' as PlanGroup | ''
})

const dialogVisible = ref(false)
const editDialogVisible = ref(false)

const form = ref({
  name: '',
  description: '',
  days: 30,
  validityType: 'duration' as 'duration' | 'permanent',
  priceDisplay: 9.99,
  currency: 'usd',
  planGroup: '' as PlanGroup,
  sortOrder: 0
})

const editForm = ref({
  id: '',
  name: '',
  description: '',
  days: 30,
  validityType: 'duration' as 'duration' | 'permanent',
  priceDisplay: 9.99,
  currency: 'usd',
  planGroup: '' as PlanGroup,
  isActive: true,
  sortOrder: 0
})

const currencyOptions = [
  { label: 'USD', value: 'usd' },
  { label: 'HKD', value: 'hkd' },
  { label: 'CNY', value: 'cny' }
]

const planGroupOptions = computed(() => planGroups.value.map(group => ({
  label: `${group.name} (${group.key})`,
  value: group.key
})))

const defaultPlanGroup = computed(() => planGroups.value.find(group => group.isDefault) ?? null)

const handlePageSizeChange = (size: number) => {
  queryParams.value.pageSize = size
  queryParams.value.page = 1
  fetchData()
}

/** 为尚未选组的表单填充默认权益分组。 */
const applyDefaultPlanGroupToForms = () => {
  const fallbackGroup = defaultPlanGroup.value?.key || planGroups.value[0]?.key || ''
  for (const target of [form.value, editForm.value]) {
    if (!target.planGroup) target.planGroup = fallbackGroup
  }
}

const fetchPlanGroups = async () => {
  const res = await getPlanGroups()
  planGroups.value = res.data ?? []
  applyDefaultPlanGroupToForms()
}

// 列表请求序号：只有最新一次请求的结果可以写入表格和关闭加载态。
let listRequestToken = 0

const fetchData = async () => {
  const requestToken = ++listRequestToken
  loading.value = true
  try {
    const res = await getPlans(queryParams.value)
    if (requestToken !== listRequestToken) return
    tableData.value = res.data || []
    total.value = res.total || 0
  } finally {
    if (requestToken === listRequestToken) {
      loading.value = false
    }
  }
}

const formatPrice = (price: number, currency: string = 'usd') => {
  return new Intl.NumberFormat('zh-CN', {
    style: 'currency',
    currency: currency.toUpperCase(),
    minimumFractionDigits: 2,
    maximumFractionDigits: 2
  }).format(price / 100)
}

/** 创建后恢复单分组限时套餐默认值。 */
const resetCreateForm = () => {
  form.value = {
    name: '',
    description: '',
    days: 30,
    validityType: 'duration' as 'duration' | 'permanent',
    priceDisplay: 9.99,
    currency: 'usd',
    planGroup: defaultPlanGroup.value?.key || planGroups.value[0]?.key || '',
    sortOrder: 0
  }
}

const validatePriceDisplay = (value: number) => {
  return Number.isFinite(value) && value > 0
}

/** 校验单组商品并提交明确的有效期类型，永久天数规范化为零。 */
const handleCreate = async () => {
  if (!form.value.name.trim()) {
    ElMessage.warning('请输入方案名称')
    return
  }
  const benefitError = validateSinglePlan(form.value)
  if (benefitError) { ElMessage.warning(benefitError); return }
  if (!validatePriceDisplay(form.value.priceDisplay)) {
    ElMessage.warning('请输入有效价格')
    return
  }

  const payload: CreatePlanRequest = {
    name: form.value.name.trim(),
    description: form.value.description.trim(),
    planGroup: form.value.planGroup,
    validityType: form.value.validityType,
    days: form.value.validityType === 'permanent' ? 0 : form.value.days,
    price: Math.round(form.value.priceDisplay * 100),
    currency: form.value.currency,

    sortOrder: form.value.sortOrder
  }

  creating.value = true
  try {
    await createPlan(payload)
    ElMessage.success('方案创建成功')
    dialogVisible.value = false
    resetCreateForm()
    await fetchData()
  } finally {
    creating.value = false
  }
}

/** 读取商品的唯一分组和有效期，永久转限时时提供默认天数。 */
const openEditDialog = (row: Plan) => {
  editForm.value = {
    id: row.id,
    name: row.name,
    description: row.description || '',
    days: row.validityType === 'permanent' ? 30 : row.days,
    validityType: row.validityType,
    priceDisplay: row.price / 100,
    currency: row.currency || 'usd',
    planGroup: row.planGroup || defaultPlanGroup.value?.key || '',
    isActive: row.isActive,
    sortOrder: row.sortOrder
  }
  editDialogVisible.value = true
}

/** 保存商品当前字段，不修改历史订单权益快照。 */
const handleUpdate = async () => {
  if (!editForm.value.name.trim()) {
    ElMessage.warning('请输入方案名称')
    return
  }
  const benefitError = validateSinglePlan(editForm.value)
  if (benefitError) { ElMessage.warning(benefitError); return }
  if (!validatePriceDisplay(editForm.value.priceDisplay)) {
    ElMessage.warning('请输入有效价格')
    return
  }

  const payload: UpdatePlanRequest = {
    name: editForm.value.name.trim(),
    description: editForm.value.description.trim(),
    planGroup: editForm.value.planGroup,
    validityType: editForm.value.validityType,
    days: editForm.value.validityType === 'permanent' ? 0 : editForm.value.days,
    price: Math.round(editForm.value.priceDisplay * 100),
    currency: editForm.value.currency,

    isActive: editForm.value.isActive,
    sortOrder: editForm.value.sortOrder
  }

  updating.value = true
  try {
    await updatePlan(editForm.value.id, payload)
    ElMessage.success('方案更新成功')
    editDialogVisible.value = false
    await fetchData()
  } finally {
    updating.value = false
  }
}

const handleDelete = async (id: string) => {
  try {
    await ElMessageBox.confirm('确定下架该方案吗？下架后用户无法新购，历史支付记录保留。', '下架确认', {
      confirmButtonText: '下架',
      cancelButtonText: '取消',
      type: 'warning',
      confirmButtonClass: 'el-button--danger'
    })

    await deletePlan(id)
    ElMessage.success('已下架')
    await fetchData()
  } catch {
    // cancelled
  }
}

const handleFilterChange = () => {
  queryParams.value.page = 1
  fetchData()
}

const resetFilters = () => {
  queryParams.value.page = 1
  queryParams.value.showAll = true
  queryParams.value.planGroup = ''
  fetchData()
}

onMounted(async () => {
  await fetchPlanGroups()
  await fetchData()
})
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard :hide-title="props.embedded" title="付费方案">
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">
          共 {{ total }} 个方案
        </span>
      </template>

      <template v-if="authStore.isAdmin" #actions>
        <div class="flex flex-wrap items-center gap-3">
          <button
            type="button"
            @click="dialogVisible = true"
            class="btn-ember inline-flex cursor-pointer items-center gap-2 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
          >
            <el-icon><Plus /></el-icon>
            <span>新建方案</span>
          </button>
        </div>
      </template>

      <EmberFilterPanel
        wrapper-class="grid grid-cols-1 gap-3 xl:grid-cols-[minmax(0,1fr)_auto]"
        content-class="grid grid-cols-1 gap-3 md:grid-cols-2"
        actions-class="flex items-center justify-end gap-2 self-end xl:ml-auto xl:shrink-0"
      >
        <EmberSelectField
          v-model="queryParams.planGroup"
          label="套餐分组"
          placeholder="全部分组"
          @change="handleFilterChange"
        >
          <el-option label="全部分组" value="" />
          <el-option
            v-for="option in planGroupOptions"
            :key="option.value"
            :label="option.label"
            :value="option.value"
          />
        </EmberSelectField>

        <div class="space-y-1.5">
          <label class="text-xs font-semibold tracking-wide text-gray-500">显示范围</label>
          <div class="flex h-[42px] items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
            <span class="text-sm text-gray-600">包含下架方案</span>
            <el-switch v-model="queryParams.showAll" size="small" aria-label="包含下架方案" @change="handleFilterChange" />
          </div>
        </div>

        <template #actions>
          <button
            @click="resetFilters"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm text-gray-700 transition-colors hover:bg-gray-100"
          >
            重置
          </button>
          <button
            @click="handleFilterChange"
            class="btn-ember inline-flex cursor-pointer items-center gap-1.5 rounded-xl px-4 py-2.5 text-sm font-semibold shadow-sm hover:shadow-md active:scale-[0.99]"
          >
            <el-icon><Search /></el-icon>
            查询
          </button>
        </template>
      </EmberFilterPanel>
    </EmberPageHeaderCard>

    <EmberTableCard :data="tableData" :loading="loading">
        <el-table-column label="方案" min-width="220">
          <template #default="{ row }">
            <div class="flex items-center gap-3">
              <div class="w-8 h-8 rounded-lg bg-orange-50 flex items-center justify-center text-orange-500">
                <el-icon><Goods /></el-icon>
              </div>
              <div>
                <div class="font-semibold text-gray-900">{{ row.name }}</div>
                <div class="text-xs text-gray-500">{{ row.description || '无描述' }}</div>
              </div>
            </div>
          </template>
        </el-table-column>

        <el-table-column label="权益" min-width="180">
          <template #default="{ row }">
            <div class="text-sm text-gray-700">{{ planEntitlementText(row) }}</div>
          </template>
        </el-table-column>

        <el-table-column label="价格" width="120">
          <template #default="{ row }">
            <span class="font-semibold text-gray-900">{{ formatPrice(row.price, row.currency) }}</span>
          </template>
        </el-table-column>

        <el-table-column label="币种" width="100">
          <template #default="{ row }">
            <span class="text-gray-600 uppercase">{{ row.currency }}</span>
          </template>
        </el-table-column>

        <el-table-column label="状态" width="110">
          <template #default="{ row }">
            <el-tag :type="row.isActive ? 'success' : 'info'" effect="light" round size="small">
              {{ row.isActive ? '启用' : '下架' }}
            </el-tag>
          </template>
        </el-table-column>

        <el-table-column label="排序" width="100">
          <template #default="{ row }">
            <span class="text-gray-600">{{ row.sortOrder }}</span>
          </template>
        </el-table-column>

        <el-table-column v-if="authStore.isAdmin" label="操作" width="120" fixed="right">
          <template #default="{ row }">
            <button
              @click="openEditDialog(row)"
              class="cursor-pointer rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-blue-50 hover:text-blue-600"
              aria-label="编辑付费方案"
              title="编辑"
            >
              <el-icon :size="18"><EditPen /></el-icon>
            </button>
            <button
              @click="handleDelete(row.id)"
              class="cursor-pointer rounded-lg p-1.5 text-gray-400 transition-colors hover:bg-red-50 hover:text-red-600"
              aria-label="下架付费方案"
              title="下架"
            >
              <el-icon :size="18"><Delete /></el-icon>
            </button>
          </template>
        </el-table-column>
      <template #pagination>
        <el-pagination
          v-model:current-page="queryParams.page"
          v-model:page-size="queryParams.pageSize"
          :total="total"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="fetchData"
          @size-change="handlePageSizeChange"
          background
        />
      </template>
    </EmberTableCard>

    <EmberFormDialog
      v-if="authStore.isAdmin"
      v-model="dialogVisible"
      title="新建付费方案"
      width="520px"
    >
      <div>
        <el-form label-position="top" class="space-y-4">
          <el-form-item label="方案名称">
            <el-input v-model="form.name" placeholder="例如：月度会员" class="input-ember" />
          </el-form-item>

          <el-form-item label="描述">
            <el-input v-model="form.description" type="textarea" :rows="3" placeholder="可选，展示在购买卡片" class="input-ember" />
          </el-form-item>

          <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
            <el-form-item label="价格">
              <el-input-number v-model="form.priceDisplay" :min="0.01" :step="0.01" :precision="2" class="w-full form-number" />
            </el-form-item>

            <el-form-item label="币种">
              <el-select v-model="form.currency" class="w-full form-select" placeholder="选择币种">
                <el-option
                  v-for="option in currencyOptions"
                  :key="option.value"
                  :label="option.label"
                  :value="option.value"
                />
              </el-select>
            </el-form-item>
          </div>

          <el-form-item label="权益分组">
            <el-select v-model="form.planGroup" class="w-full form-select" placeholder="选择分组">
              <el-option v-for="group in planGroups" :key="group.key" :label="group.name" :value="group.key" />
            </el-select>
          </el-form-item>
          <el-form-item label="有效期">
            <el-select v-model="form.validityType" class="w-full form-select">
              <el-option label="限时" value="duration" />
              <el-option label="永久" value="permanent" />
            </el-select>
          </el-form-item>
          <el-form-item v-if="form.validityType === 'duration'" label="有效天数">
            <el-input-number v-model="form.days" :min="1" :precision="0" class="w-full !w-full form-number" />
          </el-form-item>

          <el-form-item label="排序">
            <el-input-number v-model="form.sortOrder" :min="0" class="w-full !w-full form-number" />
          </el-form-item>
        </el-form>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button
            type="button"
            @click="dialogVisible = false"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-100"
          >
            取消
          </button>
          <button
            @click="handleCreate"
            :disabled="creating"
            class="btn-ember cursor-pointer rounded-xl px-6 py-2.5 text-sm font-semibold disabled:opacity-70"
          >
            {{ creating ? '创建中...' : '确认创建' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>

    <EmberFormDialog
      v-if="authStore.isAdmin"
      v-model="editDialogVisible"
      title="编辑付费方案"
      width="520px"
    >
      <div>
        <el-form label-position="top" class="space-y-4">
          <el-form-item label="方案名称">
            <el-input v-model="editForm.name" placeholder="例如：月度会员" class="input-ember" />
          </el-form-item>

          <el-form-item label="描述">
            <el-input v-model="editForm.description" type="textarea" :rows="3" placeholder="可选，展示在购买卡片" class="input-ember" />
          </el-form-item>

          <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
            <el-form-item label="价格">
              <el-input-number v-model="editForm.priceDisplay" :min="0.01" :step="0.01" :precision="2" class="w-full form-number" />
            </el-form-item>

            <el-form-item label="币种">
              <el-select v-model="editForm.currency" class="w-full form-select" placeholder="选择币种">
                <el-option
                  v-for="option in currencyOptions"
                  :key="option.value"
                  :label="option.label"
                  :value="option.value"
                />
              </el-select>
            </el-form-item>
          </div>

          <el-form-item label="权益分组">
            <el-select v-model="editForm.planGroup" class="w-full form-select" placeholder="选择分组">
              <el-option v-for="group in planGroups" :key="group.key" :label="group.name" :value="group.key" />
            </el-select>
          </el-form-item>
          <el-form-item label="有效期">
            <el-select v-model="editForm.validityType" class="w-full form-select">
              <el-option label="限时" value="duration" />
              <el-option label="永久" value="permanent" />
            </el-select>
          </el-form-item>
          <el-form-item v-if="editForm.validityType === 'duration'" label="有效天数">
            <el-input-number v-model="editForm.days" :min="1" :precision="0" class="w-full !w-full form-number" />
          </el-form-item>

          <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
            <el-form-item label="排序">
              <el-input-number v-model="editForm.sortOrder" :min="0" class="w-full !w-full form-number" />
            </el-form-item>

            <el-form-item label="状态">
              <div class="flex h-[42px] w-full items-center justify-between rounded-xl border border-gray-200 bg-gray-50 px-3">
                <span class="text-sm text-gray-600">{{ editForm.isActive ? '启用' : '下架' }}</span>
                <el-switch v-model="editForm.isActive" aria-label="切换方案启用状态" />
              </div>
            </el-form-item>
          </div>
        </el-form>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3">
          <button
            type="button"
            @click="editDialogVisible = false"
            class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-100"
          >
            取消
          </button>
          <button
            @click="handleUpdate"
            :disabled="updating"
            class="btn-ember cursor-pointer rounded-xl px-6 py-2.5 text-sm font-semibold disabled:opacity-70"
          >
            {{ updating ? '保存中...' : '保存修改' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>
