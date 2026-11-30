<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import BrandMark from '@/components/common/BrandMark.vue'
import ProjectSourceLink from '@/components/common/ProjectSourceLink.vue'
import EmberSegmentTabs from '@/components/ember/layout/EmberSegmentTabs.vue'
import { useAuthStore } from '@/store/auth'
import {
  type ConsoleSectionKey,
  matchNavItem,
  visibleNavSections,
} from '@/constants/consoleNavigation'

/**
 * 控制台侧边栏。
 * 管理员通过顶部“我的 / 管理”切换两套导航，避免把个人入口和后台入口堆成一条长列表；
 * 当前分区默认跟随路由，手动切换只改变展示，不触发跳转。
 */

const route = useRoute()
const authStore = useAuthStore()

const sections = computed(() => visibleNavSections({ isAdmin: authStore.isAdmin, role: authStore.role }))
const showSectionSwitch = computed(() => sections.value.length > 1)

/** 由当前路由推断所属分区：先按导航条目匹配，未收录的后台页面按路由 meta 归入管理 */
const resolveSectionFromRoute = (): ConsoleSectionKey => {
  const matched = matchNavItem(route.path)
  if (matched) return matched.section.key
  const requiresAdmin = route.matched?.some((record) => record.meta?.role === 'admin') ?? false
  return requiresAdmin ? 'admin' : 'personal'
}

const activeSectionKey = ref<ConsoleSectionKey>(resolveSectionFromRoute())

watch(
  () => route.path,
  () => {
    activeSectionKey.value = resolveSectionFromRoute()
  },
)

const activeSection = computed(
  () => sections.value.find((section) => section.key === activeSectionKey.value) ?? sections.value[0],
)

const sectionTabs = computed(() => sections.value.map((section) => ({ key: section.key, label: section.title })))

const handleSectionChange = (key: string) => {
  if (key === 'personal' || key === 'admin') {
    activeSectionKey.value = key
  }
}

/** 高亮只给最长匹配的条目，避免 /console/subscriptions/new 同时点亮多个父级 */
const activePath = computed(() => matchNavItem(route.path)?.item.path ?? null)
const isActive = (path: string) => activePath.value === path
</script>

<template>
  <aside class="flex h-full w-64 flex-col border-r border-gray-200 bg-white">
    <div class="flex h-[72px] shrink-0 items-center px-5">
      <router-link
        to="/console/dashboard"
        class="rounded-lg cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ember"
        aria-label="返回控制台概览"
      >
        <BrandMark />
      </router-link>
    </div>

    <div v-if="showSectionSwitch" class="px-3 pb-2">
      <EmberSegmentTabs
        :model-value="activeSectionKey"
        :tabs="sectionTabs"
        stretch
        ariaLabel="切换导航分区"
        @change="handleSectionChange"
      />
    </div>

    <nav v-if="activeSection" class="flex-1 overflow-y-auto px-3 pb-4" :aria-label="`${activeSection.title}导航`">
      <div v-for="(group, groupIndex) in activeSection.groups" :key="group.title ?? groupIndex" class="mt-4 first:mt-2">
        <h3 v-if="group.title" class="mb-1 px-3 text-xs font-semibold text-gray-400">
          {{ group.title }}
        </h3>
        <ul class="space-y-0.5">
          <li v-for="item in group.items" :key="item.path">
            <router-link
              :to="item.path"
              class="group relative flex items-center rounded-lg px-3 py-2.5 text-sm transition-colors cursor-pointer"
              :class="isActive(item.path)
                ? 'bg-ember/10 font-semibold text-ember'
                : 'text-gray-600 hover:bg-gray-50 hover:text-gray-900'"
              :aria-current="isActive(item.path) ? 'page' : undefined"
            >
              <span
                v-if="isActive(item.path)"
                class="absolute left-0 top-1/2 h-6 w-1 -translate-y-1/2 rounded-r-full bg-ember"
                aria-hidden="true"
              ></span>
              <el-icon :size="18" :class="isActive(item.path) ? 'text-ember' : 'text-gray-400 group-hover:text-gray-500'">
                <component :is="item.icon" />
              </el-icon>
              <span class="ml-3">{{ item.title }}</span>
            </router-link>
          </li>
        </ul>
      </div>
    </nav>

    <div class="shrink-0 border-t border-gray-100 p-4">
      <div class="flex justify-center">
        <ProjectSourceLink />
      </div>
    </div>
  </aside>
</template>
