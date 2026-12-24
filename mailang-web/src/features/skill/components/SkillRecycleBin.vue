<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { AlertTriangle, Loader2, Puzzle, RotateCcw, Trash2, Wrench } from 'lucide-vue-next'

import ModalDialog from '@/components/ui/ModalDialog.vue'
import { listDeletedSkills, purgeAllTrashedSkills, purgeSkill, restoreSkill } from '../api'
import type { Skill } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useToast } from '@/lib/toast'
import { relativeTime } from '@/lib/utils'

const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; changed: [] }>()

const app = useAppStore()
const toast = useToast()

const items = ref<Skill[]>([])
const loading = ref(false)
const error = ref<string | null>(null)
const restoring = ref<string | null>(null)
const purging = ref<string | null>(null)
const confirming = ref<Skill | null>(null)
const confirmAll = ref(false)
const purgingAll = ref(false)

const hasItems = computed(() => items.value.length > 0)

async function load() {
  loading.value = true
  error.value = null
  try {
    items.value = await listDeletedSkills(50)
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

async function restore(skill: Skill) {
  restoring.value = skill.id
  try {
    await restoreSkill(skill.id)
    items.value = items.value.filter((s) => s.id !== skill.id)
    toast.success(`已恢复「${skill.name}」`)
    app.bump()
    // 恢复后主列表要重新拉：主列表不知道回收站里发生了什么。
    emit('changed')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    restoring.value = null
  }
}

async function purge(skill: Skill) {
  purging.value = skill.id
  try {
    await purgeSkill(skill.id)
    items.value = items.value.filter((s) => s.id !== skill.id)
    toast.success('已彻底删除')
    confirming.value = null
    app.bump()
    emit('changed')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    purging.value = null
  }
}

async function purgeEverything() {
  purgingAll.value = true
  try {
    const res = await purgeAllTrashedSkills()
    items.value = []
    confirmAll.value = false
    toast.success(res.purged > 0 ? `已彻底删除 ${res.purged} 个 Skill` : '回收站已经是空的')
    app.bump()
    emit('changed')
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    purgingAll.value = false
  }
}

function close() {
  emit('update:modelValue', false)
}

onMounted(() => {
  if (props.modelValue) void load()
})

watch(
  () => props.modelValue,
  (open) => {
    if (open) void load()
  },
)
</script>

<template>
  <ModalDialog
    :model-value="modelValue"
    title="Skill 回收站"
    description="删除的 Skill 会先放到这里，可以随时恢复；绑定它的 Bot 也会一并恢复"
    :width="560"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div v-if="loading && !hasItems" class="space-y-2">
      <div v-for="i in 3" :key="i" class="ml-skeleton h-14" />
    </div>

    <div
      v-else-if="error"
      class="rounded-xl border border-red-200 bg-red-50 px-3 py-2 text-[12px] leading-relaxed text-red-600 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-400"
    >
      读取回收站失败：{{ error }}
    </div>

    <div v-else-if="!hasItems" class="rounded-xl border border-dashed border-line px-4 py-10 text-center">
      <Trash2 :size="18" class="mx-auto mb-2 text-dim2" />
      <p class="text-[12.5px] text-dim">回收站是空的。</p>
      <p class="mt-1 text-[11.5px] text-dim2">删除 Skill 后可以在这里恢复。</p>
    </div>

    <ul v-else class="max-h-[420px] space-y-1.5 overflow-y-auto">
      <li
        v-for="item in items"
        :key="item.id"
        class="flex items-center gap-3 rounded-xl border border-line px-3 py-2.5"
      >
        <span
          class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg"
          :class="item.kind === 'tool' ? 'bg-accent-soft text-accent' : 'bg-hover text-dim'"
        >
          <Wrench v-if="item.kind === 'tool'" :size="15" />
          <Puzzle v-else :size="15" />
        </span>
        <div class="min-w-0 flex-1">
          <div class="truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">
            {{ item.name }}
          </div>
          <div class="truncate text-[11px] text-dim2">
            {{ item.kind === 'tool' ? `工具：${item.tool_name}` : item.description || item.instruction }}
            · 删除于 {{ relativeTime(item.deleted_at) }}
          </div>
        </div>
        <div class="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            class="ml-btn ml-btn-sm"
            :disabled="restoring === item.id || purging === item.id"
            @click="restore(item)"
          >
            <Loader2 v-if="restoring === item.id" :size="13" class="animate-spin" />
            <RotateCcw v-else :size="13" />
            恢复
          </button>
          <button
            type="button"
            class="ml-btn ml-btn-sm ml-btn-danger"
            :disabled="restoring === item.id || purging === item.id"
            title="彻底删除，不可恢复"
            @click="confirming = item"
          >
            <Trash2 :size="13" />
          </button>
        </div>
      </li>
    </ul>

    <template #footer>
      <button
        v-if="hasItems"
        type="button"
        class="ml-btn ml-btn-danger mr-auto"
        @click="confirmAll = true"
      >
        <Trash2 :size="13" />
        清空回收站
      </button>
      <p v-else class="mr-auto text-[10.5px] leading-relaxed text-dim2">
        恢复后 Skill 会回到列表，Bot 绑定也会一并恢复。
      </p>
      <button type="button" class="ml-btn" @click="close">关闭</button>
    </template>
  </ModalDialog>

  <!-- 彻底删除二次确认：这是不可逆操作，必须明确说明后果 -->
  <Teleport to="body">
    <div v-if="confirming" class="fixed inset-0 z-[60] flex items-center justify-center p-4">
      <div class="fixed inset-0 bg-black/35 backdrop-blur-[2px]" @click="confirming = null" />
      <div class="relative z-10 w-full max-w-[400px] rounded-2xl border border-line bg-surface p-5 shadow-[var(--ml-shadow-lift)]">
        <div class="flex items-start gap-2.5">
          <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-red-500/10 text-red-500">
            <AlertTriangle :size="16" />
          </span>
          <div class="min-w-0">
            <h3 class="text-[15px] font-semibold text-ink">彻底删除「{{ confirming.name }}」？</h3>
            <p class="mt-1.5 text-[12.5px] leading-relaxed text-dim">
              该 Skill 与它的所有 Bot 绑定将被永久清除，
              <span class="font-medium text-ink">无法恢复</span>。
            </p>
            <p class="mt-1 text-[11.5px] text-dim2">如果只是想让它暂时不生效，用「移入回收站」就够了。</p>
          </div>
        </div>
        <div class="mt-5 flex justify-end gap-2">
          <button type="button" class="ml-btn" @click="confirming = null">取消</button>
          <button
            type="button"
            class="ml-btn ml-btn-danger"
            :disabled="purging === confirming.id"
            @click="purge(confirming)"
          >
            <Loader2 v-if="purging === confirming.id" :size="13" class="animate-spin" />
            <Trash2 v-else :size="13" />
            彻底删除
          </button>
        </div>
      </div>
    </div>
  </Teleport>

  <!-- 清空回收站：批量销毁，同样需要明确说明不可恢复 -->
  <Teleport to="body">
    <div v-if="confirmAll" class="fixed inset-0 z-[60] flex items-center justify-center p-4">
      <div class="fixed inset-0 bg-black/35 backdrop-blur-[2px]" @click="confirmAll = false" />
      <div class="relative z-10 w-full max-w-[400px] rounded-2xl border border-line bg-surface p-5 shadow-[var(--ml-shadow-lift)]">
        <div class="flex items-start gap-2.5">
          <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-red-500/10 text-red-500">
            <AlertTriangle :size="16" />
          </span>
          <div class="min-w-0">
            <h3 class="text-[15px] font-semibold text-ink">清空回收站？</h3>
            <p class="mt-1.5 text-[12.5px] leading-relaxed text-dim">
              回收站里的 <span class="font-medium text-ink">{{ items.length }} 个 Skill</span>将被永久清除，
              包含它们的全部 Bot 绑定，
              <span class="font-medium text-ink">无法恢复</span>。
            </p>
            <p class="mt-1 text-[11.5px] text-dim2">当前列表中的 Skill 不受影响。</p>
          </div>
        </div>
        <div class="mt-5 flex justify-end gap-2">
          <button type="button" class="ml-btn" @click="confirmAll = false">取消</button>
          <button type="button" class="ml-btn ml-btn-danger" :disabled="purgingAll" @click="purgeEverything">
            <Loader2 v-if="purgingAll" :size="13" class="animate-spin" />
            <Trash2 v-else :size="13" />
            清空
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
