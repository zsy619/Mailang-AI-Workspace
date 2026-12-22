<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, Bot as BotIcon, FolderOpen, MessagesSquare } from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import Avatar from '@/components/ui/Avatar.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import { getWorkspace } from './api'
import { listBots } from '@/features/bot/api'
import { listConversations } from '@/features/chat/api'
import type { Bot, Conversation, Workspace } from '@/lib/types'
import { relativeTime } from '@/lib/utils'

const route = useRoute()
const router = useRouter()

const workspace = ref<Workspace | null>(null)
const bots = ref<Bot[]>([])
const conversations = ref<Conversation[]>([])
const loading = ref(true)
const error = ref<string | null>(null)

onMounted(async () => {
  try {
    const id = String(route.params.id ?? '')
    const [ws, botData, convData] = await Promise.all([
      getWorkspace(id),
      listBots(),
      listConversations({ limit: 10 }),
    ])
    workspace.value = ws
    bots.value = botData
    conversations.value = convData
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader :title="workspace?.name ?? '空间详情'" :description="workspace?.description || '工作空间概览'">
      <template #actions>
        <button type="button" class="ml-btn text-dim" @click="router.push('/spaces')">
          <ArrowLeft :size="14" />
          返回
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div v-if="loading" class="mx-auto max-w-[960px] space-y-3 p-8">
        <div class="ml-skeleton h-20" />
        <div class="ml-skeleton h-40" />
      </div>

      <div v-else-if="error" class="p-8">
        <EmptyState title="无法打开空间" :description="error">
          <template #icon><FolderOpen :size="20" /></template>
        </EmptyState>
      </div>

      <div v-else class="mx-auto w-full max-w-[960px] px-8 py-7 pb-16">
        <div class="grid gap-3 sm:grid-cols-2">
          <div class="ml-card flex items-center gap-3 p-4">
            <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-accent-soft text-accent">
              <BotIcon :size="16" />
            </span>
            <div>
              <div class="text-[18px] font-semibold leading-6 text-ink">{{ workspace?.bot_count ?? bots.length }}</div>
              <div class="text-[11.5px] text-dim2">Bot</div>
            </div>
          </div>
          <div class="ml-card flex items-center gap-3 p-4">
            <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-accent-soft text-accent">
              <MessagesSquare :size="16" />
            </span>
            <div>
              <div class="text-[18px] font-semibold leading-6 text-ink">
                {{ workspace?.conversation_count ?? conversations.length }}
              </div>
              <div class="text-[11.5px] text-dim2">会话</div>
            </div>
          </div>
        </div>

        <section class="mt-8">
          <h2 class="mb-3 text-[13px] font-semibold text-ink">空间内的 Bot</h2>
          <div v-if="!bots.length" class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-[12.5px] text-dim2">
            该空间还没有 Bot。
          </div>
          <div v-else class="grid gap-2 sm:grid-cols-2">
            <button
              v-for="bot in bots"
              :key="bot.id"
              type="button"
              class="ml-card ml-card-hover flex items-center gap-3 p-3 text-left"
              @click="router.push(`/bots/${bot.id}`)"
            >
              <Avatar :avatar="bot.avatar" :name="bot.name" :size="32" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[12.5px] font-medium text-ink">{{ bot.name }}</span>
                <span class="block truncate text-[11px] text-dim2">{{ bot.model_display_name || '默认模型' }}</span>
              </span>
              <span class="text-[11px] text-dim2">{{ bot.conversation_count }} 会话</span>
            </button>
          </div>
        </section>

        <section class="mt-8">
          <h2 class="mb-3 text-[13px] font-semibold text-ink">最近会话</h2>
          <div v-if="!conversations.length" class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-[12.5px] text-dim2">
            还没有会话。
          </div>
          <div v-else class="overflow-hidden rounded-xl border border-line bg-surface">
            <button
              v-for="conv in conversations"
              :key="conv.id"
              type="button"
              class="flex w-full items-center gap-3 border-b border-line px-3.5 py-2.5 text-left transition last:border-b-0 hover:bg-hover"
              @click="router.push(`/chats/${conv.id}`)"
            >
              <Avatar :avatar="conv.bot_avatar" :name="conv.bot_name" :size="26" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[12.5px] text-ink">{{ conv.title }}</span>
                <span class="block truncate text-[11px] text-dim2">{{ conv.bot_name }}</span>
              </span>
              <span class="shrink-0 text-[11px] text-dim2">{{ relativeTime(conv.last_message_at || conv.created_at) }}</span>
            </button>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>
