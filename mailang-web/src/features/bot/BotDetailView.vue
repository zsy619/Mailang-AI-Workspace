<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ArrowLeft,
  Check,
  Loader2,
  MessageSquarePlus,
  Save,
  Sparkles,
  Trash2,
} from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import Avatar from '@/components/ui/Avatar.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import BotForm from './components/BotForm.vue'
import BotSkillPicker from './components/BotSkillPicker.vue'
import BotVersionHistory from './components/BotVersionHistory.vue'
import { deleteBot, getBot, updateBot } from './api'
import { createConversation, listConversations } from '@/features/chat/api'
import { listConfigs } from '@/features/settings/api'
import type { Bot, BotInput, Conversation, ModelConfig } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useToast } from '@/lib/toast'
import { relativeTime } from '@/lib/utils'

const route = useRoute()
const router = useRouter()
const app = useAppStore()
const toast = useToast()

const botId = String(route.params.id ?? '')
const bot = ref<Bot | null>(null)
const configs = ref<ModelConfig[]>([])
const conversations = ref<Conversation[]>([])
const form = ref<BotInput>({ name: '' })
const loading = ref(true)
const saving = ref(false)
const starting = ref(false)
const confirmDelete = ref(false)
// 保存后递增，驱动版本历史列表刷新（保存会产生新版本）。
const revisionRefreshKey = ref(0)
const loadError = ref<string | null>(null)

