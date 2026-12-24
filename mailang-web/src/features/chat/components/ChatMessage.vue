<script setup lang="ts">
import { computed, ref } from 'vue'
import { AlertCircle, Check, Copy, Info, RotateCcw } from 'lucide-vue-next'

import Avatar from '@/components/ui/Avatar.vue'
import MarkdownView from '@/components/common/MarkdownView.vue'
import MessageImages from './MessageImages.vue'
import type { Message } from '@/lib/types'
import { copyText, formatNumber } from '@/lib/utils'
import { formatCost } from '@/lib/cost'
import { useToast } from '@/lib/toast'

const props = defineProps<{
  message: Message
  botName?: string
  botAvatar?: string
  streaming?: boolean
  canRegenerate?: boolean
}>()

const emit = defineEmits<{
  regenerate: []
  review: [payload: { status: 'accepted' | 'rejected'; note: string }]
}>()

const toast = useToast()
const copied = ref(false)
const showThinking = ref(false)
const rejectOpen = ref(false)

function confirmReject(note: string) {
  emit('review', { status: 'rejected', note })
}

const thinkingContent = computed(
  () => props.message.parts.find((p) => p.part_type === 'thinking')?.content ?? '',
)
const textContent = computed(() =>
  props.message.parts
    .filter((p) => p.part_type === 'text')
    .map((p) => p.content)
    .join(''),
)
/**
 * 图片附件 id 列表。
 *
 * part_type=image 的 content 存的就是附件 id（与服务端一致）。
 * 只取 id、不存 URL：换域名或前缀时不用改数据。
 */
const imageIds = computed(() =>
  props.message.parts.filter((p) => p.part_type === 'image' && p.content).map((p) => p.content),
)

const isUser = computed(() => props.message.role === 'user')
const failed = computed(() => props.message.status === 'failed')
const cancelled = computed(() => props.message.status === 'cancelled')
const empty = computed(
  () => !textContent.value && !thinkingContent.value && imageIds.value.length === 0,
)

// 工具调用与结果：成对展示，默认折叠（细节不该抢正文的注意力）
interface ToolStep {
  call: string
  result: string
}
const toolSteps = computed<ToolStep[]>(() => {
  const calls = props.message.parts.filter((p) => p.part_type === 'tool_call')
  const results = props.message.parts.filter((p) => p.part_type === 'tool_result')
  const steps: ToolStep[] = []
  const count = Math.max(calls.length, results.length)
  for (let i = 0; i < count; i += 1) {
    steps.push({ call: calls[i]?.content ?? '', result: results[i]?.content ?? '' })
  }
  return steps
})
const showTools = ref(false)

// 有 token 但单价未知（成本为 0）时显示「未定价」，而不是误导性的 ¥0
const priced = computed(() => (props.message.cost_micros ?? 0) > 0)
const costLabel = computed(() => formatCost(props.message.cost_micros, priced.value))
const costTitle = computed(() =>
  props.message.cost_micros > 0
    ? '本次生成成本（按模型参考单价估算）'
    : '该模型未配置单价，成本无法估算；可在「设置 → 模型」查看',
)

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
        class="max-w-[85%] rounded-2xl rounded-br-md bg-hover px-4 py-2.5 text-[length:var(--ml-fs-chat)] leading-[var(--ml-lh-relaxed)] text-ink"
      >
        <!-- 图片在文字之前，与发送顺序一致 -->
        <MessageImages :ids="imageIds" :height="128" :max-width="240" />
        <p v-if="textContent" class="whitespace-pre-wrap break-words">{{ textContent }}</p>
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
          <span v-if="message.review_status === 'pending'" class="ml-chip ml-chip-accent">待审核</span>
          <span v-else-if="message.review_status === 'accepted'" class="ml-chip">已采纳</span>
          <span v-else-if="message.review_status === 'rejected'" class="ml-chip">已驳回</span>
        </div>

        <button
          v-if="toolSteps.length"
          type="button"
          class="mb-1.5 mr-3 inline-flex items-center gap-1.5 rounded-md px-1 py-0.5 text-[11.5px] text-dim2 transition hover:text-ink"
          @click="showTools = !showTools"
        >
          <Wrench :size="12" />
          {{ showTools ? '收起工具调用' : `工具调用 · ${toolSteps.length} 次` }}
        </button>
        <div v-if="showTools && toolSteps.length" class="mb-2 space-y-1.5">
          <div
            v-for="(step, index) in toolSteps"
            :key="index"
            class="rounded-lg border border-line bg-hover/50 px-2.5 py-1.5 text-[11.5px] leading-relaxed"
          >
            <div class="font-mono text-dim">{{ step.call || '调用' }}</div>
            <pre class="mt-1 max-h-[160px] overflow-auto whitespace-pre-wrap break-words text-[11px] text-dim2">{{ step.result }}</pre>
          </div>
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
          <MessageImages :ids="imageIds" :height="128" :max-width="240" />
          <MarkdownView :content="textContent" :streaming="streaming" />
          <span v-if="streaming" class="ml-caret" />
        </div>

        <div
          v-if="message.review_status === 'rejected' && message.review_note"
          class="mt-1.5 rounded-lg bg-hover px-2.5 py-1.5 text-[length:calc(11.5px*var(--ml-font-scale))] leading-relaxed text-dim"
        >
          <span class="font-medium text-ink">驳回原因：</span>{{ message.review_note }}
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
          <template v-if="message.review_status === 'pending' && !streaming">
            <button
              type="button"
              class="ml-btn ml-btn-ghost ml-btn-sm text-dim2"
              title="驳回这份回答（可填原因）"
              @click="rejectOpen = true"
            >
              <X :size="13" />
            </button>
            <button
              type="button"
              class="ml-btn ml-btn-ghost ml-btn-sm text-accent"
              title="采纳这份回答"
              @click="emit('review', { status: 'accepted', note: '' })"
            >
              <Check :size="13" />
              采纳
            </button>
          </template>
          <span v-if="message.token_usage" class="ml-1 text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
            {{ formatNumber(message.token_usage.total_tokens) }} tokens
          </span>
          <span
            v-if="message.token_usage"
            class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2"
            :title="costTitle"
          >
            · {{ costLabel }}
          </span>
        </div>
      </div>
    </div>
  </div>

  <RejectReasonDialog v-model="rejectOpen" :subject="botName" @confirm="confirmReject" />
</template>
