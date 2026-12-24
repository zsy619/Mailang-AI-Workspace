<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Bot as BotIcon, MessageSquare, Pencil, Plus, Search, Settings2, Trash2 } from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import Avatar from '@/components/ui/Avatar.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import { deleteBot, listBotsPage } from './api'
import { createConversation } from '@/features/chat/api'
import type { Bot } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { useToast } from '@/lib/toast'
import { relativeTime } from '@/lib/utils'

const router = useRouter()
const app = useAppStore()
const session = useSessionStore()
const toast = useToast()

const bots = ref<Bot[]>([])
const loading = ref(true)
const query = ref('')
const deleting = ref<Bot | null>(null)
const opening = ref<string | null>(null)

// 搜索改成**服务端**搜索。
//
// 之前是客户端过滤：它要求先把**全部** Bot 拉下来。
// 而服务端现在不给全量（默认 50、上限 200），
// 客户端过滤在超过一页时就会漏结果 —— 且用户完全看不出来。
//
// 现在：输入 → 防抖 → 带 q 重新拉第一页。
const filtered = computed(() => bots.value)

const PAGE = 50
const nextCursor = ref('')
const loadingMore = ref(false)
// 总数来自工作空间的统计（不是「已加载条数」）。
const totalCount = computed(() => session.workspace?.bot_count ?? bots.value.length)
const hasMore = computed(() => nextCursor.value !== '')

let searchTimer = 0

async function load() {
  loading.value = true
  try {
    const page = await listBotsPage({ q: query.value.trim() || undefined, limit: PAGE })
    bots.value = page.items ?? []
    nextCursor.value = page.next_cursor ?? ''
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    loading.value = false
  }
}

/** 加载下一页（追加）。 */
async function loadMore() {
  if (!hasMore.value || loadingMore.value) return
  loadingMore.value = true
  try {
    const page = await listBotsPage({
      q: query.value.trim() || undefined,
      limit: PAGE,
      cursor: nextCursor.value,
    })
    bots.value = [...bots.value, ...(page.items ?? [])]
    nextCursor.value = page.next_cursor ?? ''
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    loadingMore.value = false
  }
}

// 搜索防抖：避免每敲一个字就发一次请求。
watch(query, () => {
  window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => void load(), 250)
})

onBeforeUnmount(() => window.clearTimeout(searchTimer))

async function startChat(bot: Bot) {
  opening.value = bot.id
  try {
    const conv = await createConversation({ bot_id: bot.id })
    app.bump()
    router.push(`/chats/${conv.id}`)
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    opening.value = null
  }
}

async function remove() {
  if (!deleting.value) return
  try {
    await deleteBot(deleting.value.id)
    toast.success('Bot 已删除')
    deleting.value = null
    await load()
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  }
}

