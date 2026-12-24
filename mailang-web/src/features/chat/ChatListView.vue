<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  MessageSquarePlus,
  MessagesSquare,
  Pin,
  PinOff,
  Search,
  Trash2,
} from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import Avatar from '@/components/ui/Avatar.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import RecycleBinDialog from './components/RecycleBinDialog.vue'
import ReviewInboxDialog from './components/ReviewInboxDialog.vue'
import {
  createConversation,
  deleteConversation,
  listConversationsPage,
  listPendingReviews,
  updateConversation,
} from './api'
import { listBots } from '@/features/bot/api'
import type { Bot, Conversation } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { useToast } from '@/lib/toast'
import { groupByDay, relativeTime } from '@/lib/utils'

const router = useRouter()
const app = useAppStore()
const session = useSessionStore()
const toast = useToast()

const conversations = ref<Conversation[]>([])
const bots = ref<Bot[]>([])
const loading = ref(true)
const query = ref('')
const newOpen = ref(false)
const selectedBotId = ref('')
const creating = ref(false)
const deleting = ref<Conversation | null>(null)
const recycleOpen = ref(false)
const reviewOpen = ref(false)
const pendingReviewCount = ref(0)

async function loadPendingCount() {
  try {
    pendingReviewCount.value = (await listPendingReviews(1)).length
  } catch {
    pendingReviewCount.value = 0
  }
}

// 搜索改成**服务端**搜索。
//
// 之前是客户端过滤：它要求先把全部会话拉下来。
// 服务端现在默认只给一页（30），客户端过滤在超过一页时
// 会漏结果，而用户完全看不出来。
//
// 另外还过滤了 `last_message_preview` —— 那个字段服务端不搜
// （只有 title LIKE）。保留它没有意义：它只能搜到「已加载的那一页」里的预览，
// 结果既不完整也不可预测。搜索只按标题，与后端契约一致。
const filtered = computed(() => conversations.value)

const PAGE = 30
const nextCursor = ref('')
const loadingMore = ref(false)
const hasMore = computed(() => nextCursor.value !== '')
const totalCount = computed(() => session.workspace?.conversation_count ?? conversations.value.length)

let searchTimer = 0

const grouped = computed(() => {
  const map = new Map<string, Conversation[]>()
  for (const item of filtered.value) {
    const key = groupByDay(item.last_message_at || item.created_at)
    map.set(key, [...(map.get(key) ?? []), item])
  }
  return Array.from(map.entries())
})

