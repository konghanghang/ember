<script setup lang="ts">
import { Calendar, Search, Tickets, Trophy } from '@element-plus/icons-vue'

/**
 * 首页“入场之后”：列出会员在控制台里实际能做的事，名称与控制台菜单保持一致。
 */
const items = [
  { icon: Search, title: '订阅管理', description: '搜索想看的电影或剧集并提交订阅，审批通过后自动下载入库。' },
  { icon: Tickets, title: '续费中心', description: '查看账号到期时间并续期。' },
  { icon: Calendar, title: '追剧日历', description: '按日期查看在追剧集的更新。' },
  { icon: Trophy, title: '播放排行榜', description: '看看这台服务器上最近大家都在看什么。' },
]
</script>

<template>
  <section class="scroll-mt-20 border-t border-gray-300/70 px-4 py-16 sm:px-6 lg:py-20" aria-labelledby="home-after-entry">
    <div class="mx-auto max-w-[1040px]">
      <h2 id="home-after-entry" class="text-2xl font-bold text-gray-900">入场之后</h2>
      <ul class="mt-10 grid gap-x-12 gap-y-10 sm:grid-cols-2">
        <li v-for="item in items" :key="item.title" class="flex gap-4">
          <span aria-hidden="true" class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-white text-gray-900 ring-1 ring-gray-300/80">
            <el-icon :size="18"><component :is="item.icon" /></el-icon>
          </span>
          <div>
            <h3 class="font-semibold text-gray-900">{{ item.title }}</h3>
            <p class="mt-1 max-w-sm text-sm leading-6 text-gray-600">{{ item.description }}</p>
          </div>
        </li>
      </ul>
    </div>
  </section>
</template>
