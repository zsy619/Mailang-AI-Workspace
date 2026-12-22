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
  Search,
  Sparkles,
} from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import type { Skill, Workspace } from '@/lib/types'
import { listSkills, listWorkspaces } from './api'
import { useSessionStore } from '@/stores/session'

const router = useRouter()
const session = useSessionStore()

const workspaces = ref<Workspace[]>([])
const skills = ref<Skill[]>([])
const loading = ref(true)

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

onMounted(async () => {
  try {
    const [ws, sk] = await Promise.all([listWorkspaces(), listSkills()])
    workspaces.value = ws
    skills.value = sk
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="空间" description="工作空间、Skills 与知识库的统一入口" />

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[960px] px-8 py-7 pb-16">
        <!-- workspaces -->
        <section>
          <h2 class="mb-3 text-[13px] font-semibold text-ink">工作空间</h2>
          <div v-if="loading" class="ml-skeleton h-[92px]" />
          <div v-else class="grid gap-3 sm:grid-cols-2">
            <button
              v-for="ws in workspaces"
              :key="ws.id"
              type="button"
              class="ml-card ml-card-hover flex items-start gap-3 p-4 text-left"
              @click="router.push(`/spaces/${ws.id}`)"
            >
              <span class="flex h-10 w-10 items-center justify-center rounded-xl bg-accent-soft text-accent">
                <FolderOpen :size="17" />
              </span>
              <span class="min-w-0 flex-1">
                <span class="flex items-center gap-1.5">
                  <span class="truncate text-[13px] font-semibold text-ink">{{ ws.name }}</span>
                  <span v-if="ws.id === session.workspace?.id" class="ml-chip ml-chip-accent">当前</span>
                </span>
                <span class="mt-0.5 block truncate text-[11.5px] text-dim">
                  {{ ws.description || '未填写描述' }}
                </span>
                <span class="mt-2 block text-[11px] text-dim2">
                  {{ ws.bot_count }} 个 Bot · {{ ws.conversation_count }} 个会话
                </span>
              </span>
              <ArrowUpRight :size="14" class="mt-1 text-dim2" />
            </button>
          </div>
        </section>

        <!-- skills -->
        <section class="mt-8">
          <div class="mb-1 flex items-center justify-between">
            <h2 class="text-[13px] font-semibold text-ink">Skills</h2>
            <span class="ml-chip">P1 能力预留</span>
          </div>
          <p class="mb-3 text-[12px] text-dim">
            Skill 是可复用的能力单元；Bot 绑定 Skills 后，Agent 引擎在任务执行时可调用它们。
          </p>

          <div v-if="loading" class="grid gap-2 sm:grid-cols-3">
            <div v-for="i in 3" :key="i" class="ml-skeleton h-16" />
          </div>

          <div v-else class="space-y-4">
            <div v-for="[category, items] in groupedSkills" :key="category">
              <div class="mb-1.5 text-[11px] font-semibold uppercase tracking-wide text-dim2">{{ category }}</div>
              <div class="grid gap-2 sm:grid-cols-3">
                <div v-for="skill in items" :key="skill.id" class="ml-card flex items-start gap-2.5 p-3">
                  <span class="mt-0.5 flex h-7 w-7 items-center justify-center rounded-lg bg-hover text-dim">
                    <component :is="iconMap[skill.icon] ?? Sparkles" :size="14" />
                  </span>
                  <div class="min-w-0">
                    <div class="truncate text-[12.5px] font-medium text-ink">{{ skill.name }}</div>
                    <div class="line-clamp-2 text-[11px] leading-relaxed text-dim2">{{ skill.description }}</div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </section>

        <!-- knowledge -->
        <section class="mt-8">
          <h2 class="mb-3 text-[13px] font-semibold text-ink">知识库</h2>
          <div class="rounded-xl border border-dashed border-line px-5 py-8 text-center">
            <span class="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-xl bg-hover text-dim">
              <Database :size="17" />
            </span>
            <p class="text-[12.5px] font-medium text-ink">知识库检索将在 P2 交付</p>
            <p class="mx-auto mt-1 max-w-[420px] text-[11.5px] leading-relaxed text-dim2">
              文档解析、分块、向量化与 RAG 检索的接口已在后端模块中预留（knowledge），当前版本不做伪实现。
            </p>
            <div class="mt-3 flex items-center justify-center gap-2 text-[11px] text-dim2">
              <BookOpen :size="12" />
              详见 mailang-docs/roadmap.md
            </div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>
