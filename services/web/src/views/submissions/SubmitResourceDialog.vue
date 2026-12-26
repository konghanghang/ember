<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import EmberFormDialog from '@/components/ember/forms/EmberFormDialog.vue'
import { submitResource } from '@/api/resourceSubmissions'
import { useAuthStore } from '@/store/auth'
import type { Submission } from '@/types/api'

const props = defineProps<{ basePoints: number; refreshing: boolean }>()
const emit = defineEmits<{ close: []; submitted: []; refresh: [] }>()
const auth = useAuthStore()
const form = reactive({
  shareText: '', password: '', title: '', mediaType: '' as Submission['mediaType'] | '', tmdbId: '', note: '',
})
const submitting = ref(false)
let active = true
onBeforeUnmount(() => { active = false })

// 只把有效分享地址的参数作为填写提示，不在粘贴时访问 115。
const parsed = computed(() => {
  const text = form.shareText.trim()
  const link = /(?:https?:\/\/)?(?:www\.)?115(?:cdn|vod)?\.com\/s\/[a-z0-9]+\/?(?:\?[^\s\p{Script=Han}，。；：、【】（）<>「」"']+)?/iu.exec(text)
  if (!link) return null
  const url = new URL(link[0].includes('://') ? link[0] : 'https://' + link[0])
  const password = url.searchParams.get('password') || text.match(/(?:提取码|访问码|接收码|密码)[\s:：]+([a-z0-9]+)/i)?.[1] || ''
  const title = text.slice(0, link.index).replace(/(?:分享链接|链接)\s*[:：]?\s*$/u, '').trim()
    .split('\n')[0]?.replace(/^(?:分享|文件名|资源名称)\s*[:：]\s*/, '').trim() || ''
  return { code: url.pathname, password, title }
})

/** 更换链接时刷新自动填入的值，保留用户主动修改过的标题。 */
function updateText(value: string) {
  const old = parsed.value
  form.shareText = value
  if (!form.title || form.title === old?.title) form.title = parsed.value?.title.slice(0, 200) || ''
  if (!form.password || form.password === old?.password || old?.code !== parsed.value?.code) form.password = parsed.value?.password || ''
}

/** 分值变化时保留草稿并刷新额度，要求按新分值再次确认。 */
async function submit() {
  if (!active || !auth.isUser || props.refreshing || submitting.value) return
  if (!parsed.value) return ElMessage.warning('请输入有效的 115 分享链接')
  if (!form.title.trim() || !form.mediaType) return ElMessage.warning('请填写资源名称并选择类型')
  const tmdb = form.tmdbId.trim()
  if (tmdb && (!/^[1-9]\d*$/.test(tmdb) || !Number.isSafeInteger(Number(tmdb)))) {
    return ElMessage.warning('TMDB ID 必须为正整数')
  }
  submitting.value = true
  try {
    await submitResource({
      shareText: form.shareText.trim(), title: form.title.trim(), mediaType: form.mediaType,
      password: form.password.trim() || undefined, tmdbId: tmdb ? Number(tmdb) : undefined,
      note: form.note.trim() || undefined, basePoints: props.basePoints,
    })
    if (!active) return
    ElMessage.success('投稿已提交')
    emit('submitted')
  } catch (error) {
    const status = (error as { response?: { status?: number } })?.response?.status
    if (active && (status === 409 || status === 429 || status === 403)) emit('refresh')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <EmberFormDialog :model-value="true" title="新建投稿" width="680px" :close-on-click-modal="false"
    :show-close="!submitting" :close-on-press-escape="!submitting" @update:model-value="emit('close')">
    <el-form label-position="top" :disabled="submitting" @submit.prevent>
      <el-form-item label="115 分享内容" required>
        <el-input class="input-ember" type="textarea" data-test="share" :rows="3" :maxlength="4096"
          placeholder="粘贴分享链接或完整分享文本" :model-value="form.shareText" @update:model-value="updateText" />
      </el-form-item>
      <div class="grid gap-x-4 sm:grid-cols-[minmax(0,1fr)_10rem]">
        <el-form-item label="资源名称" required>
          <el-input v-model="form.title" class="input-ember" data-test="title" :maxlength="200" />
        </el-form-item>
        <el-form-item label="提取码">
          <el-input v-model="form.password" class="input-ember" data-test="password" :maxlength="32" autocomplete="off" />
        </el-form-item>
        <el-form-item label="资源类型" required>
          <el-select v-model="form.mediaType" class="form-select" data-test="type" placeholder="选择类型">
            <el-option label="电影" value="movie" />
            <el-option label="剧集" value="tv" />
            <el-option label="其他" value="other" />
          </el-select>
        </el-form-item>
        <el-form-item label="TMDB ID（选填）">
          <el-input v-model="form.tmdbId" class="input-ember" inputmode="numeric" />
        </el-form-item>
      </div>
      <el-form-item label="投稿说明（选填）">
        <el-input v-model="form.note" class="input-ember" type="textarea" :rows="2" :maxlength="500" />
      </el-form-item>
      <p class="text-sm text-gray-600">审核通过后获得 {{ basePoints }} 积分</p>
    </el-form>
    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="cursor-pointer rounded-xl border border-gray-200 bg-white px-4 py-2.5 text-sm"
          :disabled="submitting" @click="emit('close')">取消</button>
        <button type="button" class="btn-ember cursor-pointer rounded-xl px-4 py-2.5 text-sm font-semibold"
          :disabled="submitting || refreshing" @click="submit">{{ submitting ? '验证分享中' : '提交投稿' }}</button>
      </div>
    </template>
  </EmberFormDialog>
</template>
