<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeft,
  Check,
  MessageSquarePlus,
  Activity,
  MoreHorizontal,
  Pencil,
  Sparkles,
  Trash2,
  X,
} from 'lucide-vue-next'

import Avatar from '@/components/ui/Avatar.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import ChatInput from './components/ChatInput.vue'
import ChatMessage from './components/ChatMessage.vue'
import ModelSelector from './components/ModelSelector.vue'
import RunDetailDrawer from './components/RunDetailDrawer.vue'
import TurnNavigator from './components/TurnNavigator.vue'
import { deleteConversation, getConversation, setMessageReview, updateConversation } from './api'
import { useChat } from './composables/useChat'
import { getBot } from '@/features/bot/api'
import { listConfigs } from '@/features/settings/api'
import type { Bot, Conversation, ModelConfig, TurnItem } from '@/lib/types'
import { configsByCategory } from '@/lib/models'
import { useAppStore } from '@/stores/app'
import { formatCostCompact } from '@/lib/cost'
import { useToast } from '@/lib/toast'

const route = useRoute()
const router = useRouter()
const app = useAppStore()
const toast = useToast()

const conversationId = computed(() => String(route.params.id ?? ''))
const conversation = ref<Conversation | null>(null)
const bot = ref<Bot | null>(null)
const configs = ref<ModelConfig[]>([])
const selectedConfigId = ref('')
const selectedImageConfigId = ref('')
const selectedVideoConfigId = ref('')
const modelsReady = ref(false)
const chatConfigs = computed(() => configsByCategory(configs.value, 'chat'))
const imageConfigs = computed(() => configsByCategory(configs.value, 'image'))
const videoConfigs = computed(() => configsByCategory(configs.value, 'video'))
const loading = ref(true)
const loadError = ref<string | null>(null)

const scrollEl = ref<HTMLElement | null>(null)
const inputRef = ref<InstanceType<typeof ChatInput> | null>(null)

const menuOpen = ref(false)
const runDrawerOpen = ref(false)
const runRefreshKey = ref(0)
const renaming = ref(false)
const titleDraft = ref('')
const confirmDelete = ref(false)

const chat = useChat()

/** 步骤导航：每个用户提问一个锚点，点击平滑滚动定位。 */
const anchors = new Map<string, HTMLElement>()
const activeTurnId = ref<string | null>(null)
let scrollFrame = 0

function setAnchor(id: string, el: HTMLElement | null) {
  if (el) anchors.set(id, el)
  else anchors.delete(id)
}

const turns = computed<TurnItem[]>(() =>
  chat.messages.value
    .filter((m) => m.role === 'user')
    .map((m, i) => ({
      id: m.id,
      index: i + 1,
      label:
        (m.parts.find((p) => p.part_type === 'text')?.content ?? '')
          .replace(/\s+/g, ' ')
          .trim()
          .slice(0, 40) || `第 ${i + 1} 个提问`,
    })),
)

function updateActiveTurn() {
  const el = scrollEl.value
  if (!el || !turns.value.length) {
    activeTurnId.value = null
    return
  }
  const threshold = el.getBoundingClientRect().top + 96
  let current = turns.value[0].id
  for (const turn of turns.value) {
    const node = anchors.get(turn.id)
    if (!node) continue
    if (node.getBoundingClientRect().top <= threshold) current = turn.id
    else break
  }
  activeTurnId.value = current
}

function onScroll() {
  if (scrollFrame) return
  scrollFrame = window.requestAnimationFrame(() => {
    scrollFrame = 0
    updateActiveTurn()
  })
}

function jumpTo(id: string) {
  const node = anchors.get(id)
  if (!node) return
  node.scrollIntoView({ behavior: 'smooth', block: 'start' })
  activeTurnId.value = id
}

// 会话累计成本：后端已在会话 DTO 里聚合，流式结束后会重新拉取。
// 会话累计成本：已落库的聚合值 + 本轮还没重新拉取的部分。
const sessionCost = computed(() =>
  formatCostCompact((conversation.value?.total_cost_micros ?? 0) + chat.lastCostMicros.value),
)

const currentModelName = computed(
  () => configs.value.find((c) => c.id === selectedConfigId.value)?.display_name ?? '',
)

/**
 * 当前选中的模型能不能读图。
 *
 * 用能力位判断，而不是「试了再说」：让用户先传图、再被后端 400，
 * 是白白浪费一次上传与等待。
 *
 * 找不到配置时按「不支持」处理（保守）：宁可禁用按钮，
 * 也不要让用户传完才发现不能用。
 */
const currentModelSupportsVision = computed(
  () => configs.value.find((c) => c.id === selectedConfigId.value)?.capabilities?.vision === true,
)

