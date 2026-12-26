<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Coin, Files, Upload } from '@element-plus/icons-vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import { useAuthStore } from '@/store/auth'
import type { Submission } from '@/types/api'
import ResourceSubmissionsView from './ResourceSubmissionsView.vue'
import PointsView from './PointsView.vue'

const props = defineProps<{ review?: boolean }>()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const allowed = computed(() => props.review ? auth.can('submission.review') : auth.isUser)
const title = computed(() => props.review ? '投稿管理' : '积分中心')
const tabs = computed(() => [
  { key: 'submissions', label: props.review ? '投稿审核' : '资源投稿', icon: props.review ? Files : Upload },
  { key: 'points', label: props.review ? '积分管理' : '积分明细', icon: Coin },
])
const activeTab = computed(() => route.query.tab === 'points' ? 'points' : 'submissions')
const member = ref<{ id: string; username: string }>()

/** 保留来源参数，分段切换不携带用户身份或分享信息。 */
function setTab(tab: string) {
  if (!allowed.value || !tabs.value.some(t => t.key === tab)) return
  void router.replace({ query: { ...route.query, tab } })
}

/** 投稿人快捷入口仅传递访问积分所需的会员标识。 */
function openPoints(row: Submission) {
  if (!props.review || !allowed.value || !row.canReview || !row.username || auth.currentUserId === row.userId) return
  member.value = { id: row.userId, username: row.username }
  setTab('points')
}

watch([allowed, () => props.review, () => auth.currentUserId, () => auth.token], () => { member.value = undefined })
watch(() => route.query.tab, tab => {
  if (tab !== 'points') member.value = undefined
  if (tab !== undefined && tab !== 'submissions' && tab !== 'points') setTab('submissions')
}, { immediate: true })
</script>

<template>
  <div v-if="allowed" class="space-y-6">
    <EmberPageHeaderCard :title="title">
      <template #actions>
        <EmberSegmentTabs :tabs="tabs" :model-value="activeTab" :ariaLabel="title + '分段切换'" @change="setTab" />
      </template>
    </EmberPageHeaderCard>
    <ResourceSubmissionsView v-if="activeTab === 'submissions'" :review="review" @points="openPoints" />
    <PointsView v-else :review="review" :initial-member="member" />
  </div>
</template>
