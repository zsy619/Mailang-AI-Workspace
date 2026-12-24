<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { AlertTriangle, Loader2, RotateCcw, Trash2 } from 'lucide-vue-next'

import Avatar from '@/components/ui/Avatar.vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import { listDeletedConversations, purgeAllTrashed, purgeConversation, restoreConversation } from '../api'
import type { Conversation } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useToast } from '@/lib/toast'
import { relativeTime } from '@/lib/utils'

const props = defineProps<{ modelValue: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; restored: [conversation: Conversation] }>()

const app = useAppStore()
const toast = useToast()

const items = ref<Conversation[]>([])
const loading = ref(false)
const error = ref<string | null>(null)
const restoring = ref<string | null>(null)
const purging = ref<string | null>(null)
const confirming = ref<Conversation | null>(null)
const confirmAll = ref(false)
const purgingAll = ref(false)

const hasItems = computed(() => items.value.length > 0)

async function load() {
  loading.value = true
  error.value = null
  try {
    items.value = await listDeletedConversations(50)
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

async function restore(conversation: Conversation) {
  restoring.value = conversation.id
  try {
    const restored = await restoreConversation(conversation.id)
    items.value = items.value.filter((c) => c.id !== conversation.id)
    toast.success(`已恢复「${restored.title || '未命名会话'}」`)
    emit('restored', restored)
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    restoring.value = null
  }
}

async function purge(conversation: Conversation) {
  purging.value = conversation.id
  try {
    await purgeConversation(conversation.id)
    items.value = items.value.filter((c) => c.id !== conversation.id)
    toast.success('已彻底删除')
    confirming.value = null
    app.bump()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    purging.value = null
  }
}

async function purgeEverything() {
  purgingAll.value = true
  try {
    const res = await purgeAllTrashed()
    items.value = []
    confirmAll.value = false
    toast.success(res.purged > 0 ? `已彻底删除 ${res.purged} 个会话` : '回收站已经是空的')
    app.bump()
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
    title="回收站"
    description="删除的会话会先放到这里，消息与历史都保留，可以随时恢复"
    :width="620"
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
      <p class="mt-1 text-[11.5px] text-dim2">删除会话后可以在这里恢复。</p>
    </div>

    <ul v-else class="max-h-[420px] space-y-1.5 overflow-y-auto">
      <li
        v-for="item in items"
        :key="item.id"
        class="flex items-center gap-3 rounded-xl border border-line px-3 py-2.5"
      >
        <Avatar :avatar="item.bot_avatar" :name="item.bot_name" :size="30" />
        <div class="min-w-0 flex-1">
          <div class="truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">
            {{ item.title || '未命名会话' }}
          </div>
          <div class="truncate text-[11px] text-dim2">
            {{ item.bot_name }} · {{ item.message_count }} 条 · 删除于 {{ relativeTime(item.deleted_at) }}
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
        恢复后会话回到列表，历史消息与统计一并回来。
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
              <h3 class="text-[15px] font-semibold text-ink">彻底删除「{{ confirming.title || '未命名会话' }}」？</h3>
              <p class="mt-1.5 text-[12.5px] leading-relaxed text-dim">
                该会话的消息、历史与运行记录将被永久清除，<span class="font-medium text-ink">无法恢复</span>。
              </p>
              <p class="mt-1 text-[11.5px] text-dim2">如果只是想让它不在列表里，用「恢复」旁边的删除就够了。</p>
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
                回收站里的 <span class="font-medium text-ink">{{ items.length }} 个会话</span>将被永久清除，
                包含全部消息与运行记录，<span class="font-medium text-ink">无法恢复</span>。
              </p>
              <p class="mt-1 text-[11.5px] text-dim2">当前列表中的会话不受影响。</p>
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
