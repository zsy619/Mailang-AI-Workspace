<script setup lang="ts">
import { computed, ref } from 'vue'
import { AlertCircle, Check, Copy, Info, RotateCcw } from 'lucide-vue-next'

import Avatar from '@/components/ui/Avatar.vue'
import MarkdownView from '@/components/common/MarkdownView.vue'
import type { Message } from '@/lib/types'
import { copyText, formatNumber } from '@/lib/utils'
import { useToast } from '@/lib/toast'

const props = defineProps<{
  message: Message
  botName?: string
  botAvatar?: string
  streaming?: boolean
  canRegenerate?: boolean
}>()

const emit = defineEmits<{ regenerate: [] }>()

const toast = useToast()
const copied = ref(false)
const showThinking = ref(false)

const thinkingContent = computed(
  () => props.message.parts.find((p) => p.part_type === 'thinking')?.content ?? '',
)
const textContent = computed(() =>
  props.message.parts
    .filter((p) => p.part_type === 'text')
    .map((p) => p.content)
    .join(''),
)
const isUser = computed(() => props.message.role === 'user')
const failed = computed(() => props.message.status === 'failed')
const cancelled = computed(() => props.message.status === 'cancelled')
const empty = computed(() => !textContent.value && !thinkingContent.value)

async function copy() {
  if (await copyText(textContent.value)) {
    copied.value = true
    toast.success('已复制')
    window.setTimeout(() => (copied.value = false), 1600)
  }
}
</script>

<template>
  <div class="ml-fade-in">
    <!-- user -->
    <div v-if="isUser" class="flex justify-end">
      <div
        class="max-w-[85%] whitespace-pre-wrap break-words rounded-2xl rounded-br-md bg-hover px-4 py-2.5 text-[length:var(--ml-fs-chat)] leading-[var(--ml-lh-relaxed)] text-ink"
      >
        {{ textContent }}
      </div>
    </div>

    <!-- assistant -->
    <div v-else class="group/message flex gap-3">
      <Avatar :avatar="botAvatar" :name="botName" :size="30" class="mt-0.5" />
      <div class="min-w-0 flex-1">
        <div class="mb-1.5 flex items-center gap-2">
          <span class="text-[length:var(--ml-fs-chat-meta)] font-medium text-ink">{{ botName || '麦浪 AI' }}</span>
          <span v-if="message.model_name" class="ml-chip">{{ message.model_name }}</span>
          <span v-if="cancelled" class="ml-chip">已停止</span>
        </div>

        <button
          v-if="thinkingContent"
          type="button"
          class="mb-1.5 inline-flex items-center gap-1.5 rounded-md px-1 py-0.5 text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2 transition hover:text-ink"
          @click="showThinking = !showThinking"
        >
          <Info :size="12" />
          {{ showThinking ? '收起思考过程' : '查看思考过程' }}
        </button>
        <div
          v-if="thinkingContent && showThinking"
          class="mb-2 whitespace-pre-wrap rounded-lg border border-line bg-hover/60 px-3 py-2 text-[length:calc(12px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim"
        >
          {{ thinkingContent }}
        </div>

        <div v-if="empty && streaming" class="flex items-center gap-1.5 py-1">
          <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-dim2" />
          <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-dim2 [animation-delay:150ms]" />
          <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-dim2 [animation-delay:300ms]" />
        </div>

        <div v-else class="relative">
          <MarkdownView :content="textContent" :streaming="streaming" />
          <span v-if="streaming" class="ml-caret" />
        </div>

        <div v-if="failed" class="mt-2 flex items-start gap-2 rounded-lg border border-red-200 bg-red-50 px-2.5 py-2 text-[length:calc(12px*var(--ml-font-scale))] text-red-600 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-400">
          <AlertCircle :size="13" class="mt-0.5 shrink-0" />
          <span class="flex-1 leading-[var(--ml-lh-relaxed)]">{{ message.error || '生成失败，请检查模型配置后重试。' }}</span>
        </div>

        <div v-if="!streaming && !empty" class="mt-1.5 flex items-center gap-1 opacity-0 transition group-hover/message:opacity-100 hover:opacity-100">
          <button
            type="button"
            class="ml-btn ml-btn-ghost ml-btn-sm text-dim2"
            :title="copied ? '已复制' : '复制'"
            @click="copy"
          >
            <Check v-if="copied" :size="13" />
            <Copy v-else :size="13" />
          </button>
          <button
            v-if="canRegenerate"
            type="button"
            class="ml-btn ml-btn-ghost ml-btn-sm text-dim2"
            title="重新生成"
            @click="emit('regenerate')"
          >
            <RotateCcw :size="13" />
          </button>
          <span v-if="message.token_usage" class="ml-1 text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
            {{ formatNumber(message.token_usage.total_tokens) }} tokens
          </span>
        </div>
      </div>
    </div>
  </div>
</template>