onMounted(() => void load())
watch(() => app.revision, () => void load())
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="Bot" :description="`共 ${totalCount} 个智能体，可分别绑定不同模型与提示词`">
      <template #actions>
        <div class="relative">
          <Search :size="14" class="absolute left-2.5 top-1/2 -translate-y-1/2 text-dim2" />
          <input v-model="query" class="ml-input h-9 w-[200px] pl-8" placeholder="搜索 Bot" type="search" />
        </div>
        <button type="button" class="ml-btn ml-btn-primary" @click="router.push('/bots/create')">
          <Plus :size="14" />
          新建 Bot
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[960px] px-8 py-7">
        <div v-if="loading && !bots.length" class="grid gap-3 sm:grid-cols-2">
          <div v-for="i in 4" :key="i" class="ml-skeleton h-[132px]" />
        </div>

        <EmptyState
          v-else-if="!filtered.length"
          :title="query ? '没有匹配的 Bot' : '还没有 Bot'"
          :description="query ? '换个关键词试试，或者直接新建一个。' : '创建一个 Bot，绑定模型与角色设定，就能开始对话。'"
        >
          <template #icon><BotIcon :size="20" /></template>
          <template #action>
            <button type="button" class="ml-btn ml-btn-primary" @click="router.push('/bots/create')">
              <Plus :size="14" />
              新建 Bot
            </button>
          </template>
        </EmptyState>

        <div v-else class="grid gap-3 sm:grid-cols-2">
          <article v-for="bot in filtered" :key="bot.id" class="ml-card ml-card-hover group flex flex-col p-4">
            <div class="flex items-start gap-3">
              <Avatar :avatar="bot.avatar" :name="bot.name" :size="38" />
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-2">
                  <h3 class="truncate text-[length:calc(13.5px*var(--ml-font-scale))] font-semibold text-ink">{{ bot.name }}</h3>
                  <span class="ml-chip">{{ bot.model_display_name || '默认模型' }}</span>
                </div>
                <p class="mt-0.5 line-clamp-2 text-[length:calc(12px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
                  {{ bot.description || '未填写简介' }}
                </p>
              </div>
              <div class="flex shrink-0 items-center gap-0.5 opacity-0 transition group-hover:opacity-100">
                <button
                  type="button"
                  class="rounded-md p-1.5 text-dim2 transition hover:bg-hover hover:text-ink"
                  title="编辑"
                  @click="router.push(`/bots/${bot.id}`)"
                >
                  <Pencil :size="13" />
                </button>
                <button
                  type="button"
                  class="rounded-md p-1.5 text-dim2 transition hover:bg-hover hover:text-red-500"
                  title="删除"
                  @click="deleting = bot"
                >
                  <Trash2 :size="13" />
                </button>
              </div>
            </div>

            <div class="mt-3 flex flex-wrap items-center gap-1">
              <span v-for="tag in bot.tags" :key="tag" class="ml-chip">{{ tag }}</span>
            </div>

            <div class="mt-3 flex items-center justify-between border-t border-line pt-2.5">
              <span class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
                {{ bot.conversation_count }} 个会话 · {{ relativeTime(bot.updated_at) }}
              </span>
              <div class="flex items-center gap-1">
                <button type="button" class="ml-btn ml-btn-ghost ml-btn-sm text-dim" @click="router.push(`/bots/${bot.id}`)">
                  <Settings2 :size="13" />
                  配置
                </button>
                <button type="button" class="ml-btn ml-btn-sm" :disabled="opening === bot.id" @click="startChat(bot)">
                  <MessageSquare :size="13" />
                  对话
                </button>
              </div>
            </div>
          </article>
        </div>

        <!-- 加载更多：只在服务端说「还有下一页」时出现。
             没有它，一页 50 条之外的内容就永远看不到。 -->
        <div v-if="hasMore" class="mt-4 flex justify-center">
          <button type="button" class="ml-btn" :disabled="loadingMore" @click="loadMore">
            {{ loadingMore ? '加载中…' : '加载更多' }}
          </button>
        </div>
      </div>
    </div>

    <Teleport to="body">
      <div v-if="deleting" class="fixed inset-0 z-50 flex items-center justify-center p-4">
        <div class="fixed inset-0 bg-black/30 backdrop-blur-[2px]" @click="deleting = null" />
        <div class="relative z-10 w-full max-w-[400px] rounded-2xl border border-line bg-surface p-5 shadow-[var(--ml-shadow-lift)]">
          <h3 class="text-[length:calc(15px*var(--ml-font-scale))] font-semibold text-ink">删除 {{ deleting.name }}？</h3>
          <p class="mt-1.5 text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
            Bot 配置将被<span class="font-medium text-ink">永久删除，无法恢复</span>。
            历史会话会保留（含当时的 Bot 名称与头像），但无法再基于该 Bot 对话。
          </p>
          <div class="mt-5 flex justify-end gap-2">
            <button type="button" class="ml-btn" @click="deleting = null">取消</button>
            <button type="button" class="ml-btn ml-btn-danger" @click="remove">删除</button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>
