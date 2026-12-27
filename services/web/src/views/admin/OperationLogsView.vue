<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { getOperationLogs } from '@/api/admin'
import type { OperationLog, OperationLogQuery } from '@/types/api'
import EmberTableCard from '@/components/ember/data-display/EmberTableCard.vue'
import EmberDateField from '@/components/ember/filters/EmberDateField.vue'
import EmberSearchInput from '@/components/ember/filters/EmberSearchInput.vue'
import EmberSelectField from '@/components/ember/filters/EmberSelectField.vue'
import EmberFilterPanel from '@/components/ember/layout/EmberFilterPanel.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'

const query = ref<OperationLogQuery>({ page: 1, pageSize: 20 })
const rows = ref<OperationLog[]>([])
const total = ref(0)
const loading = ref(false)
const results = {
  success: { label: '成功', type: 'success' },
  failed: { label: '失败', type: 'danger' },
  denied: { label: '拒绝', type: 'warning' },
  accepted: { label: '已受理', type: 'info' }
} as const
const roles: Record<string, string> = { admin: '超级管理员', operator: '运营管理员', api_key: 'API Key', user: '普通用户', telegram: 'Telegram 审批或群管人员' }
const actions: Record<string, string> = {
  CreateHiddenLibrary: '创建兑换包', SaveHiddenLibrary: '保存兑换包配置', RevokeHiddenLibraryGrant: '撤销兑换包授权',
  ApproveResourceSubmission: '确认投稿入库', AdjustUserPoints: '手动调整积分',
  TransferResourceSubmission: '转存投稿', ReconcileResourceSubmission: '核对转存结果', RejectResourceSubmission: '驳回投稿',
  StartP115QR: '发起 115 扫码', StepP115QR: '处理 115 扫码', CreateDirectory: '创建 115 转存目录',
  EndP115Seat: '强制乘客下车', CloseP115SeatHost: '强制关闭车队',
  SetOperator: '运营任免', ToggleUserStatus: '账号启停', UpdateAdminUserEmbyAccess: 'Emby 访问控制',
  RetryAdminUserPolicySync: '重试 Emby 同步', UpdateUserByAdmin: '编辑用户', CreateUserByAdmin: '创建用户',
  ResetPassword: '重置密码', DeleteUser: '删除用户', AdjustUserEntitlement: '调整权益', ExtendExpiry: '延长有效期',
  ApproveSubscription: '通过求片', RejectSubscription: '拒绝求片', CompletePendingReject: '拒绝求片',
  MarkSubscriptionIngested: '标记入库', RedispatchSubscription: '重新下发', ManualDispatchSubscription: '手动下发',
  ScanMediaGaps: '启动缺集扫描', MediaGapScanResult: '缺集扫描结果',
  DispatchMediaGap: '补集下发', ReviewMediaGap: '缺集复核', IgnoreMediaGap: '忽略缺集', LogoutDevice: '设备下线',
  ResolvePayment: '处理订单', CreateRedemptionCode: '生成兑换码', CreateRedemptionCodesBatch: '批量生成兑换码',
  UpdateRedemptionCode: '修改兑换码', DeleteRedemptionCode: '删除兑换码', UpdateConfig: '修改系统配置',
  CreateAdminKeywordRule: '新增关键词', UpdateAdminKeywordRule: '修改关键词', DeleteAdminKeywordRule: '删除关键词',
  AdminUnbanGroupMember: '解除群封禁', DispatchMoviePilot: 'MoviePilot 下发结果', ApplyEmbyPolicy: 'Emby 策略同步结果',
  InternalRecordGroupBan: '群封禁', InternalMarkGroupUnbanned: '解除群封禁', InternalResolveGroupVerification: '处理入群验证',
  InternalBanGroupVerification: '入群永久封禁', 'telegram.verification.ban': '入群永久封禁', 'telegram.verification.approve': '入群放行',
  ban: '群封禁', unban: '解除群封禁', verify: '入群放行'
}
const sources: Record<string, string> = { web: 'Web', bot: 'Bot', api_key: 'API Key' }

// 服务端按业务时区序列化 RFC3339，保留原日期及钟点，避免浏览器时区二次转换。
const formatTime = (value: string) => value.slice(0, 19).replace('T', ' ')
function formatState(action: string, data?: OperationLog['beforeData']) {
  if (typeof data?.value !== 'boolean') return '—'
  switch (action) {
    case 'SetOperator':
      return data.value ? '运营管理员' : '普通用户'
    case 'ToggleUserStatus':
    case 'UpdateUserByAdmin':
      return data.value ? '已启用' : '已停用'
    case 'UpdateAdminUserEmbyAccess':
    case 'UpdateUserEmbyAccess':
    case 'ApplyEmbyPolicy':
      return data.value ? '人工禁止访问' : '已解除人工限制'
    default:
      return data.value ? '是' : '否'
  }
}

let revision = 0

async function load() {
  const id = ++revision
  loading.value = true
  try {
    const response = await getOperationLogs({ ...query.value })
    if (id !== revision) return
    rows.value = response.data
    total.value = response.total
  } catch {
    if (id !== revision) return
    rows.value = []
    total.value = 0
  } finally {
    if (id === revision) loading.value = false
  }
}

async function search() {
  const { from, to } = query.value
  if (from && to && from > to) {
    ElMessage.warning('开始日期不能晚于结束日期')
    return
  }
  query.value.page = 1
  await load()
}

function reset() {
  query.value = { page: 1, pageSize: query.value.pageSize }
  void load()
}

