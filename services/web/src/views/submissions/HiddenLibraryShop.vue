<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { getLibraryCatalog, redeemLibrary } from '@/api/hiddenLibraries'
import EmberEmptyStateCard from '@/components/ember/feedback/EmberEmptyStateCard.vue'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import { useAuthStore } from '@/store/auth'
import { useUserStore } from '@/store/user'
import type { LibraryCatalog, LibraryRedemption, RedeemableLibrary } from '@/types/api'
import { formatDateTimeInTimezone } from '@/utils/date'
import { getTelegramWebAppUserId, isTelegramMiniApp } from '@/utils/telegram-webapp'
import { librarySyncLabel } from './librarySync'

const auth = useAuthStore()
const user = useUserStore()
const catalog = ref<LibraryCatalog>()
const loading = ref(false)
const failed = ref(false)
const saving = ref(false)
let revision = 0
onBeforeUnmount(() => { revision++ })

interface Offer {
  library: RedeemableLibrary
  body: LibraryRedemption
}
const offer = ref<Offer>()
const uncertain = ref(false)
const owned = computed(() => {
  const pack = offer.value?.library
  if (!pack) return ''
  const ids = new Set(pack.ownedLibraryIds)
  return pack.members.filter(item => ids.has(item.libraryId)).map(item => item.libraryName).join('、')
})
const accountMatches = computed(() => !isTelegramMiniApp() ||
  (!!user.profile?.telegramId && Number(user.profile.telegramId) === getTelegramWebAppUserId()))
const allowed = computed(() => auth.isUser && !!auth.currentUserId && accountMatches.value)

/** 同一会员、兑换包和有效报价保留相同请求键。主动续期使用新的授权版本。 */
function requestKey(library: RedeemableLibrary, days: number) {
  const key = ['library-redemption', auth.currentUserId, library.libraryId, library.configVersion, library.version, library.pointsPerMonth, days].join(':')
  const fresh = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('')
  try {
    const cached = sessionStorage.getItem(key)
    if (cached && /^[a-f0-9]{32}$/.test(cached)) return cached
    sessionStorage.setItem(key, fresh)
  } catch {
    // 隐私模式限制存储时，当前确认框仍保留原请求。
  }
  return fresh
}

/** 账户切换和刷新后以最新授权版本为准，不允许继续提交旧报价。 */
async function load() {
  const current = ++revision
  offer.value = undefined
  uncertain.value = false
  failed.value = false
  saving.value = false
  catalog.value = undefined
  if (!allowed.value) return
  loading.value = true
  try {
    const result = await getLibraryCatalog()
    if (current === revision) catalog.value = result
  } catch {
    if (current === revision) failed.value = true
  } finally {
    if (current === revision) loading.value = false
  }
}

watch([allowed, () => auth.token, () => auth.currentUserId], load, { immediate: true })

/** 套餐覆盖优先于个人偏好，停售不隐藏已有授权的到期时间。 */
function blockedReason(item: RedeemableLibrary) {
  if (item.included) return '套餐已包含'
  if (item.unavailable) return '兑换包暂不可用'
  if (!catalog.value?.enabled || !item.enabled) return '暂停兑换'
  if (!catalog.value.eligible) return '当前账号不可兑换'
  if (catalog.value.balance < item.pointsPerMonth) return '积分不足'
  return ''
}

/** 确认时固定价格、周期和授权版本，重试不重新产生扣分意图。 */
function openOffer(library: RedeemableLibrary) {
  if (!allowed.value || !catalog.value || blockedReason(library) || saving.value || offer.value) return
  const durationDays = catalog.value.durationDays
  offer.value = {
    library,
    body: {
      configVersion: library.configVersion, version: library.version, pointsPerMonth: library.pointsPerMonth,
      durationDays, idempotencyKey: requestKey(library, durationDays),
    },
  }
}

/** 关闭结果未知的确认时重查余额，不能本地假设已经成功或失败。 */
function closeOffer() {
  if (saving.value) return
  offer.value = undefined
  if (uncertain.value) void load()
}

/** 交易和远端同步分别反馈，超时只允许重试原请求。 */
async function confirm() {
  const picked = offer.value
  if (saving.value || !picked || !allowed.value) return
  const current = revision
  saving.value = true
  try {
    const receipt = await redeemLibrary(picked.library.libraryId, picked.body)
    if (current !== revision) return
    const message = '积分已扣除，' + librarySyncLabel(receipt.syncStatus)
    if (receipt.syncStatus === 'synced') ElMessage.success(message)
    else ElMessage.warning(message)
    await load()
  } catch (error) {
    if (current !== revision) return
    const status = (error as { response?: { status?: number } })?.response?.status
    if (!status || status >= 500) uncertain.value = true
    else await load()
  } finally {
    if (current === revision) saving.value = false
  }
}
</script>

