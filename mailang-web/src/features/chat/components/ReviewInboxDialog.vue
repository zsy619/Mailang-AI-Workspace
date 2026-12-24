<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Check, Loader2, X } from 'lucide-vue-next'

import Avatar from '@/components/ui/Avatar.vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import RejectReasonDialog from './RejectReasonDialog.vue'
import { listPendingReviews, setMessageReview } from '../api'
import type { ReviewItem } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useToast } from '@/lib/toast'
import { relativeTime } from '@/lib/utils'

const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; reviewed: [] }>()

const router = useRouter()
const app = useAppStore()
const toast = useToast()

const items = ref<ReviewItem[]>([])
const loading = ref(false)
const error = ref<string | null>(null)
const acting = ref<string | null>(null)
const rejectTarget = ref<ReviewItem | null>(null)
const rejectOpen = ref(false)

const hasItems = computed(() => items.value.length > 0)

async function load() {
  loading.value = true
  error.value = null
  try {
    items.value = await listPendingReviews(50)
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

async function decide(item: ReviewItem, status: 'accepted' | 'rejected', note = '') {
  acting.value = item.message_id
  try {
    await setMessageReview(item.message_id, status, note)
    items.value = items.value.filter((i) => i.message_id !== item.message_id)
    toast.success(status === 'accepted' ? '已采纳' : '已驳回')
    emit('reviewed')
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    acting.value = null
  }
}

function askReject(item: ReviewItem) {
  rejectTarget.value = item
  rejectOpen.value = true
}

function confirmReject(note: string) {
  if (rejectTarget.value) void decide(rejectTarget.value, 'rejected', note)
  rejectTarget.value = null
}

function openConversation(item: ReviewItem) {
  emit('update:modelValue', false)
  router.push(`/chats/${item.conversation_id}`)
}

onMounted(() => {
  if (props.modelValue) void load()
})
watch(
  () => props.modelValue,
  (open) => {
    if (open) void load()
  },
)
</script>

<template>
  <ModalDialog
    :model-value="modelValue"
    title="待审核"
    description="这些回答已经生成完毕，但还没有人确认是否可用"
    :width="640"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div v-if="loading && !hasItems" class="space-y-2">
      <div v-for="i in 3" :key="i" class="ml-skeleton h-20" />
    </div>

    <div
      v-else-if="error"
      class="rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-[12px] text-red-600 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-400"
    >
      读取失败：{{ error }}
    </div>

    <div v-else-if="!hasItems" class="rounded-xl border border-dashed border-line px-4 py-10 text-center">
      <Check :size="18" class="mx-auto mb-2 text-dim2" />
      <p class="text-[12.5px] text-dim">没有待审核的回答。</p>
      <p class="mt-1 text-[11.5px] text-dim2">
        在 Bot 详情里打开「生成后需人工确认」，新回答就会出现在这里。
      </p>
    </div>

    <ul v-else class="max-h-[440px] space-y-2 overflow-y-auto">
      <li v-for="item in items" :key="item.message_id" class="rounded-xl border border-line px-3 py-2.5">
        <div class="flex items-center gap-2">
          <Avatar :avatar="item.bot_avatar" :name="item.bot_name" :size="24" />
          <span class="min-w-0 flex-1 truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">
            {{ item.conversation_title || '未命名会话' }}
          </span>
          <span class="shrink-0 text-[10.5px] text-dim2">{{ relativeTime(item.created_at) }}</span>
        </div>

        <p class="mt-1.5 line-clamp-2 text-[11.5px] leading-relaxed text-dim">
          {{ item.excerpt || '（无文本内容）' }}
        </p>

        <div class="mt-2 flex items-center gap-1.5">
          <button type="button" class="ml-btn ml-btn-sm text-dim" @click="openConversation(item)">
            查看原文
          </button>
          <span class="ml-auto flex items-center gap-1.5">
            <button
              type="button"
              class="ml-btn ml-btn-sm text-dim"
              :disabled="acting === item.message_id"
              @click="askReject(item)"
            >
              <Loader2 v-if="acting === item.message_id" :size="12" class="animate-spin" />
              <X v-else :size="12" />
              驳回
            </button>
            <button
              type="button"
              class="ml-btn ml-btn-sm"
              :disabled="acting === item.message_id"
              @click="decide(item, 'accepted')"
            >
              <Check :size="12" />
              采纳
            </button>
          </span>
        </div>
      </li>
    </ul>

    <template #footer>
      <p class="mr-auto text-[10.5px] leading-relaxed text-dim2">
        采纳与驳回是验收记录，不改变回答的生成状态，也不会删除内容。
      </p>
      <button type="button" class="ml-btn" @click="emit('update:modelValue', false)">关闭</button>
    </template>
  </ModalDialog>

  <RejectReasonDialog
    v-model="rejectOpen"
    :subject="rejectTarget?.conversation_title"
    @confirm="confirmReject"
  />
</template>
