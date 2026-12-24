<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Check, Loader2, Puzzle } from 'lucide-vue-next'

import { getBotSkillIds, listSkills, setBotSkillIds } from '@/features/skill/api'
import type { Skill } from '@/lib/types'
import { useToast } from '@/lib/toast'

const props = defineProps<{ botId: string }>()
const emit = defineEmits<{ changed: [] }>()

const toast = useToast()
const skills = ref<Skill[]>([])
const selected = ref<string[]>([])
const loading = ref(true)
const saving = ref(false)

const selectable = computed(() => skills.value.filter((s) => s.enabled))

const grouped = computed(() => {
  const map = new Map<string, Skill[]>()
  for (const skill of selectable.value) {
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
    const [skillData, boundIds] = await Promise.all([listSkills(), getBotSkillIds(props.botId)])
    skills.value = skillData
    selected.value = boundIds
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    loading.value = false
  }
}

onMounted(() => void load())
watch(() => props.botId, () => void load())

function isSelected(id: string): boolean {
  return selected.value.includes(id)
}

function toggle(id: string) {
  selected.value = isSelected(id)
    ? selected.value.filter((item) => item !== id)
    : [...selected.value, id]
}

async function save() {
  saving.value = true
  try {
    const ids = await setBotSkillIds(props.botId, selected.value)
    selected.value = ids
    // 绑定变更也会产生一个 Bot 版本，通知父组件刷新版本历史。
    emit('changed')
    toast.success('Skill 绑定已保存')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section class="mt-8 border-t border-line pt-6">
    <div class="mb-3 flex items-center justify-between">
      <h3 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">Skill</h3>
      <button type="button" class="ml-btn ml-btn-sm" :disabled="saving || loading" @click="save">
        <Loader2 v-if="saving" :size="13" class="animate-spin" />
        <Check v-else :size="13" />
        保存绑定
      </button>
    </div>

    <div v-if="loading" class="space-y-2">
      <div v-for="i in 3" :key="i" class="ml-skeleton h-10" />
    </div>

    <p v-else-if="!selectable.length" class="rounded-xl border border-dashed border-line px-4 py-5 text-center text-[length:calc(12.5px*var(--ml-font-scale))] text-dim2">
      当前空间还没有可用的 Skill，去「设置 → Skill」创建一个。
    </p>

    <div v-else class="space-y-4">
      <div v-for="[category, items] in grouped" :key="category">
        <div class="ml-group-label !px-0">{{ category }}</div>
        <div class="grid gap-2 sm:grid-cols-2">
          <button
            v-for="skill in items"
            :key="skill.id"
            type="button"
            class="flex items-start gap-2.5 rounded-xl border px-3 py-2.5 text-left transition"
            :class="isSelected(skill.id) ? 'border-accent bg-accent-soft' : 'border-line hover:bg-hover'"
            :aria-pressed="isSelected(skill.id)"
            @click="toggle(skill.id)"
          >
            <span
              class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-[5px] border"
              :class="isSelected(skill.id) ? 'border-accent bg-accent text-white' : 'border-line'"
            >
              <Check v-if="isSelected(skill.id)" :size="11" />
            </span>
            <span class="min-w-0 flex-1">
              <span class="flex flex-wrap items-center gap-1.5">
                <span class="truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">
                  {{ skill.name }}
                </span>
                <span class="ml-chip">{{ skill.kind === 'tool' ? '工具型' : '指令型' }}</span>
              </span>
              <span class="mt-0.5 block line-clamp-2 text-[length:calc(11px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
                {{ skill.kind === 'tool' ? `工具：${skill.tool_name}` : skill.description || skill.instruction }}
              </span>
            </span>
          </button>
        </div>
      </div>

      <p class="flex items-start gap-1.5 text-[length:calc(11.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim2">
        <Puzzle :size="13" class="mt-0.5 shrink-0" />
        指令型 Skill 会注入系统提示词；工具型 Skill 会收窄这个 Bot 能调用的只读工具集（需同时开启「允许工具调用」）。
      </p>
    </div>
  </section>
</template>