onMounted(load)
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard title="操作审计">
      <template #titleSuffix>
        <span class="rounded-full bg-gray-100 px-2 py-1 text-xs font-normal text-gray-500">共 {{ total }} 条</span>
      </template>
      <EmberFilterPanel wrapper-class="flex flex-col gap-3" content-class="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
        <EmberSearchInput v-model="query.operator" label="操作人" placeholder="名称或 ID" @enter="search" />
        <EmberSelectField v-model="query.action" label="操作类型" placeholder="选择或输入操作代码" clearable filterable allow-create>
          <el-option v-for="(label, action) in actions" :key="action" :label="label" :value="action" />
        </EmberSelectField>
        <EmberSearchInput v-model="query.target" label="操作对象" placeholder="名称、对象 ID 或兑换码内部 ID" @enter="search" />
        <EmberDateField v-model="query.from" label="开始日期" type="date" value-format="YYYY-MM-DD" placeholder="选择开始日期" clearable />
        <EmberDateField v-model="query.to" label="结束日期" type="date" value-format="YYYY-MM-DD" placeholder="选择结束日期" clearable />
        <EmberSelectField v-model="query.result" label="执行结果" placeholder="全部结果" clearable>
          <el-option v-for="(item, key) in results" :key="key" :value="key" :label="item.label" />
        </EmberSelectField>
        <template #actions>
          <button class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm hover:bg-gray-100" @click="reset">重置</button>
          <button class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold" @click="search">查询</button>
        </template>
      </EmberFilterPanel>
    </EmberPageHeaderCard>

    <EmberTableCard :data="rows" :loading="loading" row-key="id">
      <el-table-column type="expand">
        <template #default="{ row }: { row: OperationLog }">
          <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 break-all px-6 py-2 text-sm text-gray-700">
            <dt>操作代码</dt><dd>{{ row.action }}</dd>
            <dt>请求追踪 ID</dt><dd>{{ row.traceId || '—' }}</dd>
            <dt>操作人 ID</dt><dd>{{ row.operatorId || '—' }}</dd>
            <dt>对象 ID</dt><dd>{{ row.targetId || '—' }}</dd>
            <template v-if="row.pointDetails">
              <dt>会员 ID</dt><dd>{{ row.pointDetails.userId }}</dd>
              <dt>积分流水 ID</dt><dd>{{ row.pointDetails.ledgerId }}</dd>
              <template v-if="row.action === 'ApproveResourceSubmission'">
                <dt>基础积分</dt><dd>{{ row.pointDetails.basePoints }}</dd>
                <dt>额外奖励</dt><dd>{{ row.pointDetails.bonusPoints ?? 0 }}</dd>
              </template>
              <dt>变动积分</dt><dd>{{ row.pointDetails.delta }}</dd>
              <dt>变动后余额</dt><dd>{{ row.pointDetails.balanceAfter }}</dd>
            </template>
            <template v-else-if="row.issueDetails">
              <dt>生成数量</dt><dd>{{ row.issueDetails.count }} 个</dd>
              <dt>套餐分组</dt><dd>{{ row.issueDetails.registrationPlanGroup }}</dd>
              <dt>兑换权益</dt><dd>{{ row.issueDetails.validityType === 'permanent' ? '永久' : `按天 · ${row.issueDetails.defaultDays} 天` }}</dd>
              <dt>每码可用次数</dt><dd>{{ row.issueDetails.maxUses }} 次</dd>
              <dt>兑换截止</dt><dd>{{ row.issueDetails.expiresAt ? formatTime(row.issueDetails.expiresAt) : '不限制' }}</dd>
              <template v-if="row.issueDetails.codeIds?.length">
                <dt>兑换码内部 ID</dt>
                <dd>
                  <ul class="max-h-40 overflow-y-auto font-mono text-xs leading-6">
                    <li v-for="id in row.issueDetails.codeIds" :key="id">{{ id }}</li>
                  </ul>
                </dd>
              </template>
            </template>
            <template v-else>
              <dt>变更前</dt><dd>{{ formatState(row.action, row.beforeData) }}</dd>
              <dt>变更后</dt><dd>{{ formatState(row.action, row.afterData) }}</dd>
            </template>
            <dt>失败摘要</dt><dd>{{ row.errorMessage || '—' }}</dd>
          </dl>
        </template>
      </el-table-column>
      <el-table-column label="操作时间" width="180">
        <template #default="{ row }">{{ formatTime(row.createdAt) }}</template>
      </el-table-column>
      <el-table-column label="操作人" min-width="146" show-overflow-tooltip>
        <template #default="{ row }">
          <div class="font-medium">{{ row.operatorName || row.operatorId || '—' }}</div>
          <span class="text-xs text-gray-500">{{ roles[row.operatorRole] || row.operatorRole }}</span>
        </template>
      </el-table-column>
      <el-table-column label="来源" width="96">
        <template #default="{ row }">{{ sources[row.source] || row.source }}</template>
      </el-table-column>
      <el-table-column label="操作类型" min-width="154" show-overflow-tooltip>
        <template #default="{ row }">{{ actions[row.action] || row.action }}</template>
      </el-table-column>
      <el-table-column label="操作对象" min-width="154" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.targetName || row.targetId || '—' }}</div>
          <span class="text-xs text-gray-500">{{ row.targetType }}</span>
        </template>
      </el-table-column>
      <el-table-column label="原因" prop="reason" min-width="150" show-overflow-tooltip />
      <el-table-column label="结果" width="100" fixed="right">
        <template #default="{ row }: { row: OperationLog }">
          <el-tag :type="results[row.result].type" size="small" round>{{ results[row.result].label }}</el-tag>
        </template>
      </el-table-column>
      <template #pagination>
        <el-pagination
          v-model:current-page="query.page" v-model:page-size="query.pageSize"
          :total="total" :page-sizes="[10, 20, 50, 100]" layout="total, sizes, prev, pager, next" background
          @current-change="load" @size-change="search"
        />
      </template>
    </EmberTableCard>
  </div>
</template>