async function load() {
  loading.value = true
  try {
    // Bot 列表用于两件事：会话行显示 Bot 名、新建会话的用户选择器。
    //
    // 这里显式要 200（服务端上限）：选择器需要看到尽可能多的 Bot。
    // 不用默认的 50 —— 51..200 个 Bot 时会从选择器里「消失」，
    // 用户会以为那个 Bot 没了。
    //
    // 顺带一提：这也是为什么 listBots 的签名保留「返回数组」——
    // 这些场景要的是「尽量多」，不是「分页」。
    const [convPage, botData] = await Promise.all([
      listConversationsPage({ q: query.value.trim() || undefined, limit: PAGE }),
      listBots({ limit: 200 }),
    ])
    conversations.value = convPage.items ?? []
    nextCursor.value = convPage.next_cursor ?? ''
    bots.value = botData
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
    const page = await listConversationsPage({
      q: query.value.trim() || undefined,
      limit: PAGE,
      cursor: nextCursor.value,
    })
    conversations.value = [...conversations.value, ...(page.items ?? [])]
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

function openNew() {
  selectedBotId.value = bots.value[0]?.id ?? ''
  newOpen.value = true
}

async function create() {
  if (!selectedBotId.value) {
    toast.error('请先选择一个 Bot')
    return
  }
  creating.value = true
  try {
    const conv = await createConversation({ bot_id: selectedBotId.value })
    newOpen.value = false
    app.bump()
    router.push(`/chats/${conv.id}`)
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    creating.value = false
  }
}

async function togglePin(conv: Conversation) {
  try {
    await updateConversation(conv.id, { pinned: !conv.pinned })
    await load()
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  }
}

async function remove() {
  if (!deleting.value) return
  try {
    await deleteConversation(deleting.value.id)
    toast.success('会话已删除')
    deleting.value = null
    await load()
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  }
}

function onReviewed() {
  void loadPendingCount()
}

function onRestored(conv: Conversation) {
  recycleOpen.value = false
  void load()
  // 恢复后直接进这个会话，符合“我刚恢复了它”的预期
  router.push(`/chats/${conv.id}`)
}

onMounted(() => {
  void load()
  void loadPendingCount()
})
watch(() => app.revision, () => void load())
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="对话" :description="`共 ${totalCount} 个会话，按最近活动排序`">
      <template #actions>
        <div class="relative">
          <Search :size="14" class="absolute left-2.5 top-1/2 -translate-y-1/2 text-dim2" />
          <input v-model="query" class="ml-input h-9 w-[200px] pl-8" placeholder="搜索会话" type="search" />
        </div>
        <button
          type="button"
          class="ml-btn text-dim"
          title="待审核：已生成但还没确认的回答"
          @click="reviewOpen = true"
        >
          <CircleCheck :size="14" />
          <span class="hidden sm:inline">待审核</span>
          <span
            v-if="pendingReviewCount > 0"
            class="ml-0.5 rounded-full bg-accent px-1.5 text-[10px] font-medium leading-4 text-white"
          >
            {{ pendingReviewCount }}
          </span>
        </button>
        <button
          type="button"
          class="ml-btn text-dim"
          title="回收站：恢复已删除的会话"
          @click="recycleOpen = true"
        >
          <Trash2 :size="14" />
          <span class="hidden sm:inline">回收站</span>
        </button>
        <button type="button" class="ml-btn ml-btn-primary" @click="openNew">
          <MessageSquarePlus :size="14" />
          新建对话
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[960px] px-8 py-7">
        <div v-if="loading && !conversations.length" class="space-y-2">
          <div v-for="i in 5" :key="i" class="ml-skeleton h-[62px]" />
        </div>

        <EmptyState
          v-else-if="!filtered.length"
          :title="query ? '没有匹配的会话' : '还没有会话'"
          :description="query ? '换个关键词试试。' : '选择一个 Bot 开始你的第一次对话。'"
        >
          <template #icon><MessagesSquare :size="20" /></template>
          <template #action>
            <button type="button" class="ml-btn ml-btn-primary" @click="openNew">
              <MessageSquarePlus :size="14" />
              新建对话
            </button>
          </template>
        </EmptyState>

        <div v-else class="space-y-5">
          <section v-for="[day, items] in grouped" :key="day">
            <h3 class="mb-2 px-1 text-[length:calc(11px*var(--ml-font-scale))] font-semibold uppercase tracking-wide text-dim2">{{ day }}</h3>
            <div class="overflow-hidden rounded-xl border border-line bg-surface">
              <button
                v-for="conv in items"
                :key="conv.id"
                type="button"
                class="group flex w-full items-center gap-3 border-b border-line px-3.5 py-3 text-left transition last:border-b-0 hover:bg-hover"
                @click="router.push(`/chats/${conv.id}`)"
              >
                <Avatar :avatar="conv.bot_avatar" :name="conv.bot_name" :size="32" />
                <span class="min-w-0 flex-1">
                  <span class="flex items-center gap-1.5">
                    <Pin v-if="conv.pinned" :size="11" class="shrink-0 text-accent" />
                    <span class="truncate text-[length:calc(13px*var(--ml-font-scale))] font-medium text-ink">{{ conv.title }}</span>
                  </span>
                  <span class="mt-0.5 block truncate text-[length:calc(11.5px*var(--ml-font-scale))] text-dim">
                    {{ conv.last_message_preview || '暂无消息' }}
                  </span>
                </span>
                <span class="hidden shrink-0 items-center gap-2 text-[length:calc(11px*var(--ml-font-scale))] text-dim2 sm:flex">
                  <span>{{ conv.bot_name }}</span>
                  <span>·</span>
                  <span>{{ conv.message_count }} 条</span>
                  <span>·</span>
                  <span>{{ relativeTime(conv.last_message_at || conv.created_at) }}</span>
                </span>
                <span class="flex shrink-0 items-center gap-0.5 opacity-0 transition group-hover:opacity-100">
                  <span
                    class="rounded-md p-1.5 text-dim2 transition hover:bg-active hover:text-ink"
                    :title="conv.pinned ? '取消置顶' : '置顶'"
                    @click.stop="togglePin(conv)"
                  >
                    <PinOff v-if="conv.pinned" :size="13" />
                    <Pin v-else :size="13" />
                  </span>
                  <span
                    class="rounded-md p-1.5 text-dim2 transition hover:bg-active hover:text-red-500"
                    title="删除"
                    @click.stop="deleting = conv"
                  >
                    <Trash2 :size="13" />
                  </span>
                </span>
              </button>
            </div>
          </section>
        </div>

        <!-- 加载更多：只在服务端说「还有下一页」时出现。
             没有它，一页 30 条之外的会话就永远看不到。 -->
        <div v-if="hasMore" class="mt-4 flex justify-center">
          <button type="button" class="ml-btn" :disabled="loadingMore" @click="loadMore">
            {{ loadingMore ? '加载中…' : '加载更多' }}
          </button>
        </div>
      </div>
    </div>

    <ModalDialog v-model="newOpen" title="新建对话" description="选择一个 Bot，为它开启一个全新的会话">
      <div v-if="!bots.length" class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-[length:calc(12.5px*var(--ml-font-scale))] text-dim2">
        还没有可用的 Bot，请先创建一个。
      </div>
      <div v-else class="max-h-[360px] space-y-1.5 overflow-y-auto">
        <label
          v-for="bot in bots"
          :key="bot.id"
          class="flex cursor-pointer items-center gap-3 rounded-xl border px-3 py-2.5 transition"
          :class="selectedBotId === bot.id ? 'border-accent bg-accent-soft' : 'border-line hover:bg-hover'"
        >
          <input v-model="selectedBotId" type="radio" :value="bot.id" class="accent-[var(--ml-accent)]" />
          <Avatar :avatar="bot.avatar" :name="bot.name" :size="30" />
          <span class="min-w-0 flex-1">
            <span class="block truncate text-[length:calc(13px*var(--ml-font-scale))] font-medium text-ink">{{ bot.name }}</span>
            <span class="block truncate text-[length:calc(11.5px*var(--ml-font-scale))] text-dim">{{ bot.description || '未填写简介' }}</span>
          </span>
          <span class="ml-chip">{{ bot.model_display_name || '默认模型' }}</span>
        </label>
      </div>
      <template #footer>
        <button type="button" class="ml-btn" @click="newOpen = false">取消</button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="creating || !bots.length" @click="create">
          创建并进入
        </button>
      </template>
    </ModalDialog>

    <Teleport to="body">
      <div v-if="deleting" class="fixed inset-0 z-50 flex items-center justify-center p-4">
        <div class="fixed inset-0 bg-black/30 backdrop-blur-[2px]" @click="deleting = null" />
        <div class="relative z-10 w-full max-w-[400px] rounded-2xl border border-line bg-surface p-5 shadow-[var(--ml-shadow-lift)]">
          <h3 class="text-[length:calc(15px*var(--ml-font-scale))] font-semibold text-ink">删除这个会话？</h3>
          <p class="mt-1.5 text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
            「{{ deleting.title }}」将移入回收站，消息与历史都会保留，可随时恢复。
          </p>
          <div class="mt-5 flex justify-end gap-2">
            <button type="button" class="ml-btn" @click="deleting = null">取消</button>
            <button type="button" class="ml-btn ml-btn-danger" @click="remove">移入回收站</button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>

    <RecycleBinDialog v-model="recycleOpen" @restored="onRestored" />
    <ReviewInboxDialog v-model="reviewOpen" @reviewed="onReviewed" />
</template>
