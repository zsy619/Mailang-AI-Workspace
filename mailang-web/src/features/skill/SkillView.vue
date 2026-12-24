<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Check,
  Loader2,
  Pencil,
  Plus,
  Puzzle,
  Trash2,
  Wrench,
} from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import EmptyState from '@/components/ui/EmptyState.vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import SkillDialog from './components/SkillDialog.vue'
import SkillRecycleBin from './components/SkillRecycleBin.vue'
import { createSkill, deleteSkill, listSkills, listTools, updateSkill } from './api'
import type { ToolInfo } from './api'
import type { Skill, SkillInput } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useToast } from '@/lib/toast'

const app = useAppStore()
const toast = useToast()

const skills = ref<Skill[]>([])
const tools = ref<ToolInfo[]>([])
const loading = ref(true)
const saving = ref(false)
const dialogOpen = ref(false)
const editing = ref<Skill | null>(null)
const deleting = ref<Skill | null>(null)
const recycleOpen = ref(false)

const enabledCount = computed(() => skills.value.filter((s) => s.enabled).length)

const grouped = computed(() => {
  const map = new Map<string, Skill[]>()
  for (const skill of skills.value) {
    const key = skill.category || '未分类'
    const list = map.get(key) ?? []
    list.push(skill)
    map.set(key, list)
  }
  return Array.from(map.entries()).sort((a, b) => a[0].localeCompare(b[0], 'zh-CN'))
})

async function load() {
  loading.value = true
  try {
    const [skillData, toolData] = await Promise.all([listSkills(), listTools()])
    skills.value = skillData
    tools.value = toolData
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    loading.value = false
  }
}

onMounted(() => void load())

function openCreate() {
  editing.value = null
  dialogOpen.value = true
}

function openEdit(skill: Skill) {
  editing.value = skill
  dialogOpen.value = true
}

async function submit(input: SkillInput) {
  saving.value = true
  try {
    if (editing.value) {
      await updateSkill(editing.value.id, input)
      toast.success('Skill 已保存')
    } else {
      await createSkill(input)
      toast.success('Skill 已创建')
    }
    dialogOpen.value = false
    app.bump()
    await load()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}

async function toggleEnabled(skill: Skill) {
  try {
    await updateSkill(skill.id, {
      name: skill.name,
      description: skill.description,
      icon: skill.icon,
      category: skill.category,
      kind: skill.kind,
      instruction: skill.instruction,
      tool_name: skill.tool_name,
      enabled: !skill.enabled,
    })
    await load()
  } catch (err) {
    toast.error((err as Error).message)
  }
}

async function remove() {
  if (!deleting.value) return
  const target = deleting.value
  try {
    await deleteSkill(target.id)
    deleting.value = null
    app.bump()
    toast.success('Skill 已移入回收站')
    await load()
  } catch (err) {
    toast.error((err as Error).message)
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="Skill" description="可复用的能力单元：注入提示词，或暴露一个只读工具">
      <template #actions>
        <button type="button" class="ml-btn" title="回收站" @click="recycleOpen = true">
          <Trash2 :size="14" />
          回收站
        </button>
        <button type="button" class="ml-btn ml-btn-primary" @click="openCreate">
          <Plus :size="14" />
          新建 Skill
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[960px] px-8 py-7 pb-16">
        <div class="mb-5 flex flex-wrap items-center gap-2 text-[length:calc(12px*var(--ml-font-scale))] text-dim">
          <span class="ml-chip">共 {{ skills.length }} 个</span>
          <span class="ml-chip">启用 {{ enabledCount }} 个</span>
          <span>在 Bot 详情页可以把这些 Skill 绑定给具体的 Bot。</span>
        </div>

        <div v-if="loading" class="space-y-2">
          <div v-for="i in 4" :key="i" class="ml-skeleton h-[74px]" />
        </div>

        <EmptyState
          v-else-if="!skills.length"
          title="还没有 Skill"
          description="Skill 是一段可复用的指令或一个只读工具。创建后可以在 Bot 详情页绑定。"
        >
          <template #icon><Puzzle :size="20" /></template>
          <template #action>
            <button type="button" class="ml-btn ml-btn-primary" @click="openCreate">
              <Plus :size="14" />
              新建 Skill
            </button>
          </template>
        </EmptyState>

        <div v-else class="space-y-6">
          <section v-for="[category, items] in grouped" :key="category">
            <div class="ml-group-label !px-0">{{ category }}</div>
            <div class="divide-y divide-[var(--ml-border)] overflow-hidden rounded-xl border border-line bg-surface">
              <div
                v-for="skill in items"
                :key="skill.id"
                class="flex items-center gap-3 px-4 py-3 transition hover:bg-hover"
              >
                <span
                  class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg"
                  :class="skill.kind === 'tool' ? 'bg-accent-soft text-accent' : 'bg-hover text-dim'"
                >
                  <Wrench v-if="skill.kind === 'tool'" :size="15" />
                  <Puzzle v-else :size="15" />
                </span>

                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="truncate text-[length:calc(13px*var(--ml-font-scale))] font-medium text-ink">
                      {{ skill.name }}
                    </span>
                    <span v-if="skill.builtin" class="ml-chip">内置</span>
                    <span class="ml-chip">{{ skill.kind === 'tool' ? '工具型' : '指令型' }}</span>
                    <span v-if="!skill.enabled" class="ml-chip">已停用</span>
                  </div>
                  <p class="mt-0.5 truncate text-[length:calc(11.5px*var(--ml-font-scale))] text-dim">
                    {{ skill.kind === 'tool' ? `工具：${skill.tool_name}` : skill.description || skill.instruction }}
                  </p>
                </div>

                <div class="flex shrink-0 items-center gap-1">
                  <button
                    type="button"
                    class="rounded-lg p-1.5 text-dim2 transition hover:bg-hover hover:text-ink"
                    :title="skill.enabled ? '停用' : '启用'"
                    @click="toggleEnabled(skill)"
                  >
                    <Check v-if="skill.enabled" :size="15" />
                    <Loader2 v-else :size="15" />
                  </button>
                  <button
                    type="button"
                    class="rounded-lg p-1.5 text-dim2 transition hover:bg-hover hover:text-ink"
                    title="编辑"
                    @click="openEdit(skill)"
                  >
                    <Pencil :size="15" />
                  </button>
                  <button
                    type="button"
                    class="rounded-lg p-1.5 text-dim2 transition hover:bg-hover hover:text-red-500 disabled:opacity-40"
                    title="删除"
                    :disabled="skill.builtin"
                    @click="deleting = skill"
                  >
                    <Trash2 :size="15" />
                  </button>
                </div>
              </div>
            </div>
          </section>
        </div>
      </div>
    </div>

    <SkillDialog
      v-model="dialogOpen"
      :skill="editing"
      :tools="tools"
      :saving="saving"
      @submit="submit"
    />

    <ModalDialog
      :model-value="!!deleting"
      title="删除 Skill"
      :width="420"
      @update:model-value="deleting = null"
    >
      <p class="text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
        删除 <span class="font-medium text-ink">{{ deleting?.name }}</span>
        后，绑定它的 Bot 会立即失去这个能力。Skill 会移入回收站，可以随时恢复。
      </p>
      <footer class="mt-5 flex justify-end gap-2">
        <button type="button" class="ml-btn" @click="deleting = null">取消</button>
        <button type="button" class="ml-btn ml-btn-danger" @click="remove">移入回收站</button>
      </footer>
    </ModalDialog>

    <SkillRecycleBin v-model="recycleOpen" @changed="load" />
  </div>
</template>
