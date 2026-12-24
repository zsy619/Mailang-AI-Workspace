<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { History, Loader2, RotateCcw } from 'lucide-vue-next'

import ModalDialog from '@/components/ui/ModalDialog.vue'
import { getBotRevision, listBotRevisions, restoreBotRevision } from '@/features/bot/api'
import type { BotRevision, BotRevisionDetail } from '@/lib/types'
import { useAppStore } from '@/stores/app'
import { useToast } from '@/lib/toast'
import { relativeTime } from '@/lib/utils'

const props = defineProps<{ botId: string; refreshKey?: number }>()
const emit = defineEmits<{ restored: [] }>()

const app = useAppStore()
const toast = useToast()

const revisions = ref<BotRevision[]>([])
const loading = ref(true)
const restoring = ref<number | null>(null)
const preview = ref<BotRevisionDetail | null>(null)
const previewOpen = ref(false)
const confirmRestore = ref<BotRevision | null>(null)

const hasHistory = computed(() => revisions.value.length > 0)

async function load() {
  loading.value = true
  try {
    revisions.value = await listBotRevisions(props.botId)
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    loading.value = false
  }
}

onMounted(() => void load())
watch(() => props.botId, () => void load())
// 父组件在保存 Bot 后会递增 refreshKey：保存会产生新版本，
// 列表不跟着刷新的话，用户会以为「保存没生效」。
watch(() => props.refreshKey, () => void load())

async function openPreview(item: BotRevision) {
  try {
    preview.value = await getBotRevision(props.botId, item.version)
    previewOpen.value = true
  } catch (err) {
    toast.error((err as Error).message)
  }
}

async function doRestore() {
  const target = confirmRestore.value
  if (!target) return
  restoring.value = target.version
  try {
    await restoreBotRevision(props.botId, target.version)
    confirmRestore.value = null
    toast.success(`已回滚到 v${target.version}`)
    app.bump()
    emit('restored')
    await load()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    restoring.value = null
  }
}
</script>

<template>
  <section class="mt-8 border-t border-line pt-6">
    <div class="mb-3 flex items-center justify-between">
      <h3 class="flex items-center gap-1.5 text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">
        <History :size="14" class="text-dim2" />
        版本历史
      </h3>
      <button type="button" class="text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2 transition hover:text-ink" @click="load">
        刷新
      </button>
    </div>

    <div v-if="loading" class="space-y-2">
      <div v-for="i in 2" :key="i" class="ml-skeleton h-[58px]" />
    </div>

    <div
      v-else-if="!hasHistory"
      class="rounded-xl border border-dashed border-line px-4 py-5 text-center text-[length:calc(12.5px*var(--ml-font-scale))] text-dim2"
    >
      还没有版本记录。修改并保存 Bot 后会自动生成一个版本。
    </div>

    <div v-else class="divide-y divide-[var(--ml-border)] overflow-hidden rounded-xl border border-line bg-surface">
      <div
        v-for="item in revisions"
        :key="item.id"
        class="flex items-center gap-3 px-4 py-3 transition hover:bg-hover"
      >
        <span
          class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[length:calc(11.5px*var(--ml-font-scale))] font-semibold"
          :class="item.current ? 'bg-accent-soft text-accent' : 'bg-hover text-dim'"
        >
          v{{ item.version }}
        </span>

        <div class="min-w-0 flex-1">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="truncate text-[length:calc(12.5px*var(--ml-font-scale))] text-ink">
              {{ item.summary || '（无摘要）' }}
            </span>
            <span v-if="item.current" class="ml-chip ml-chip-accent">当前</span>
          </div>
          <div class="mt-0.5 truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
            <span v-if="item.changed.length">改了 {{ item.changed.join('、') }}</span>
            <span v-else>初始版本</span>
            · {{ relativeTime(item.created_at) }}
            <span v-if="item.skill_count">· {{ item.skill_count }} 个 Skill</span>
          </div>
        </div>

        <div class="flex shrink-0 items-center gap-1">
          <button
            type="button"
            class="rounded-lg px-2 py-1 text-[length:calc(11.5px*var(--ml-font-scale))] text-dim transition hover:bg-hover hover:text-ink"
            @click="openPreview(item)"
          >
            查看
          </button>
          <button
            type="button"
            class="rounded-lg px-2 py-1 text-[length:calc(11.5px*var(--ml-font-scale))] transition hover:bg-hover disabled:opacity-40"
            :class="item.current ? 'text-dim2' : 'text-accent hover:text-accent'"
            :disabled="item.current || restoring !== null"
            :title="item.current ? '已经是当前版本' : `回滚到 v${item.version}`"
            @click="confirmRestore = item"
          >
            <span class="flex items-center gap-1">
              <Loader2 v-if="restoring === item.version" :size="12" class="animate-spin" />
              <RotateCcw v-else :size="12" />
              回滚
            </span>
          </button>
        </div>
      </div>
    </div>

    <p class="mt-2 text-[length:calc(11px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim2">
      每次保存 Bot 或调整 Skill 绑定都会生成一个版本。回滚同样会留下记录，所以回滚错了还能再退回去。
    </p>

    <!-- 版本详情 -->
    <ModalDialog
      v-model="previewOpen"
      :title="preview ? `v${preview.version} 的配置` : '版本详情'"
      :width="620"
    >
      <div v-if="preview" class="space-y-3.5">
        <div class="grid gap-3 sm:grid-cols-2">
          <div>
            <label class="ml-label">名称</label>
            <div class="ml-input flex items-center bg-hover">{{ preview.payload.name || '（空）' }}</div>
          </div>
          <div>
            <label class="ml-label">Temperature</label>
            <div class="ml-input flex items-center bg-hover">{{ preview.payload.temperature }}</div>
          </div>
        </div>
        <div>
          <label class="ml-label">系统提示词</label>
          <div
            class="max-h-[220px] overflow-y-auto whitespace-pre-wrap rounded-[9px] border border-line bg-hover px-2.5 py-2 text-[length:calc(12px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-ink"
          >
            {{ preview.payload.system_prompt || '（空）' }}
          </div>
        </div>
        <div v-if="preview.payload.tags.length" class="flex flex-wrap gap-1">
          <span v-for="tag in preview.payload.tags" :key="tag" class="ml-chip">{{ tag }}</span>
        </div>
        <div class="text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
          绑定了 {{ preview.payload.skill_ids.length }} 个 Skill ·
          允许工具调用：{{ preview.payload.allow_tools ? '是' : '否' }} ·
          需要人工验收：{{ preview.payload.require_review ? '是' : '否' }}
        </div>
      </div>
    </ModalDialog>

    <!-- 回滚确认 -->
    <ModalDialog
      :model-value="!!confirmRestore"
      title="回滚到历史版本"
      :width="420"
      @update:model-value="confirmRestore = null"
    >
      <p class="text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">
        把 Bot 的配置恢复到
        <span class="font-medium text-ink">v{{ confirmRestore?.version }}</span>
        的状态：{{ confirmRestore?.summary }}。
      </p>
      <p class="mt-2 text-[length:calc(12px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim2">
        回滚会先生成一个新版本记录，所以这一步本身也可以再退回去。
      </p>
      <footer class="mt-5 flex justify-end gap-2">
        <button type="button" class="ml-btn" @click="confirmRestore = null">取消</button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="restoring !== null" @click="doRestore">
          <Loader2 v-if="restoring !== null" :size="14" class="animate-spin" />
          回滚
        </button>
      </footer>
    </ModalDialog>
  </section>
</template>
