<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  Bot as BotIcon,
  ChevronDown,
  House,
  Layers,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Plus,
  Search,
  Settings,
  Sparkles,
  Sun,
} from 'lucide-vue-next'

import Avatar from '@/components/ui/Avatar.vue'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import type { Bot, Contact, Conversation, Workspace } from '@/lib/types'
import { listBots, listContacts } from '@/features/bot/api'
import { listConversations } from '@/features/chat/api'
import { listWorkspaces } from '@/features/space/api'
import { groupByDay, relativeTime } from '@/lib/utils'

const app = useAppStore()
const session = useSessionStore()
const route = useRoute()
const router = useRouter()

const bots = ref<Bot[]>([])
const contacts = ref<Contact[]>([])
const conversations = ref<Conversation[]>([])
const recentQuery = ref('')
const menuOpen = ref(false)
const workspaceOpen = ref(false)
const workspaces = ref<Workspace[]>([])
const loadingRecent = ref(false)
const menuRef = ref<HTMLElement | null>(null)
const workspaceMenuRef = ref<HTMLElement | null>(null)

const collapsed = computed(() => app.sidebarCollapsed)

const navItems = [
  { to: '/home', label: '首页', icon: House },
  { to: '/bots', label: 'Bot', icon: BotIcon },
  { to: '/spaces', label: '空间', icon: Layers },
]

const filteredConversations = computed(() => {
  const q = recentQuery.value.trim().toLowerCase()
  const items = [...conversations.value]
  if (!q) return items.slice(0, 8)
  return items.filter((c) => c.title.toLowerCase().includes(q)).slice(0, 12)
})

const groupedConversations = computed(() => {
  const groups = new Map<string, Conversation[]>()
  for (const item of filteredConversations.value) {
    const key = groupByDay(item.last_message_at || item.created_at)
    const list = groups.get(key) ?? []
    list.push(item)
    groups.set(key, list)
  }
  return Array.from(groups.entries())
})

function isActive(path: string): boolean {
  if (path === '/home') return route.path === '/home'
  return route.path === path || route.path.startsWith(`${path}/`)
}

async function loadSidebar() {
  loadingRecent.value = true
  try {
    const [botRes, contactRes, convRes, wsRes] = await Promise.all([
      listBots(),
      listContacts(),
      listConversations({ limit: 30 }),
      listWorkspaces(),
    ])
    bots.value = botRes
    contacts.value = contactRes
    conversations.value = convRes
    workspaces.value = wsRes
  } catch {
    /* sidebar stays usable even if one call fails */
  } finally {
    loadingRecent.value = false
  }
}

async function startNewAnalysis(botId: string) {
  menuOpen.value = false
  router.push({ name: 'bot-detail', params: { id: botId }, query: { new: '1' } })
}

async function switchWorkspace(id: string) {
  workspaceOpen.value = false
  if (id === session.workspace?.id) return
  await session.switchWorkspace(id)
  app.bump()
  if (route.path.startsWith('/chats/') || route.path.startsWith('/bots/')) {
    router.push('/home')
  }
}

function onDocumentClick(event: MouseEvent) {
  const target = event.target as Node
  if (menuRef.value && !menuRef.value.contains(target)) menuOpen.value = false
  if (workspaceMenuRef.value && !workspaceMenuRef.value.contains(target)) workspaceOpen.value = false
}

onMounted(() => {
  void loadSidebar()
  document.addEventListener('click', onDocumentClick)
})

onBeforeUnmount(() => document.removeEventListener('click', onDocumentClick))

watch(() => app.revision, () => void loadSidebar())
watch(() => route.fullPath, () => void loadSidebar())
</script>

