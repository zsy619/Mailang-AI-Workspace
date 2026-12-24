<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Check, Cpu, Layers, Loader2, Monitor, Moon, Puzzle, Save, ShieldCheck, Sun } from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import Avatar from '@/components/ui/Avatar.vue'
import { listWorkspaces } from '@/features/space/api'
import type { Workspace } from '@/lib/types'
import {
  FONT_MODE_ORDER,
  FONT_MODES,
  LINE_MODE_ORDER,
  LINE_MODES,
  useAppStore,
  type FontMode,
  type LineMode,
  type ThemeMode,
} from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { useToast } from '@/lib/toast'

const app = useAppStore()
const session = useSessionStore()
const toast = useToast()
const router = useRouter()

const nickname = ref('')
const avatar = ref('')
const saving = ref(false)
const workspaces = ref<Workspace[]>([])

const themes: { key: ThemeMode; label: string; icon: typeof Sun; hint: string }[] = [
  { key: 'light', label: '浅色', icon: Sun, hint: '始终使用亮色界面' },
  { key: 'dark', label: '深色', icon: Moon, hint: '始终使用暗色界面' },
  { key: 'system', label: '跟随系统', icon: Monitor, hint: '随系统外观自动切换' },
]


const workspace = computed(() => session.workspace)

onMounted(async () => {
  nickname.value = session.user?.nickname ?? ''
  avatar.value = session.user?.avatar ?? ''
  try {
    workspaces.value = await listWorkspaces()
  } catch {
    workspaces.value = []
  }
})

async function switchWorkspace(id: string) {
  if (id === session.workspace?.id) return
  await session.switchWorkspace(id)
  app.bump()
  toast.success('已切换工作空间')
}

