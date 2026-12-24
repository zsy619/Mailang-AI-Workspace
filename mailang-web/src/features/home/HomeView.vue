<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  ArrowUpRight,
  Bot as BotIcon,
  Cpu,
  MessagesSquare,
  Plus,
  Sparkles,
} from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import Avatar from '@/components/ui/Avatar.vue'
import { listBots } from '@/features/bot/api'
import { listConversations } from '@/features/chat/api'
import { listConfigs } from '@/features/settings/api'
import type { Bot, Conversation, ModelConfig } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { relativeTime } from '@/lib/utils'

const router = useRouter()
const session = useSessionStore()
const app = useAppStore()

const bots = ref<Bot[]>([])
const conversations = ref<Conversation[]>([])
const configs = ref<ModelConfig[]>([])
const loading = ref(true)

const greeting = computed(() => {
  const hour = new Date().getHours()
  if (hour < 6) return '夜深了'
  if (hour < 12) return '早上好'
  if (hour < 18) return '下午好'
  return '晚上好'
})

// 统计数字来自**工作空间的聚合计数**，不是「本次拉回多少条」。
//
// 之前用 bots.value.length：那等于「列表接口返回了几条」。
// 服务端现在默认只给一页（50 / 30），拿它当总数会在
// 超过一页时直接显示错（比如 500 个 Bot 只显示 50）。
const stats = computed(() => [
  { label: 'Bot', value: session.workspace?.bot_count ?? bots.value.length, icon: BotIcon, to: '/bots' },
  { label: '会话', value: session.workspace?.conversation_count ?? conversations.value.length, icon: MessagesSquare, to: '/chats' },
  { label: '可用模型', value: configs.value.length, icon: Cpu, to: '/settings/models' },
])

async function load() {
  loading.value = true
  try {
    const [botData, convData, configData] = await Promise.all([
      // 首页只展示最近几个 Bot。服务端默认页大小就够，显式写 8 更清楚。
      listBots({ limit: 8 }),
      listConversations({ limit: 6 }),
      listConfigs(),
    ])
    bots.value = botData
    conversations.value = convData
    configs.value = configData
  } finally {
    loading.value = false
  }
}

onMounted(() => void load())
watch(() => app.revision, () => void load())
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader :title="`${greeting}，${session.displayName}`" description="一个工作台，接管你所有的 AI 任务">
      <template #actions>
        <button type="button" class="ml-btn" @click="router.push('/bots/create')">
          <Plus :size="14" />
          新建 Bot
        </button>
        <button type="button" class="ml-btn ml-btn-primary" @click="router.push('/bots')">
          <Sparkles :size="14" />
          新建分析
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[960px] px-8 py-7 pb-16">
        <!-- stats -->
        <div class="grid gap-3 sm:grid-cols-3">
          <button
            v-for="item in stats"
            :key="item.label"
            type="button"
            class="ml-card ml-card-hover flex items-center gap-3 p-4 text-left"
            @click="router.push(item.to)"
          >
            <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-accent-soft text-accent">
              <component :is="item.icon" :size="16" />
            </span>
            <span class="flex-1">
              <span class="block text-[length:calc(19px*var(--ml-font-scale))] font-semibold leading-[var(--ml-lh-title)] text-ink">{{ item.value }}</span>
              <span class="block text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">{{ item.label }}</span>
            </span>
            <ArrowUpRight :size="14" class="text-dim2" />
          </button>
        </div>

        <!-- my bots -->
        <section class="mt-8">
          <div class="mb-3 flex items-center justify-between">
            <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">我的 Bot</h2>
            <button type="button" class="text-[length:calc(12px*var(--ml-font-scale))] text-dim transition hover:text-ink" @click="router.push('/bots')">
              查看全部
            </button>
          </div>

          <div v-if="loading" class="grid gap-3 sm:grid-cols-3">
            <div v-for="i in 3" :key="i" class="ml-skeleton h-[104px]" />
          </div>

          <div v-else-if="!bots.length" class="rounded-xl border border-dashed border-line px-4 py-8 text-center">
            <p class="text-[length:calc(12.5px*var(--ml-font-scale))] text-dim">还没有 Bot，先创建一个吧。</p>
            <button type="button" class="ml-btn ml-btn-primary mt-3" @click="router.push('/bots/create')">
              <Plus :size="14" />
              新建 Bot
            </button>
          </div>

          <div v-else class="grid gap-3 sm:grid-cols-3">
            <button
              v-for="bot in bots.slice(0, 3)"
              :key="bot.id"
              type="button"
              class="ml-card ml-card-hover flex flex-col items-start p-4 text-left"
              @click="router.push(`/bots/${bot.id}`)"
            >
              <Avatar :avatar="bot.avatar" :name="bot.name" :size="34" />
              <span class="mt-2.5 truncate text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">{{ bot.name }}</span>
              <span class="mt-0.5 line-clamp-2 text-[length:calc(11.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
                {{ bot.description || '未填写简介' }}
              </span>
              <span class="mt-2 ml-chip">{{ bot.model_display_name || '默认模型' }}</span>
            </button>
          </div>
        </section>

        <!-- recent -->
        <section class="mt-8">
          <div class="mb-3 flex items-center justify-between">
            <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">最近的会话</h2>
            <button type="button" class="text-[length:calc(12px*var(--ml-font-scale))] text-dim transition hover:text-ink" @click="router.push('/chats')">
              查看全部
            </button>
          </div>

          <div v-if="loading" class="space-y-2">
            <div v-for="i in 3" :key="i" class="ml-skeleton h-14" />
          </div>

          <div v-else-if="!conversations.length" class="rounded-xl border border-dashed border-line px-4 py-8 text-center text-[length:calc(12.5px*var(--ml-font-scale))] text-dim">
            还没有会话。选择一个 Bot 开始第一次对话。
          </div>

          <div v-else class="overflow-hidden rounded-xl border border-line bg-surface">
            <button
              v-for="conv in conversations"
              :key="conv.id"
              type="button"
              class="flex w-full items-center gap-3 border-b border-line px-3.5 py-2.5 text-left transition last:border-b-0 hover:bg-hover"
              @click="router.push(`/chats/${conv.id}`)"
            >
              <Avatar :avatar="conv.bot_avatar" :name="conv.bot_name" :size="28" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">{{ conv.title }}</span>
                <span class="block truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim">
                  {{ conv.last_message_preview || '暂无消息' }}
                </span>
              </span>
              <span class="shrink-0 text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
                {{ relativeTime(conv.last_message_at || conv.created_at) }}
              </span>
            </button>
          </div>
        </section>

        <!-- tips -->
        <section class="mt-8 rounded-xl border border-line bg-sidebar p-4">
          <div class="flex items-start gap-2.5">
            <Sparkles :size="15" class="mt-0.5 shrink-0 text-accent" />
            <div class="text-[length:calc(12px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
              当前默认模型是「麦浪演示模型」，可在
              <button type="button" class="text-accent underline-offset-2 hover:underline" @click="router.push('/settings/models')">
                设置 → 模型
              </button>
              里添加 OpenAI / DeepSeek / Anthropic 的真实 API Key，然后为每个 Bot 指定不同模型。
            </div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>