<template>
  <aside
    class="flex h-full shrink-0 flex-col border-r border-line bg-sidebar transition-[width] duration-200 ease-out"
    :style="{ width: collapsed ? '64px' : '248px' }"
  >
    <!-- brand -->
    <div class="flex min-h-16 items-center gap-2.5 px-3.5 py-2">
      <img src="/logo.svg" alt="麦浪" class="h-7 w-7 shrink-0" />
      <div v-if="!collapsed" class="min-w-0 flex-1">
        <div class="truncate text-[length:var(--ml-fs-sidebar-title)] font-semibold leading-[var(--ml-lh-sidebar)] text-ink">麦浪 AI Workspace</div>
        <div class="truncate text-[length:var(--ml-fs-sidebar-meta)] leading-[var(--ml-lh-sidebar)] text-dim2">多 Bot · 多模型</div>
      </div>
      <button
        type="button"
        class="ml-auto rounded-lg p-1.5 text-dim2 transition hover:bg-hover hover:text-ink"
        :title="collapsed ? '展开侧栏' : '收起侧栏'"
        @click="app.toggleSidebar()"
      >
        <PanelLeftOpen v-if="collapsed" :size="16" />
        <PanelLeftClose v-else :size="16" />
      </button>
    </div>

    <!-- primary action -->
    <div ref="menuRef" class="relative px-3">
      <button
        type="button"
        class="ml-btn ml-btn-primary w-full"
        :class="collapsed ? 'px-0' : 'justify-between'"
        @click.stop="menuOpen = !menuOpen"
      >
        <span class="flex items-center gap-2">
          <Plus :size="15" />
          <span v-if="!collapsed">新建分析</span>
        </span>
        <ChevronDown v-if="!collapsed" :size="14" class="opacity-60" />
      </button>

      <Transition name="pop">
        <div
          v-if="menuOpen && !collapsed"
          class="absolute left-3 right-3 top-[calc(100%+6px)] z-40 overflow-hidden rounded-xl border border-line bg-surface p-1 shadow-[var(--ml-shadow-lift)]"
        >
          <div class="px-2.5 py-1.5 text-[length:calc(11px*var(--ml-font-scale))] font-semibold uppercase tracking-wide text-dim2">选择 Bot 开始</div>
          <button
            v-for="b in bots.slice(0, 5)"
            :key="b.id"
            type="button"
            class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[length:var(--ml-fs-nav)] transition hover:bg-hover"
            @click="startNewAnalysis(b.id)"
          >
            <Avatar :avatar="b.avatar" :name="b.name" :size="22" />
            <span class="min-w-0 flex-1 truncate">{{ b.name }}</span>
          </button>
          <div class="my-1 h-px bg-line" />
          <button
            type="button"
            class="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-[length:var(--ml-fs-nav)] text-dim transition hover:bg-hover hover:text-ink"
            @click="menuOpen = false; router.push('/bots/create')"
          >
            <Sparkles :size="14" />
            新建一个 Bot
          </button>
        </div>
      </Transition>
    </div>

    <!-- navigation -->
    <nav class="mt-3 space-y-0.5 px-3">
      <button
        v-for="item in navItems"
        :key="item.to"
        type="button"
        class="ml-nav-item"
        :class="{ active: isActive(item.to), 'justify-center': collapsed }"
        @click="router.push(item.to)"
      >
        <component :is="item.icon" :size="17" :stroke-width="1.8" />
        <span v-if="!collapsed">{{ item.label }}</span>
      </button>
    </nav>

    <div v-if="!collapsed" class="mt-1 flex-1 overflow-y-auto px-3 pb-3">
      <!-- contacts -->
      <div class="ml-group-label">联系人</div>
      <div class="space-y-0.5">
        <button
          v-for="contact in contacts.slice(0, 5)"
          :key="contact.id"
          type="button"
          class="flex w-full items-center gap-2.5 rounded-[10px] px-2 py-[7px] text-left transition hover:bg-hover"
          @click="router.push(contact.bot_id ? `/bots/${contact.bot_id}` : '/settings/profile')"
        >
          <span class="relative">
            <Avatar :avatar="contact.avatar" :name="contact.name" :size="26" />
            <span
              class="absolute -bottom-0.5 -right-0.5 h-2 w-2 rounded-full border-2"
              :style="{ background: '#35B26B', borderColor: 'var(--ml-sidebar)' }"
            />
          </span>
          <span class="min-w-0 flex-1">
            <span class="block truncate text-[length:var(--ml-fs-sidebar-title)] leading-[var(--ml-lh-sidebar)] text-ink">{{ contact.name }}</span>
            <span class="block truncate text-[length:var(--ml-fs-sidebar-meta)] leading-[var(--ml-lh-sidebar)] text-dim2">{{ contact.subtitle }}</span>
          </span>
        </button>
      </div>

      <!-- recent -->
      <div class="ml-group-label flex items-center justify-between">
        <span>最近分析</span>
        <span class="text-[length:calc(10px*var(--ml-font-scale))] font-normal normal-case tracking-normal text-dim2">{{ conversations.length }}</span>
      </div>
      <div class="relative mb-2">
        <Search :size="13" class="absolute left-2.5 top-1/2 -translate-y-1/2 text-dim2" />
        <input
          v-model="recentQuery"
          class="ml-input h-8 pl-8 text-[length:var(--ml-fs-sidebar-meta)]"
          placeholder="搜索会话"
          type="search"
        />
      </div>

      <div v-if="loadingRecent && !conversations.length" class="space-y-2 px-1 py-2">
        <div v-for="i in 3" :key="i" class="ml-skeleton h-9" />
      </div>

      <div v-else-if="!filteredConversations.length" class="px-2 py-3 text-[length:var(--ml-fs-sidebar-meta)] leading-[var(--ml-lh-relaxed)] text-dim2">
        还没有会话。点击上方「新建分析」开始。
      </div>

      <div v-else class="space-y-3">
        <div v-for="[day, items] in groupedConversations" :key="day">
          <div class="px-2 pb-1 text-[length:var(--ml-fs-sidebar-meta)] text-dim2">{{ day }}</div>
          <button
            v-for="conv in items"
            :key="conv.id"
            type="button"
            class="group flex w-full items-start gap-2 rounded-[10px] px-2 py-1.5 text-left transition hover:bg-hover"
            :class="route.params.id === conv.id ? 'bg-active' : ''"
            @click="router.push(`/chats/${conv.id}`)"
          >
            <Avatar :avatar="conv.bot_avatar" :name="conv.bot_name" :size="20" />
            <span class="min-w-0 flex-1">
              <span class="block truncate text-[length:var(--ml-fs-sidebar-title)] leading-[var(--ml-lh-sidebar)] text-ink">{{ conv.title }}</span>
              <span class="block truncate text-[length:var(--ml-fs-sidebar-meta)] leading-[var(--ml-lh-sidebar)] text-dim2">
                {{ relativeTime(conv.last_message_at || conv.created_at) }}
              </span>
            </span>
          </button>
        </div>
      </div>
    </div>

    <div v-else class="flex-1" />

    <!-- footer -->
    <div class="border-t border-line p-2.5">
      <div v-if="collapsed" class="flex flex-col items-center gap-1.5">
        <button
          type="button"
          class="rounded-lg p-2 text-dim transition hover:bg-hover hover:text-ink"
          title="主题"
          @click="app.cycleTheme()"
        >
          <Moon v-if="app.theme === 'light'" :size="16" />
          <Sun v-else-if="app.theme === 'dark'" :size="16" />
          <Layers v-else :size="16" />
        </button>
        <button
          type="button"
          class="rounded-lg p-2 text-dim transition hover:bg-hover hover:text-ink"
          title="设置"
          @click="router.push('/settings/profile')"
        >
          <Settings :size="16" />
        </button>
        <button type="button" class="rounded-lg p-1" title="个人设置" @click="router.push('/settings/profile')">
          <Avatar :avatar="session.user?.avatar" :name="session.displayName" :size="26" />
        </button>
      </div>
      <div v-else ref="workspaceMenuRef" class="relative">
        <div class="flex items-center gap-2 rounded-[10px] px-1.5 py-1 transition hover:bg-hover">
          <Avatar :avatar="session.user?.avatar" :name="session.displayName" :size="28" />
          <button type="button" class="min-w-0 flex-1 text-left" title="切换工作空间" @click.stop="workspaceOpen = !workspaceOpen">
            <div class="truncate text-[length:var(--ml-fs-sidebar-title)] font-medium leading-[var(--ml-lh-sidebar)] text-ink">{{ session.displayName }}</div>
            <div class="truncate text-[length:var(--ml-fs-sidebar-meta)] leading-[var(--ml-lh-sidebar)] text-dim2">{{ session.workspace?.name ?? '我的空间' }}</div>
          </button>
          <button
            type="button"
            class="rounded-md p-1.5 text-dim2 transition hover:bg-active hover:text-ink"
            :title="app.theme === 'system' ? '主题：跟随系统' : app.theme === 'dark' ? '主题：深色' : '主题：浅色'"
            @click="app.cycleTheme()"
          >
            <Moon v-if="app.theme === 'light'" :size="15" />
            <Sun v-else-if="app.theme === 'dark'" :size="15" />
            <Sparkles v-else :size="15" />
          </button>
          <button
            type="button"
            class="rounded-md p-1.5 text-dim2 transition hover:bg-active hover:text-ink"
            title="设置"
            @click="router.push('/settings/profile')"
          >
            <Settings :size="15" />
          </button>
        </div>
        <Transition name="pop">
          <div
            v-if="workspaceOpen"
            class="absolute bottom-[calc(100%+6px)] left-0 right-0 z-40 overflow-hidden rounded-xl border border-line bg-surface p-1 shadow-[var(--ml-shadow-lift)]"
          >
            <div class="px-2.5 py-1.5 text-[length:calc(11px*var(--ml-font-scale))] font-semibold uppercase tracking-wide text-dim2">切换空间</div>
            <button
              v-for="ws in workspaces"
              :key="ws.id"
              type="button"
              class="flex w-full items-center justify-between rounded-lg px-2.5 py-2 text-left transition hover:bg-hover"
              @click="switchWorkspace(ws.id)"
            >
              <span class="truncate text-[length:calc(12.5px*var(--ml-font-scale))] text-ink">{{ ws.name }}</span>
              <span v-if="ws.id === session.workspace?.id" class="ml-chip ml-chip-accent">当前</span>
            </button>
            <button
              type="button"
              class="mt-0.5 flex w-full items-center rounded-lg px-2.5 py-2 text-left text-[length:calc(12.5px*var(--ml-font-scale))] text-dim transition hover:bg-hover hover:text-ink"
              @click="workspaceOpen = false; router.push('/spaces')"
            >
              管理空间
            </button>
          </div>
        </Transition>
      </div>
    </div>
  </aside>
</template>

<style scoped>
.pop-enter-active,
.pop-leave-active {
  transition: opacity 140ms ease, transform 160ms cubic-bezier(0.2, 0.8, 0.2, 1);
}
.pop-enter-from,
.pop-leave-to {
  opacity: 0;
  transform: translateY(-4px) scale(0.99);
}
</style>