<template>
  <EmberEmptyStateCard v-if="auth.isUser && !accountMatches" title="Telegram 身份不匹配" description="请重新登录已绑定的账号。" />
  <div v-else-if="allowed" v-loading="loading" class="space-y-5">
    <EmberPageHeaderCard hide-title title="兑换包">
      <template #titleSuffix>
        <span v-if="catalog" class="text-sm text-gray-600">可用积分 <strong class="ml-1 text-xl text-gray-900">{{ catalog.balance }}</strong></span>
        <span v-if="catalog" class="text-xs text-gray-500">{{ librarySyncLabel(catalog.syncStatus) }}</span>
      </template>
      <template #actions>
        <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm" :disabled="saving || loading" @click="load">刷新</button>
      </template>
    </EmberPageHeaderCard>
    <EmberEmptyStateCard v-if="failed" title="加载失败，请刷新重试" />
    <EmberEmptyStateCard v-else-if="catalog && !catalog.data.length" title="暂无兑换包" />
    <div v-else-if="catalog" class="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
      <article v-for="item in catalog.data" :key="item.libraryId" class="flex flex-col gap-3 rounded-2xl border border-gray-100 bg-white p-5 shadow-sm">
        <h3 class="break-all text-lg font-semibold text-gray-900">{{ item.libraryName }}</h3>
        <ul class="flex flex-wrap gap-2 text-xs">
          <li v-for="member in item.members" :key="member.libraryId" class="break-all rounded-lg bg-gray-50 px-2 py-1">
            {{ member.libraryName }} <span v-if="item.ownedLibraryIds.includes(member.libraryId)" class="text-ember">已拥有</span>
          </li>
        </ul>
        <p v-if="item.description" class="whitespace-pre-line break-words text-sm text-gray-600">{{ item.description }}</p>
        <p class="text-sm text-gray-600">
          <strong class="text-lg text-ember">{{ item.pointsPerMonth }}</strong> 积分 / {{ catalog.durationDays }} 天
        </p>
        <p class="mt-auto text-sm text-gray-500">
          {{ item.status === 'active' ? '有效至 ' + formatDateTimeInTimezone(item.expiresAt ?? '', catalog.businessTimezone)
            : item.status === 'expired' ? '已过期' : item.status === 'revoked' ? '已撤销' : item.included ? '随套餐开放' : '未解锁' }}
        </p>
        <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold disabled:cursor-not-allowed disabled:opacity-50"
          :disabled="!!blockedReason(item) || saving" @click="openOffer(item)">
          {{ blockedReason(item) || (item.status === 'active' ? '续期' : '兑换') + ' ' + catalog.durationDays + ' 天' }}
        </button>
      </article>
    </div>
    <EmberFormDialog v-if="offer" :model-value="true" title="确认使用积分" width="400px" :close-on-click-modal="false"
      :show-close="!saving" :close-on-press-escape="!saving" @update:model-value="closeOffer">
      <div class="space-y-3 text-sm">
        <strong class="break-all text-base text-gray-900">{{ offer.library.libraryName }}</strong>
        <p class="break-all">包含 {{ offer.library.members.map(member => member.libraryName).join('、') }}</p>
        <p v-if="owned" class="break-all text-amber-700">已拥有 {{ owned }}</p>
        <p>扣除 {{ offer.body.pointsPerMonth }} 积分，{{ offer.library.status === 'active' ? '从原到期时间顺延' : '解锁' }} {{ offer.body.durationDays }} 天。</p>
        <p v-if="catalog">预计有效至 {{ formatDateTimeInTimezone(offer.library.projectedExpiresAt, catalog.businessTimezone) }}</p>
        <p v-if="uncertain" class="text-amber-700">本次请求结果未知，请重试原请求或关闭后核对余额。</p>
      </div>
      <template #footer>
        <div class="flex justify-end gap-3 text-sm">
          <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5" :disabled="saving" @click="closeOffer">取消</button>
          <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 font-semibold" :disabled="saving" @click="confirm">
            {{ uncertain ? '重试原请求' : offer.library.status === 'active' ? '确认续期' : '确认兑换' }}
          </button>
        </div>
      </template>
    </EmberFormDialog>
  </div>
</template>
