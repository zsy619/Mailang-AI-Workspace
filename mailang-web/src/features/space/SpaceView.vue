<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  ArrowUpRight,
  BookOpen,
  Code2,
  Database,
  FolderOpen,
  Languages,
  Layers,
  ListChecks,
  PenLine,
  Plus,
  Search,
  Sparkles,
} from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import type { Skill, Workspace } from '@/lib/types'
import { createWorkspace, listSkills, listWorkspaces } from './api'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'
import { useToast } from '@/lib/toast'

const router = useRouter()
const session = useSessionStore()
const app = useAppStore()
const toast = useToast()

const workspaces = ref<Workspace[]>([])
const skills = ref<Skill[]>([])
const loading = ref(true)
const creating = ref(false)
const saving = ref(false)
const form = ref({ name: '', description: '' })

const iconMap: Record<string, typeof Code2> = {
  code: Code2,
  layers: Layers,
  search: Search,
  list: ListChecks,
  pen: PenLine,
  languages: Languages,
}

const groupedSkills = computed(() => {
  const map = new Map<string, Skill[]>()
  for (const skill of skills.value) {
    map.set(skill.category, [...(map.get(skill.category) ?? []), skill])
  }
  return Array.from(map.entries())
})

async function load() {
  loading.value = true
  try {
    const [ws, sk] = await Promise.all([listWorkspaces(), listSkills()])
    workspaces.value = ws
    skills.value = sk
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = { name: '', description: '' }
  creating.value = true
}

async function submitCreate() {
  const name = form.value.name.trim()
  if (!name) {
    toast.error('请填写空间名称')
    return
  }
  saving.value = true
  try {
    const created = await createWorkspace({ name, description: form.value.description.trim() })
    creating.value = false
    await session.switchWorkspace(created.id)
    app.bump()
    toast.success(`已创建并进入「${created.name}」`)
    router.push(`/spaces/${created.id}`)
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}

function openWorkspace(ws: Workspace) {
  router.push(`/spaces/${ws.id}`)
}

onMounted(() => void load())
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="空间" description="工作空间是 Bot、会话和模型配置的隔离单位">
      <template #actions>
        <button type="button" class="ml-btn ml-btn-primary" @click="openCreate">
          <Plus :size="14" />
          新建空间
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[960px] px-8 py-7 pb-16">
        <section>
          <h2 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">工作空间</h2>
          <div v-if="loading" class="ml-skeleton h-[92px]" />
          <div v-else class="grid gap-3 sm:grid-cols-2">
            <button
              v-for="ws in workspaces"
              :key="ws.id"
              type="button"
              class="ml-card ml-card-hover flex items-start gap-3 p-4 text-left"
              @click="openWorkspace(ws)"
            >
              <span class="flex h-10 w-10 items-center justify-center rounded-xl bg-accent-soft text-accent">
                <FolderOpen :size="17" />
              </span>
              <span class="min-w-0 flex-1">
                <span class="flex items-center gap-1.5">
                  <span class="truncate text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">{{ ws.name }}</span>
                  <span v-if="ws.id === session.workspace?.id" class="ml-chip ml-chip-accent">当前</span>
                </span>
                <span class="mt-0.5 block truncate text-[length:calc(11.5px*var(--ml-font-scale))] text-dim">
                  {{ ws.description || '未填写描述' }}
                </span>
                <span class="mt-2 block text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
                  {{ ws.bot_count }} 个 Bot · {{ ws.conversation_count }} 个会话 · {{ ws.member_count || 1 }} 名成员
                </span>
              </span>
              <ArrowUpRight :size="14" class="mt-1 text-dim2" />
            </button>
          </div>
        </section>

        <section class="mt-8">
          <div class="mb-1 flex items-center justify-between">
            <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">Skills</h2>
            <span class="ml-chip">P1 能力预留</span>
          </div>
          <p class="mb-3 text-[length:calc(12px*var(--ml-font-scale))] text-dim">
            Skill 是可复用的能力单元；Bot 绑定 Skills 后，Agent 引擎在任务执行时可调用它们。
          </p>

          <div v-if="loading" class="grid gap-2 sm:grid-cols-3">
            <div v-for="i in 3" :key="i" class="ml-skeleton h-16" />
          </div>

          <div v-else class="space-y-4">
            <div v-for="[category, items] in groupedSkills" :key="category">
              <div class="mb-1.5 text-[length:calc(11px*var(--ml-font-scale))] font-semibold uppercase tracking-wide text-dim2">{{ category }}</div>
              <div class="grid gap-2 sm:grid-cols-3">
                <div v-for="skill in items" :key="skill.id" class="ml-card flex items-start gap-2.5 p-3">
                  <span class="mt-0.5 flex h-7 w-7 items-center justify-center rounded-lg bg-hover text-dim">
                    <component :is="iconMap[skill.icon] ?? Sparkles" :size="14" />
                  </span>
                  <div class="min-w-0">
                    <div class="truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">{{ skill.name }}</div>
                    <div class="line-clamp-2 text-[length:calc(11px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim2">{{ skill.description }}</div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </section>

        <section class="mt-8">
          <h2 class="mb-3 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">知识库</h2>
          <div class="rounded-xl border border-dashed border-line px-5 py-8 text-center">
            <span class="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-xl bg-hover text-dim">
              <Database :size="17" />
            </span>
            <p class="text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">知识库检索将在 P2 交付</p>
            <p class="mx-auto mt-1 max-w-[420px] text-[length:calc(11.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim2">
              文档解析、分块、向量化与 RAG 检索的接口已在后端模块中预留（knowledge），当前版本不做伪实现。
            </p>
            <div class="mt-3 flex items-center justify-center gap-2 text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
              <BookOpen :size="12" />
              详见 mailang-docs/roadmap.md
            </div>
          </div>
        </section>
      </div>
    </div>

    <ModalDialog v-model="creating" title="新建工作空间" description="新空间会带上演示模型配置，Bot、会话和密钥与其他空间隔离。">
      <div class="space-y-3">
        <label class="block">
          <span class="mb-1.5 block text-[length:calc(12px*var(--ml-font-scale))] text-dim">名称</span>
          <input v-model="form.name" class="ml-input w-full" maxlength="64" placeholder="例如：产品研发" />
        </label>
        <label class="block">
          <span class="mb-1.5 block text-[length:calc(12px*var(--ml-font-scale))] text-dim">描述</span>
          <textarea v-model="form.description" class="ml-input min-h-[84px] w-full resize-none" maxlength="255" placeholder="这个空间用来做什么" />
        </label>
      </div>
      <template #footer>
        <button type="button" class="ml-btn" @click="creating = false">取消</button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="saving" @click="submitCreate">创建并进入</button>
      </template>
    </ModalDialog>
  </div>
</template>
