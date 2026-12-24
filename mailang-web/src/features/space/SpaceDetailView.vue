<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, Bot as BotIcon, FolderOpen, MessagesSquare, Pencil, Trash2, Users } from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import Avatar from '@/components/ui/Avatar.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import { deleteWorkspace, getWorkspace, listWorkspaces, updateWorkspace } from './api'
import { listBots } from '@/features/bot/api'
import { listConversations } from '@/features/chat/api'
import type { Bot, Conversation, Workspace } from '@/lib/types'
import { relativeTime } from '@/lib/utils'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { useToast } from '@/lib/toast'

const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const app = useAppStore()
const toast = useToast()

const workspace = ref<Workspace | null>(null)
const bots = ref<Bot[]>([])
const conversations = ref<Conversation[]>([])
const loading = ref(true)
const error = ref<string | null>(null)
const editing = ref(false)
const saving = ref(false)
const deleting = ref(false)
const removing = ref(false)
const form = ref({ name: '', description: '' })

const isCurrent = computed(() => workspace.value?.id === session.workspace?.id)
const canDelete = computed(() => (workspace.value?.id ? true : false))

async function load() {
  loading.value = true
  error.value = null
  try {
    const id = String(route.params.id ?? '')
    const ws = await getWorkspace(id)
    const [botData, convData] = await Promise.all([
      // 显式要 200（服务端上限）：这个页面是「这个空间里有什么」的概览，
      // 用默认的 50 会让第 51 个之后的 Bot 从列表里消失，
      // 而页面上的 bot_count（来自服务端聚合）会显示真实总数 ——
      // 列表与计数对不上，看起来就像数据丢了。
      listBots({ workspace_id: id, limit: 200 }),
      listConversations({ workspace_id: id, limit: 10 }),
    ])
    workspace.value = ws
    bots.value = botData
    conversations.value = convData
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

async function enterCurrent() {
  if (!workspace.value) return
  await session.switchWorkspace(workspace.value.id)
  app.bump()
  toast.success(`已切换到「${workspace.value.name}」`)
}

function openEdit() {
  if (!workspace.value) return
  form.value = { name: workspace.value.name, description: workspace.value.description }
  editing.value = true
}

async function saveEdit() {
  if (!workspace.value) return
  const name = form.value.name.trim()
  if (!name) {
    toast.error('空间名称不能为空')
    return
  }
  saving.value = true
  try {
    workspace.value = await updateWorkspace(workspace.value.id, {
      name,
      description: form.value.description.trim(),
    })
    if (isCurrent.value) await session.refreshWorkspace()
    editing.value = false
    toast.success('空间信息已保存')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}

async function confirmDelete() {
  if (!workspace.value) return
  removing.value = true
  try {
    const remaining = (await listWorkspaces()).filter((item) => item.id !== workspace.value?.id)
    if (!remaining.length) {
      toast.error('至少保留一个工作空间')
      return
    }
    await deleteWorkspace(workspace.value.id)
    if (session.workspace?.id === workspace.value.id) {
      await session.switchWorkspace(remaining[0].id)
    }
    app.bump()
    toast.success('空间已删除')
    router.push('/spaces')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    removing.value = false
    deleting.value = false
  }
}

async function openBot(bot: Bot) {
  if (workspace.value && workspace.value.id !== session.workspace?.id) {
    await session.switchWorkspace(workspace.value.id)
    app.bump()
  }
  router.push(`/bots/${bot.id}`)
}

async function openConversation(conv: Conversation) {
  if (workspace.value && workspace.value.id !== session.workspace?.id) {
    await session.switchWorkspace(workspace.value.id)
    app.bump()
  }
  router.push(`/chats/${conv.id}`)
}

onMounted(() => void load())
watch(() => route.params.id, () => void load())
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader :title="workspace?.name ?? '空间详情'" :description="workspace?.description || '工作空间概览'">
      <template #actions>
        <button type="button" class="ml-btn text-dim" @click="router.push('/spaces')">
          <ArrowLeft :size="14" />
          返回
        </button>
        <button v-if="workspace && !isCurrent" type="button" class="ml-btn ml-btn-primary" @click="enterCurrent">
          进入此空间
        </button>
        <button v-if="workspace" type="button" class="ml-btn" @click="openEdit">
          <Pencil :size="14" />
          编辑
        </button>
        <button v-if="workspace && canDelete" type="button" class="ml-btn ml-btn-danger" @click="deleting = true">
          <Trash2 :size="14" />
          删除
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
        <div class="grid gap-3 sm:grid-cols-3">
          <div class="ml-card flex items-center gap-3 p-4">
            <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-accent-soft text-accent">
              <BotIcon :size="16" />
            </span>
            <div>
              <div class="text-[length:calc(18px*var(--ml-font-scale))] font-semibold leading-[var(--ml-lh-title)] text-ink">{{ workspace?.bot_count ?? bots.length }}</div>
              <div class="text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">Bot</div>
            </div>
          </div>
          <div class="ml-card flex items-center gap-3 p-4">
            <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-accent-soft text-accent">
              <MessagesSquare :size="16" />
            </span>
            <div>
              <div class="text-[length:calc(18px*var(--ml-font-scale))] font-semibold leading-[var(--ml-lh-title)] text-ink">
                {{ workspace?.conversation_count ?? conversations.length }}
              </div>
              <div class="text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">会话</div>
            </div>
          </div>
          <div class="ml-card flex items-center gap-3 p-4">
            <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-accent-soft text-accent">
              <Users :size="16" />
            </span>
            <div>
              <div class="text-[length:calc(18px*var(--ml-font-scale))] font-semibold leading-[var(--ml-lh-title)] text-ink">
                {{ workspace?.member_count ?? workspace?.members?.length ?? 1 }}
              </div>
              <div class="text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">成员</div>
            </div>
          </div>
        </div>

        <section class="mt-8">
          <h2 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">成员</h2>
          <div class="overflow-hidden rounded-xl border border-line bg-surface">
            <div
              v-for="member in workspace?.members ?? []"
              :key="member.id"
              class="flex items-center gap-3 border-b border-line px-3.5 py-2.5 last:border-b-0"
            >
              <Avatar :avatar="member.avatar" :name="member.name" :size="28" />
              <span class="min-w-0 flex-1 truncate text-[length:calc(12.5px*var(--ml-font-scale))] text-ink">{{ member.name || '成员' }}</span>
              <span class="ml-chip">{{ member.role === 'owner' ? '所有者' : member.role }}</span>
            </div>
            <div v-if="!(workspace?.members ?? []).length" class="px-3.5 py-4 text-[length:calc(12.5px*var(--ml-font-scale))] text-dim2">
              暂无成员记录。
            </div>
          </div>
        </section>

        <section class="mt-8">
          <h2 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">空间内的 Bot</h2>
          <div v-if="!bots.length" class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-[length:calc(12.5px*var(--ml-font-scale))] text-dim2">
            该空间还没有 Bot。
          </div>
          <div v-else class="grid gap-2 sm:grid-cols-2">
            <button
              v-for="bot in bots"
              :key="bot.id"
              type="button"
              class="ml-card ml-card-hover flex items-center gap-3 p-3 text-left"
              @click="openBot(bot)"
            >
              <Avatar :avatar="bot.avatar" :name="bot.name" :size="32" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">{{ bot.name }}</span>
                <span class="block truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ bot.model_display_name || '默认模型' }}</span>
              </span>
              <span class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ bot.conversation_count }} 会话</span>
            </button>
          </div>
        </section>

        <section class="mt-8">
          <h2 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">最近会话</h2>
          <div v-if="!conversations.length" class="rounded-xl border border-dashed border-line px-4 py-6 text-center text-[length:calc(12.5px*var(--ml-font-scale))] text-dim2">
            还没有会话。
          </div>
          <div v-else class="overflow-hidden rounded-xl border border-line bg-surface">
            <button
              v-for="conv in conversations"
              :key="conv.id"
              type="button"
              class="flex w-full items-center gap-3 border-b border-line px-3.5 py-2.5 text-left transition last:border-b-0 hover:bg-hover"
              @click="openConversation(conv)"
            >
              <Avatar :avatar="conv.bot_avatar" :name="conv.bot_name" :size="26" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[length:calc(12.5px*var(--ml-font-scale))] text-ink">{{ conv.title }}</span>
                <span class="block truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ conv.bot_name }}</span>
              </span>
              <span class="shrink-0 text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ relativeTime(conv.last_message_at || conv.created_at) }}</span>
            </button>
          </div>
        </section>
      </div>
    </div>

    <ModalDialog v-model="editing" title="编辑工作空间" description="名称和描述会同步到侧栏与个人设置。">
      <div class="space-y-3">
        <label class="block">
          <span class="mb-1.5 block text-[length:calc(12px*var(--ml-font-scale))] text-dim">名称</span>
          <input v-model="form.name" class="ml-input w-full" maxlength="64" />
        </label>
        <label class="block">
          <span class="mb-1.5 block text-[length:calc(12px*var(--ml-font-scale))] text-dim">描述</span>
          <textarea v-model="form.description" class="ml-input min-h-[84px] w-full resize-none" maxlength="255" />
        </label>
      </div>
      <template #footer>
        <button type="button" class="ml-btn" @click="editing = false">取消</button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="saving" @click="saveEdit">保存</button>
      </template>
    </ModalDialog>

    <ModalDialog v-model="deleting" title="删除这个工作空间？" description="空间内的 Bot、会话、消息和模型配置都会被永久删除，且无法恢复。">
      <p class="text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
        将删除「{{ workspace?.name }}」。至少会保留一个工作空间。
      </p>
      <template #footer>
        <button type="button" class="ml-btn" @click="deleting = false">取消</button>
        <button type="button" class="ml-btn ml-btn-danger" :disabled="removing" @click="confirmDelete">删除空间</button>
      </template>
    </ModalDialog>
  </div>
</template>