async function bootstrap() {
  loading.value = true
  try {
    const [botData, configData, convData] = await Promise.all([
      getBot(botId),
      listConfigs(),
      listConversations({ bot_id: botId, limit: 8 }),
    ])
    bot.value = botData
    configs.value = configData
    conversations.value = convData
    form.value = {
      name: botData.name,
      avatar: botData.avatar,
      description: botData.description,
      system_prompt: botData.system_prompt,
      model_config_id: botData.model_config_id,
      image_model_config_id: botData.image_model_config_id,
      video_model_config_id: botData.video_model_config_id,
      temperature: botData.temperature,
      max_tokens: botData.max_tokens,
      welcome_message: botData.welcome_message,
      allow_tools: botData.allow_tools,
      require_review: botData.require_review,
      tags: botData.tags,
    }
    if (route.query.new === '1') await startChat()
  } catch (err) {
    loadError.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!form.value.name.trim()) {
    toast.error('Bot 名称不能为空')
    return
  }
  saving.value = true
  try {
    bot.value = await updateBot(botId, form.value)
    revisionRefreshKey.value++
    app.bump()
    toast.success('已保存')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}

// 回滚后 Bot 的配置变了，要重新拉一遍表单，
// 否则页面会显示旧值，而库里已经是回滚后的值。
async function onRestored() {
  try {
    const fresh = await getBot(botId)
    bot.value = fresh
    form.value = {
      name: fresh.name,
      avatar: fresh.avatar,
      description: fresh.description,
      system_prompt: fresh.system_prompt,
      model_config_id: fresh.model_config_id,
      image_model_config_id: fresh.image_model_config_id,
      video_model_config_id: fresh.video_model_config_id,
      temperature: fresh.temperature,
      max_tokens: fresh.max_tokens,
      welcome_message: fresh.welcome_message,
      allow_tools: fresh.allow_tools,
      require_review: fresh.require_review,
      tags: fresh.tags,
    }
  } catch (err) {
    toast.error((err as Error).message)
  }
}

async function startChat() {
  if (!bot.value) return
  starting.value = true
  try {
    const conv = await createConversation({ bot_id: botId })
    app.bump()
    router.push(`/chats/${conv.id}`)
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    starting.value = false
  }
}

async function remove() {
  try {
    await deleteBot(botId)
    app.bump()
    toast.success('Bot 已删除')
    router.push('/bots')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    confirmDelete.value = false
  }
}

onMounted(() => void bootstrap())
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader
      :title="bot?.name ?? 'Bot 详情'"
      :description="bot?.description || '配置提示词、模型与欢迎语'"
    >
      <template #actions>
        <button type="button" class="ml-btn text-dim" @click="router.push('/bots')">
          <ArrowLeft :size="14" />
          返回
        </button>
        <button type="button" class="ml-btn ml-btn-danger" title="删除 Bot" @click="confirmDelete = true">
          <Trash2 :size="14" />
        </button>
        <button type="button" class="ml-btn" :disabled="saving || loading" @click="save">
          <Loader2 v-if="saving" :size="14" class="animate-spin" />
          <Save v-else :size="14" />
          保存
        </button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="starting || loading" @click="startChat">
          <Loader2 v-if="starting" :size="14" class="animate-spin" />
          <MessageSquarePlus v-else :size="14" />
          开始对话
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div v-if="loadError" class="p-8">
        <EmptyState title="Bot 不存在" :description="loadError">
          <template #icon><Sparkles :size="20" /></template>
          <template #action>
            <button type="button" class="ml-btn" @click="router.push('/bots')">返回列表</button>
          </template>
        </EmptyState>
      </div>

      <div v-else-if="loading" class="mx-auto max-w-[760px] space-y-4 p-8">
        <div class="ml-skeleton h-24" />
        <div class="ml-skeleton h-40" />
      </div>

      <div v-else class="mx-auto w-full max-w-[760px] px-8 py-8 pb-16">
        <!-- identity strip -->
        <div class="mb-7 flex items-center gap-3 rounded-xl border border-line bg-surface p-3.5">
          <Avatar :avatar="bot?.avatar" :name="bot?.name" :size="42" />
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-2">
              <span class="truncate text-[length:calc(14px*var(--ml-font-scale))] font-semibold text-ink">{{ bot?.name }}</span>
              <span class="ml-chip ml-chip-accent">{{ bot?.model_display_name || '默认模型' }}</span>
            </div>
            <div class="text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
              {{ bot?.conversation_count }} 个会话 · 更新于 {{ relativeTime(bot?.updated_at) }}
            </div>
          </div>
          <div class="flex flex-wrap gap-1">
            <span v-for="tag in bot?.tags ?? []" :key="tag" class="ml-chip">{{ tag }}</span>
          </div>
        </div>

        <BotForm v-model="form" :configs="configs" />

        <BotSkillPicker :bot-id="botId" @changed="revisionRefreshKey++" />

        <BotVersionHistory :bot-id="botId" :refresh-key="revisionRefreshKey" @restored="onRestored" />

        <section class="mt-8 border-t border-line pt-6">
          <h3 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">最近会话</h3>
          <div v-if="!conversations.length" class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-[length:calc(12.5px*var(--ml-font-scale))] text-dim2">
            还没有会话，点击右上角「开始对话」。
          </div>
          <div v-else class="divide-y divide-[var(--ml-border)] overflow-hidden rounded-xl border border-line">
            <button
              v-for="conv in conversations"
              :key="conv.id"
              type="button"
              class="flex w-full items-center gap-3 px-3.5 py-2.5 text-left transition hover:bg-hover"
              @click="router.push(`/chats/${conv.id}`)"
            >
              <Check :size="13" class="shrink-0 text-dim2" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[length:calc(12.5px*var(--ml-font-scale))] text-ink">{{ conv.title }}</span>
                <span class="block truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ conv.last_message_preview || '暂无消息' }}</span>
              </span>
              <span class="shrink-0 text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ relativeTime(conv.last_message_at || conv.created_at) }}</span>
            </button>
          </div>
        </section>
      </div>
    </div>

    <Teleport to="body">
      <div v-if="confirmDelete" class="fixed inset-0 z-50 flex items-center justify-center p-4">
        <div class="fixed inset-0 bg-black/30 backdrop-blur-[2px]" @click="confirmDelete = false" />
        <div class="relative z-10 w-full max-w-[400px] rounded-2xl border border-line bg-surface p-5 shadow-[var(--ml-shadow-lift)]">
          <h3 class="text-[length:calc(15px*var(--ml-font-scale))] font-semibold text-ink">删除 {{ bot?.name }}？</h3>
          <p class="mt-1.5 text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
            Bot 配置将被<span class="font-medium text-ink">永久删除，无法恢复</span>。
            历史会话会保留（含当时的 Bot 名称与头像），但无法再基于该 Bot 发起新对话。
          </p>
          <div class="mt-5 flex justify-end gap-2">
            <button type="button" class="ml-btn" @click="confirmDelete = false">取消</button>
            <button type="button" class="ml-btn ml-btn-danger" @click="remove">删除</button>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>
