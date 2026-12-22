<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Check, Layers, Loader2, Monitor, Moon, Save, Sun } from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import Avatar from '@/components/ui/Avatar.vue'
import { useAppStore, type FontScale, type ThemeMode } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { useToast } from '@/lib/toast'

const app = useAppStore()
const session = useSessionStore()
const toast = useToast()

const nickname = ref('')
const avatar = ref('')
const saving = ref(false)

const themes: { key: ThemeMode; label: string; icon: typeof Sun; hint: string }[] = [
  { key: 'light', label: '浅色', icon: Sun, hint: '始终使用亮色界面' },
  { key: 'dark', label: '深色', icon: Moon, hint: '始终使用暗色界面' },
  { key: 'system', label: '跟随系统', icon: Monitor, hint: '随系统外观自动切换' },
]

const fonts: { key: FontScale; label: string; hint: string; sample: string }[] = [
  { key: 'sm', label: '紧凑', hint: '侧栏 12.5px · 对话 14px', sample: 'text-[13px]' },
  { key: 'normal', label: '标准', hint: '侧栏 13px · 对话 15px', sample: 'text-[15px]' },
  { key: 'lg', label: '宽松', hint: '侧栏 14px · 对话 16.5px', sample: 'text-[17px]' },
]

const workspace = computed(() => session.workspace)

onMounted(() => {
  nickname.value = session.user?.nickname ?? ''
  avatar.value = session.user?.avatar ?? ''
})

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
          <h2 class="text-[13px] font-semibold text-ink">账号信息</h2>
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
          <h2 class="text-[13px] font-semibold text-ink">外观</h2>
          <p class="mt-1 text-[12px] text-dim">主题通过 CSS Variables 统一定义，切换即时生效。</p>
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
              <div class="mt-2 text-[12.5px] font-medium text-ink">{{ item.label }}</div>
              <div class="text-[11px] text-dim2">{{ item.hint }}</div>
            </button>
          </div>

          <!-- 字号：侧栏与对话框分别命中不同的 CSS 变量 -->
          <div class="mt-5 border-t border-line pt-4">
            <div class="flex items-center justify-between">
              <h3 class="text-[12.5px] font-medium text-ink">字号</h3>
              <span class="text-[11px] text-dim2">左侧面板与对话框分别生效</span>
            </div>
            <div class="mt-2.5 grid gap-2.5 sm:grid-cols-3">
              <button
                v-for="item in fonts"
                :key="item.key"
                type="button"
                class="rounded-xl border p-3 text-left transition"
                :class="app.fontScale === item.key ? 'border-accent bg-accent-soft' : 'border-line hover:bg-hover'"
                @click="app.setFontScale(item.key)"
              >
                <div class="flex items-center justify-between">
                  <span class="text-ink" :class="item.sample">Aa 对话</span>
                  <Check v-if="app.fontScale === item.key" :size="14" class="text-accent" />
                </div>
                <div class="mt-2 text-[12.5px] font-medium text-ink">{{ item.label }}</div>
                <div class="text-[11px] text-dim2">{{ item.hint }}</div>
              </button>
            </div>
          </div>
        </section>

        <!-- workspace -->
        <section class="ml-card p-5">
          <h2 class="text-[13px] font-semibold text-ink">当前工作空间</h2>
          <div class="mt-3 flex items-center gap-3 rounded-xl border border-line p-3">
            <span class="flex h-9 w-9 items-center justify-center rounded-xl bg-hover text-dim">
              <Layers :size="16" />
            </span>
            <div class="min-w-0 flex-1">
              <div class="truncate text-[12.5px] font-medium text-ink">{{ workspace?.name ?? '我的空间' }}</div>
              <div class="truncate text-[11px] text-dim2">
                {{ workspace?.bot_count ?? 0 }} 个 Bot · {{ workspace?.conversation_count ?? 0 }} 个会话
              </div>
            </div>
            <span class="ml-chip ml-chip-accent">所有者</span>
          </div>
          <p class="mt-3 text-[11.5px] leading-relaxed text-dim2">
            所有 Bot、会话与模型配置都按 workspace 隔离，后续增加团队成员时无需改数据模型。
          </p>
        </section>

        <!-- about -->
        <section class="rounded-xl border border-line bg-sidebar p-4">
          <div class="flex items-center justify-between">
            <div>
              <div class="text-[12.5px] font-semibold text-ink">麦浪 AI Workspace</div>
              <div class="text-[11px] text-dim2">Mailang · One Workspace. Multiple AI Agents.</div>
            </div>
            <span class="ml-chip">v0.1.0 · P0</span>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>