const suggestions = computed(() => {
  const tags = bot.value?.tags ?? []
  const base = [
    '用三句话说明你擅长解决什么问题',
    '把这个想法拆成可执行的三步',
    '指出我这个方案里最大的风险',
  ]
  if (tags.includes('研发')) base[2] = '帮我评估这个技术方案的风险与取舍'
  if (tags.includes('产品')) base[1] = '帮我拆一个下周就能验证的产品假设'
  if (tags.includes('写作')) base[1] = '把这段话改得更简洁有力'
  return base
})

async function bootstrap() {
  loading.value = true
  loadError.value = null
  modelsReady.value = false
  try {
    conversation.value = await getConversation(conversationId.value)
    const [botData, configData] = await Promise.all([getBot(conversation.value.bot_id), listConfigs()])
    bot.value = botData
    configs.value = configData
    selectedConfigId.value =
      conversation.value.model_config_id ||
      botData.model_config_id ||
      configData.find((c) => (c.category === 'chat' || !c.category) && c.is_default)?.id ||
      configData.find((c) => c.category === 'chat' || !c.category)?.id ||
      ''
    selectedImageConfigId.value = conversation.value.image_model_config_id || botData.image_model_config_id || ''
    selectedVideoConfigId.value = conversation.value.video_model_config_id || botData.video_model_config_id || ''
    modelsReady.value = true
    await chat.load(conversationId.value)
    await scrollToBottom('auto')
    void nextTick(() => inputRef.value?.focus())
    void nextTick(updateActiveTurn)
  } catch (err) {
    loadError.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

function isNearBottom(): boolean {
  const el = scrollEl.value
  if (!el) return true
  return el.scrollHeight - el.scrollTop - el.clientHeight < 140
}

async function scrollToBottom(behavior: ScrollBehavior = 'smooth') {
  await nextTick()
  const el = scrollEl.value
  if (el) el.scrollTo({ top: el.scrollHeight, behavior })
}

const streamedLength = computed(() =>
  chat.messages.value.reduce(
    (total, m) => total + m.parts.reduce((sum, p) => sum + p.content.length, 0),
    0,
  ),
)

watch(streamedLength, () => {
  if (isNearBottom()) void scrollToBottom('auto')
  void nextTick(updateActiveTurn)
})

watch(
  () => chat.streaming.value,
  async (streaming, wasStreaming) => {
    if (wasStreaming && !streaming) {
      // The server is authoritative: re-sync once the run ends so the rendered
      // transcript always matches what was persisted (including dropped deltas).
      await chat.load(conversationId.value)
      await refreshConversation()
      runRefreshKey.value += 1
      app.bump()
      if (conversation.value?.title === '新对话') await refreshConversation()
    }
  },
)

watch(
  () => chat.error.value,
  (message) => {
    if (message) toast.error(message)
  },
)

async function refreshConversation() {
  try {
    conversation.value = await getConversation(conversationId.value)
  } catch {
    /* ignore */
  }
}

async function persistConversationModels() {
  if (!modelsReady.value || !conversation.value) return
  try {
    conversation.value = await updateConversation(conversationId.value, {
      model_config_id: selectedConfigId.value,
      image_model_config_id: selectedImageConfigId.value,
      video_model_config_id: selectedVideoConfigId.value,
    })
  } catch (err) {
    toast.error((err as Error).message)
  }
}

watch([selectedConfigId, selectedImageConfigId, selectedVideoConfigId], () => {
  void persistConversationModels()
})

async function onSend(content: string, attachmentIds: string[] = []) {
  await chat.send(conversationId.value, content, selectedConfigId.value || undefined, attachmentIds)
  if (conversation.value?.title === '新对话') await refreshConversation()
}

async function onReview(messageId: string, payload: { status: 'accepted' | 'rejected'; note: string }) {
  try {
    const updated = await setMessageReview(messageId, payload.status, payload.note)
    const index = chat.messages.value.findIndex((m) => m.id === messageId)
    if (index >= 0) {
      chat.messages.value[index].review_status = updated.review_status
      chat.messages.value[index].reviewed_at = updated.reviewed_at
    }
    toast.success(payload.status === 'accepted' ? '已采纳' : '已驳回')
  } catch (err) {
    toast.error((err as Error).message)
  }
}

async function onRegenerate(messageId: string) {
  await chat.regenerate(conversationId.value, messageId, selectedConfigId.value || undefined)
}

function useSuggestion(text: string) {
  inputRef.value?.setContent(text)
}

async function newConversation() {
  if (!bot.value) return
  const { createConversation } = await import('./api')
  const conv = await createConversation({ bot_id: bot.value.id })
  app.bump()
  router.push(`/chats/${conv.id}`)
}

function startRename() {
  titleDraft.value = conversation.value?.title ?? ''
  renaming.value = true
  menuOpen.value = false
}

async function submitRename() {
  const title = titleDraft.value.trim()
  if (!title || !conversation.value) {
    renaming.value = false
    return
  }
  try {
    conversation.value = await updateConversation(conversation.value.id, { title })
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    renaming.value = false
  }
}

async function removeConversation() {
  if (!conversation.value) return
  try {
    await deleteConversation(conversation.value.id)
    app.bump()
    toast.success('会话已删除')
    router.push('/chats')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    confirmDelete.value = false
  }
}

function closeMenu() {
  menuOpen.value = false
}

onMounted(() => {
  void bootstrap()
  document.addEventListener('click', closeMenu)
})

watch(conversationId, () => {
  void bootstrap()
})

onBeforeUnmount(() => {
  document.removeEventListener('click', closeMenu)
  if (scrollFrame) window.cancelAnimationFrame(scrollFrame)
})

</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <!-- header -->
    <header class="group flex h-16 shrink-0 items-center gap-3 border-b border-line px-4 lg:px-6">
      <button type="button" class="ml-btn ml-btn-ghost ml-btn-sm text-dim" title="返回对话列表" @click="router.push('/chats')">
        <ArrowLeft :size="16" />
      </button>

      <Avatar :avatar="bot?.avatar ?? conversation?.bot_avatar" :name="bot?.name ?? conversation?.bot_name" :size="30" />
      <div class="min-w-0 flex-1">
        <div v-if="renaming" class="flex items-center gap-1.5">
          <input
            v-model="titleDraft"
            class="ml-input h-7 max-w-[320px] text-[length:calc(13px*var(--ml-font-scale))]"
            autofocus
            @keydown.enter="submitRename"
            @keydown.esc="renaming = false"
          />
          <button type="button" class="ml-btn ml-btn-ghost ml-btn-sm" @click="submitRename">
            <Check :size="14" />
          </button>
          <button type="button" class="ml-btn ml-btn-ghost ml-btn-sm" @click="renaming = false">
            <X :size="14" />
          </button>
        </div>
        <div v-else class="flex min-w-0 items-center gap-1.5">
          <h1 class="truncate text-[length:calc(14px*var(--ml-font-scale))] font-semibold text-ink">
            {{ conversation?.title || '对话' }}
          </h1>
          <button
            v-if="conversation"
            type="button"
            class="rounded p-1 text-dim2 opacity-0 transition hover:bg-hover hover:text-ink focus:opacity-100 group-hover:opacity-100"
            title="重命名"
            @click="startRename"
          >
            <Pencil :size="12" />
          </button>
        </div>
        <p class="truncate text-[length:var(--ml-fs-chat-meta)] text-dim2">
          {{ bot?.name || conversation?.bot_name }} · {{ bot?.description || 'AI 助手' }}
          <span class="ml-1 text-dim2">· 累计 {{ sessionCost }}</span>
        </p>
      </div>

      <ModelSelector v-model="selectedConfigId" :configs="chatConfigs" :disabled="chat.streaming.value" label="模型" />
      <ModelSelector
        v-if="imageConfigs.length"
        v-model="selectedImageConfigId"
        :configs="imageConfigs"
        :disabled="chat.streaming.value"
        label="图像"
      />
      <ModelSelector
        v-if="videoConfigs.length"
        v-model="selectedVideoConfigId"
        :configs="videoConfigs"
        :disabled="chat.streaming.value"
        label="视频"
      />
      <button
        type="button"
        class="ml-btn ml-btn-sm text-dim"
        title="运行详情：每次生成的模型、用量、成本与失败原因"
        @click="runDrawerOpen = true"
      >
        <Activity :size="14" />
        <span class="hidden sm:inline">运行</span>
      </button>
      <button type="button" class="ml-btn ml-btn-sm text-dim" title="在同一 Bot 下新建会话" @click="newConversation">
        <MessageSquarePlus :size="14" />
        <span class="hidden sm:inline">新会话</span>
      </button>

      <div class="relative">
        <button
          type="button"
          class="ml-btn ml-btn-ghost ml-btn-sm text-dim"
          @click.stop="menuOpen = !menuOpen"
        >
          <MoreHorizontal :size="16" />
        </button>
        <div
          v-if="menuOpen"
          class="absolute right-0 top-[calc(100%+6px)] z-30 w-[168px] overflow-hidden rounded-xl border border-line bg-surface p-1 shadow-[var(--ml-shadow-lift)]"
          @click.stop
        >
          <button type="button" class="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[length:calc(12.5px*var(--ml-font-scale))] transition hover:bg-hover" @click="startRename">
            <Pencil :size="13" /> 重命名会话
          </button>
          <button type="button" class="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-[length:calc(12.5px*var(--ml-font-scale))] text-red-500 transition hover:bg-hover" @click="confirmDelete = true; menuOpen = false">
            <Trash2 :size="13" /> 移入回收站
          </button>
        </div>
      </div>
    </header>

    <!-- body -->
    <div v-if="loadError" class="flex flex-1 items-center justify-center p-8">
      <EmptyState title="无法打开这个会话" :description="loadError">
        <template #icon><Sparkles :size="20" /></template>
        <template #action>
          <button type="button" class="ml-btn" @click="router.push('/chats')">返回对话列表</button>
        </template>
      </EmptyState>
    </div>

    <template v-else>
      <div class="relative min-h-0 flex-1">
        <div ref="scrollEl" class="h-full overflow-y-auto" @scroll.passive="onScroll">
          <div class="mx-auto w-full max-w-[820px] px-5 py-6 lg:px-8">
          <div v-if="loading" class="space-y-4">
            <div class="ml-skeleton h-16 w-2/3" />
            <div class="ml-skeleton h-28 w-full" />
          </div>

          <!-- empty state -->
          <div v-else-if="!chat.messages.value.length" class="flex flex-col items-center justify-center py-16 text-center">
            <Avatar :avatar="bot?.avatar" :name="bot?.name" :size="52" />
            <h2 class="mt-4 text-[length:calc(19px*var(--ml-font-scale))] font-semibold text-ink">{{ bot?.name || '麦浪 AI' }}</h2>
            <p class="mt-1.5 max-w-[460px] text-[length:calc(13px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
              {{ bot?.welcome_message || '有什么可以帮你的？直接开始对话吧。' }}
            </p>
            <div class="mt-6 grid w-full max-w-[520px] gap-2">
              <button
                v-for="s in suggestions"
                :key="s"
                type="button"
                class="rounded-xl border border-line bg-surface px-3.5 py-2.5 text-left text-[length:calc(12.5px*var(--ml-font-scale))] text-dim transition hover:border-accent/40 hover:bg-hover hover:text-ink"
                @click="useSuggestion(s)"
              >
                {{ s }}
              </button>
            </div>
          </div>

          <!-- messages -->
          <div v-else class="space-y-6">
            <button
              v-if="chat.hasMore.value"
              type="button"
              class="mx-auto block text-[length:calc(12px*var(--ml-font-scale))] text-dim2 transition hover:text-ink"
              @click="chat.loadOlder(conversationId)"
            >
              加载更早的消息
            </button>
            <div
              v-for="(msg, index) in chat.messages.value"
              :key="msg.id"
              :ref="(el) => setAnchor(msg.id, el as HTMLElement | null)"
              class="scroll-mt-4"
            >
              <ChatMessage
                :message="msg"
                :bot-name="bot?.name"
                :bot-avatar="bot?.avatar"
                :streaming="chat.streaming.value && index === chat.messages.value.length - 1 && msg.role === 'assistant'"
                :can-regenerate="msg.role === 'assistant' && !chat.streaming.value && index === chat.messages.value.length - 1"
                @regenerate="onRegenerate(msg.id)"
                @review="onReview(msg.id, $event)"
              />
            </div>
          </div>
        </div>
      </div>

      <TurnNavigator :turns="turns" :active-id="activeTurnId" @jump="jumpTo" />
    </div>

      <!-- composer -->
      <div class="shrink-0 px-5 pb-4 pt-2 lg:px-8">
        <ChatInput
          ref="inputRef"
          :streaming="chat.streaming.value"
          :disabled="loading || !!loadError"
          :model-name="currentModelName"
          :vision-enabled="currentModelSupportsVision"
          @send="onSend"
          @stop="chat.stop()"
        />
      </div>
    </template>

    <!-- delete confirm -->
    <RunDetailDrawer
      v-model="runDrawerOpen"
      :conversation-id="conversationId"
      :refresh-key="runRefreshKey"
    />

    <Teleport to="body">
      <div v-if="confirmDelete" class="fixed inset-0 z-50 flex items-center justify-center p-4">
        <div class="fixed inset-0 bg-black/30 backdrop-blur-[2px]" @click="confirmDelete = false" />
        <div class="relative z-10 w-full max-w-[400px] rounded-2xl border border-line bg-surface p-5 shadow-[var(--ml-shadow-lift)]">
          <h3 class="text-[length:calc(15px*var(--ml-font-scale))] font-semibold text-ink">删除这个会话？</h3>
          <p class="mt-1.5 text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
            「{{ conversation?.title }}」将移入回收站，消息与历史都会保留，可随时恢复。
          </p>
          <div class="mt-5 flex justify-end gap-2">
            <button type="button" class="ml-btn" @click="confirmDelete = false">取消</button>
            <button type="button" class="ml-btn ml-btn-danger" @click="removeConversation">移入回收站</button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>