async function save() {
  saving.value = true
  try {
    await session.updateProfile({ nickname: nickname.value.trim() || undefined, avatar: avatar.value.trim() || undefined })
    toast.success('个人信息已保存')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="个人设置" description="账号信息、外观主题与当前工作空间">
      <template #actions>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="saving" @click="save">
          <Loader2 v-if="saving" :size="14" class="animate-spin" />
          <Save v-else :size="14" />
          保存
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[720px] px-8 py-7 pb-16 space-y-7">
        <!-- profile -->
        <section class="ml-card p-5">
          <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">账号信息</h2>
          <div class="mt-4 flex items-start gap-4">
            <Avatar :avatar="avatar || session.user?.avatar" :name="nickname || session.displayName" :size="56" />
            <div class="min-w-0 flex-1 space-y-3.5">
              <div>
                <label class="ml-label">昵称</label>
                <input v-model="nickname" class="ml-input" maxlength="24" placeholder="你的显示名称" />
              </div>
              <div>
                <label class="ml-label">头像</label>
                <input v-model="avatar" class="ml-input" maxlength="200" placeholder="一个 emoji、1-2 个汉字，或图片 URL" />
                <p class="ml-hint">支持 emoji、文字或图片链接。</p>
              </div>
              <div class="grid gap-3 sm:grid-cols-2">
                <div>
                  <label class="ml-label">用户名</label>
                  <input :value="session.user?.username" class="ml-input cursor-not-allowed opacity-60" disabled />
                </div>
                <div>
                  <label class="ml-label">邮箱</label>
                  <input :value="session.user?.email" class="ml-input cursor-not-allowed opacity-60" disabled />
                </div>
              </div>
            </div>
          </div>
        </section>

        <!-- theme -->
        <section class="ml-card p-5">
          <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">外观</h2>
          <p class="mt-1 text-[length:calc(12px*var(--ml-font-scale))] text-dim">主题通过 CSS Variables 统一定义，切换即时生效。</p>
          <div class="mt-4 grid gap-2.5 sm:grid-cols-3">
            <button
              v-for="item in themes"
              :key="item.key"
              type="button"
              class="rounded-xl border p-3 text-left transition"
              :class="app.theme === item.key ? 'border-accent bg-accent-soft' : 'border-line hover:bg-hover'"
              @click="app.setTheme(item.key)"
            >
              <div class="flex items-center justify-between">
                <component :is="item.icon" :size="16" class="text-ink" />
                <Check v-if="app.theme === item.key" :size="14" class="text-accent" />
              </div>
              <div class="mt-2 text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">{{ item.label }}</div>
              <div class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ item.hint }}</div>
            </button>
          </div>

          <!-- 字号 / 行距：银行 App 式三档，切换即时生效 -->
          <div class="mt-5 border-t border-line pt-4">
            <div class="flex items-center justify-between">
              <h3 class="text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">字号</h3>
              <button
                type="button"
                class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2 transition hover:text-ink"
                @click="app.resetFontSizes()"
              >
                恢复默认
              </button>
            </div>
            <p class="mt-1 text-[length:calc(12px*var(--ml-font-scale))] text-dim">选择后立即应用到全部页面。</p>
            <div class="mt-3.5 grid gap-2.5 sm:grid-cols-3" role="radiogroup" aria-label="字号">
              <button
                v-for="key in FONT_MODE_ORDER"
                :key="key"
                type="button"
                role="radio"
                class="rounded-xl border p-3 text-left transition"
                :class="app.fontMode === key ? 'border-accent bg-accent-soft' : 'border-line hover:bg-hover'"
                :aria-checked="app.fontMode === key"
                @click="app.setFontMode(key as FontMode)"
              >
                <div class="flex items-center justify-between">
                  <span
                    class="font-semibold leading-none text-ink"
                    :style="{ fontSize: `${FONT_MODES[key].chat}px` }"
                  >
                    A
                  </span>
                  <Check v-if="app.fontMode === key" :size="14" class="text-accent" />
                </div>
                <div class="mt-2 text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">{{ FONT_MODES[key].label }}</div>
                <div class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ FONT_MODES[key].hint }}</div>
              </button>
            </div>
          </div>

          <div class="mt-5 border-t border-line pt-4">
            <h3 class="text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">行间距</h3>
            <p class="mt-1 text-[length:calc(12px*var(--ml-font-scale))] text-dim">选择后立即应用到全部页面。</p>
            <div class="mt-3.5 grid gap-2.5 sm:grid-cols-3" role="radiogroup" aria-label="行间距">
              <button
                v-for="key in LINE_MODE_ORDER"
                :key="key"
                type="button"
                role="radio"
                class="rounded-xl border p-3 text-left transition"
                :class="app.lineMode === key ? 'border-accent bg-accent-soft' : 'border-line hover:bg-hover'"
                :aria-checked="app.lineMode === key"
                @click="app.setLineMode(key as LineMode)"
              >
                <div class="flex items-start justify-between gap-2">
                  <span
                    class="text-[length:calc(12px*var(--ml-font-scale))] text-ink"
                    :style="{ lineHeight: String(1.35 * LINE_MODES[key].scale) }"
                  >
                    麦浪<br />阅读
                  </span>
                  <Check v-if="app.lineMode === key" :size="14" class="mt-0.5 shrink-0 text-accent" />
                </div>
                <div class="mt-2 text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">{{ LINE_MODES[key].label }}</div>
                <div class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2">{{ LINE_MODES[key].hint }}</div>
              </button>
            </div>
            <p
              class="mt-3 rounded-xl bg-hover px-3 py-2.5 text-[length:calc(12.5px*var(--ml-font-scale))] text-ink"
              :style="{ lineHeight: String(1.65 * LINE_MODES[app.lineMode].scale) }"
            >
              当前行距预览：选择「宽松」或「很宽」后，这段多行文字的行与行之间会明显拉开，对话正文也会一起变化。
            </p>
          </div>
        </section>

        <!-- settings shortcuts -->
        <section class="ml-card p-5">
          <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">能力配置</h2>
          <div class="mt-3 space-y-2">
            <button
              type="button"
              class="flex w-full items-center gap-3 rounded-xl border border-line p-3 text-left transition hover:bg-hover"
              @click="router.push('/settings/models')"
            >
              <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-hover text-dim">
                <Cpu :size="16" />
              </span>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">模型设置</span>
                <span class="block truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
                  供应商、API Key、模型与单价
                </span>
              </span>
            </button>
            <button
              type="button"
              class="flex w-full items-center gap-3 rounded-xl border border-line p-3 text-left transition hover:bg-hover"
              @click="router.push('/settings/skills')"
            >
              <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-hover text-dim">
                <Puzzle :size="16" />
              </span>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">Skill</span>
                <span class="block truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
                  指令与只读工具，绑定到具体 Bot
                </span>
              </span>
            </button>
            <button
              type="button"
              class="flex w-full items-center gap-3 rounded-xl border border-line p-3 text-left transition hover:bg-hover"
              @click="router.push('/settings/maintenance')"
            >
              <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-hover text-dim">
                <ShieldCheck :size="16" />
              </span>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">数据维护</span>
                <span class="block truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
                  巡检孤儿数据、清理回收站、手动备份
                </span>
              </span>
            </button>
          </div>
        </section>

        <!-- workspace -->
        <section class="ml-card p-5">
          <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">当前工作空间</h2>
          <div class="mt-3 space-y-2">
            <button
              v-for="item in workspaces"
              :key="item.id"
              type="button"
              class="flex w-full items-center gap-3 rounded-xl border border-line p-3 text-left transition hover:bg-hover"
              @click="switchWorkspace(item.id)"
            >
              <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-hover text-dim">
                <Layers :size="16" />
              </span>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">{{ item.name }}</span>
                <span class="block truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
                  {{ item.bot_count }} 个 Bot · {{ item.conversation_count }} 个会话
                </span>
              </span>
              <span v-if="item.id === workspace?.id" class="ml-chip ml-chip-accent">当前</span>
            </button>
          </div>
          <div class="mt-3 flex items-center justify-between gap-3">
            <p class="text-[length:calc(11.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim2">
              Bot、会话与模型配置按当前空间隔离。切换后首页、侧栏和模型设置会一起更新。
            </p>
            <button type="button" class="ml-btn shrink-0" @click="router.push('/spaces')">管理空间</button>
          </div>
        </section>

        <!-- about -->
        <section class="rounded-xl border border-line bg-sidebar p-4">
          <div class="flex items-center justify-between">
            <div>
              <div class="text-[length:calc(12.5px*var(--ml-font-scale))] font-semibold text-ink">麦浪 AI Workspace</div>
              <div class="text-[length:calc(11px*var(--ml-font-scale))] text-dim2">Mailang · One Workspace. Multiple AI Agents.</div>
            </div>
            <span class="ml-chip">v0.1.0 · P0</span>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>
