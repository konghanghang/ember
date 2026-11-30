<script setup lang="ts">
const currentYear = new Date().getFullYear()
</script>

<template>
  <footer class="border-t border-gray-300/70 px-4 py-8 sm:px-6">
    <div class="mx-auto max-w-6xl text-sm text-gray-500">
      <p>&copy; {{ currentYear }} Ember Project，开源的 Emby 用户管理系统</p>
    </div>
  </footer>
</template>
