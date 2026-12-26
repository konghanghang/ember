<script setup lang="ts">
import { useAuthStore } from '@/store/auth'
import { computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { DataLine, Document, Monitor } from '@element-plus/icons-vue'
import EmberPageHeaderCard from '@/components/ember/layout/EmberPageHeaderCard.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import UserPlaybackProfilesView from './UserPlaybackProfilesView.vue'
import PlaybackHistoryView from './PlaybackHistoryView.vue'
import SessionsView from './SessionsView.vue'

type PlaybackTab = 'sessions' | 'profiles' | 'history'

const authStore = useAuthStore()
const route = useRoute()
const router = useRouter()

const allTabs: Array<{ key: PlaybackTab; label: string; permission?: string; icon: typeof DataLine }> = [
  { key: 'sessions', permission: 'playback.sessions.read', label: '实时会话', icon: Monitor },
  { key: 'profiles', label: '用户画像', icon: DataLine },
  { key: 'history', permission: 'playback.history.lookup', label: '播放历史', icon: Document }
]
const tabs = computed(() => allTabs.filter(tab => authStore.isAdmin || (tab.permission && authStore.can(tab.permission))))

const activeTab = computed<PlaybackTab>(() => {
  const tab = route.query.tab
  return typeof tab === 'string' && isPlaybackTab(tab) ? tab : tabs.value[0]?.key
})

const activeComponent = computed(() => (
  activeTab.value === 'history' ? PlaybackHistoryView : activeTab.value === 'sessions' ? SessionsView : UserPlaybackProfilesView
))

// EmberSegmentTabs 的 change 事件按 string 发出；这里收窄回已知 tab 集合，非法值直接忽略。
const isPlaybackTab = (value: string): value is PlaybackTab => {
  return tabs.value.some((tab) => tab.key === value)
}

const setTab = async (tab: string) => {
  if (!isPlaybackTab(tab)) return
  if (tab === activeTab.value) return
  await router.replace({
    query: {
      ...route.query,
      tab
    }
  })
}

watch(
  () => route.query.tab,
  async (tab) => {
    if (tab === undefined || (typeof tab === 'string' && isPlaybackTab(tab))) return
    await router.replace({
      query: {
        ...route.query,
        tab: tabs.value[0]?.key
      }
    })
  },
  { immediate: true }
)
</script>

<template>
  <div class="space-y-6">
    <EmberPageHeaderCard title="播放中心">
      <template #actions>
        <EmberSegmentTabs
          :model-value="activeTab"
          :tabs="tabs"
          ariaLabel="播放中心分段切换"
          @change="setTab"
        />
      </template>
    </EmberPageHeaderCard>

    <component v-if="tabs.length" :is="activeComponent" embedded />
  </div>
</template>
