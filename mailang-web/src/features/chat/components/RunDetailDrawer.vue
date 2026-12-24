<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { AlertCircle, Clock, Cpu, RefreshCw, X } from 'lucide-vue-next'

import { listRuns } from '../api'
import type { RunRecord } from '@/lib/types'
import { formatCostCompact } from '@/lib/cost'
import { formatNumber } from '@/lib/utils'

const props = defineProps<{
  modelValue: boolean
  conversationId: string
  /** 流式结束后递增，用于自动刷新面板 */
  refreshKey?: number
}>()

const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()

const runs = ref<RunRecord[]>([])
const loading = ref(false)
const error = ref<string | null>(null)

const statusMeta: Record<string, { label: string; cls: string }> = {
  running: { label: '运行中', cls: 'bg-accent-soft text-accent' },
  completed: { label: '已完成', cls: 'bg-hover text-dim' },
  cancelled: { label: '已停止', cls: 'bg-hover text-dim' },
  failed: { label: '失败', cls: 'bg-red-500/10 text-red-500' },
}

const summary = computed(() => {
  const total = runs.value.length
  const failed = runs.value.filter((r) => r.status === 'failed').length
  const cost = runs.value.reduce((sum, r) => sum + (r.cost_micros || 0), 0)
  const avg =
    total === 0
      ? 0
      : Math.round(runs.value.reduce((sum, r) => sum + (r.duration_ms || 0), 0) / total)
  return { total, failed, cost, avg }
})

async function load() {
  if (!props.conversationId) return
  loading.value = true
  error.value = null
  try {
    runs.value = await listRuns(props.conversationId, 30)
  } catch (err) {
    error.value = (err as Error).message
  } finally {
    loading.value = false
  }
}

function close() {
  emit('update:modelValue', false)
}

function fmtDuration(ms: number): string {
  if (!ms) return '—'
  if (ms < 1000) return `${ms}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
  return `${Math.floor(ms / 60_000)}m${Math.round((ms % 60_000) / 1000)}s`
}

function fmtTime(iso: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`
}

onMounted(() => void load())
watch(() => props.conversationId, () => void load())
watch(() => props.modelValue, (open) => {
  if (open) void load()
})
watch(() => props.refreshKey, () => {
  if (props.modelValue) void load()
})
</script>

<template>
  <Teleport to="body">
    <Transition name="drawer">
      <div v-if="modelValue" class="fixed inset-0 z-50 flex justify-end">
        <div class="absolute inset-0 bg-black/25 backdrop-blur-[1px]" @click="close" />
        <aside
          class="relative flex h-full w-[min(460px,100vw)] flex-col border-l border-line bg-surface shadow-[var(--ml-shadow-lift)]"
          role="dialog"
          aria-label="运行详情"
        >
          <header class="flex h-14 shrink-0 items-center gap-2 border-b border-line px-4">
            <div class="min-w-0 flex-1">
              <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">运行详情</h2>
              <p class="truncate text-[length:calc(11px*var(--ml-font-scale))] text-dim2">
                本次会话共 {{ summary.total }} 次运行
                <template v-if="summary.failed"> · {{ summary.failed }} 次失败</template>
              </p>
            </div>
            <button
              type="button"
              class="rounded-lg p-1.5 text-dim2 transition hover:bg-hover hover:text-ink"
              title="刷新"
              :disabled="loading"
              @click="load"
            >
              <RefreshCw :size="14" :class="loading ? 'animate-spin' : ''" />
            </button>
            <button
              type="button"
              class="rounded-lg p-1.5 text-dim2 transition hover:bg-hover hover:text-ink"
              title="关闭"
              @click="close"
            >
              <X :size="15" />
            </button>
          </header>

          <div class="border-b border-line px-4 py-3">
            <div class="grid grid-cols-3 gap-2 text-center">
              <div>
                <div class="text-[length:calc(14px*var(--ml-font-scale))] font-semibold tabular-nums text-ink">
                  {{ formatCostCompact(summary.cost) }}
                </div>
                <div class="text-[10.5px] text-dim2">合计成本</div>
              </div>
              <div>
                <div class="text-[length:calc(14px*var(--ml-font-scale))] font-semibold tabular-nums text-ink">
                  {{ fmtDuration(summary.avg) }}
                </div>
                <div class="text-[10.5px] text-dim2">平均耗时</div>
              </div>
              <div>
                <div class="text-[length:calc(14px*var(--ml-font-scale))] font-semibold tabular-nums text-ink">
                  {{ runs.reduce((s, r) => s + (r.total_tokens || 0), 0) }}
                </div>
                <div class="text-[10.5px] text-dim2">合计 tokens</div>
              </div>
            </div>
          </div>

          <div class="min-h-0 flex-1 overflow-y-auto p-3">
            <div v-if="loading && !runs.length" class="space-y-2">
              <div v-for="i in 4" :key="i" class="ml-skeleton h-16" />
            </div>

            <div v-else-if="error" class="rounded-xl border border-red-200 bg-red-50 p-3 text-[12px] text-red-600 dark:border-red-900/50 dark:bg-red-950/30 dark:text-red-400">
              {{ error }}
            </div>

            <p v-else-if="!runs.length" class="px-2 py-8 text-center text-[12px] text-dim2">
              这个会话还没有运行记录。
            </p>

            <ul v-else class="space-y-2">
              <li
                v-for="run in runs"
                :key="run.id"
                class="rounded-xl border border-line px-3 py-2.5"
              >
                <div class="flex items-center gap-2">
                  <span
                    class="rounded-full px-2 py-0.5 text-[10.5px] font-medium"
                    :class="statusMeta[run.status]?.cls ?? 'bg-hover text-dim'"
                  >
                    {{ statusMeta[run.status]?.label ?? run.status }}
                  </span>
                  <span class="inline-flex items-center gap-1 text-[11px] text-dim2">
                    <Cpu :size="11" />{{ run.model_name || '未知模型' }}
                  </span>
                  <span class="ml-auto inline-flex items-center gap-1 text-[11px] tabular-nums text-dim2">
                    <Clock :size="11" />{{ fmtDuration(run.duration_ms) }}
                  </span>
                </div>

                <div class="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-dim2">
                  <span class="tabular-nums">
                    {{ formatNumber(run.total_tokens) }} tokens
                    <span class="text-dim2/70">({{ formatNumber(run.prompt_tokens) }} 入 / {{ formatNumber(run.completion_tokens) }} 出)</span>
                  </span>
                  <span class="tabular-nums">{{ formatCostCompact(run.cost_micros) }}</span>
                  <span class="tabular-nums">{{ fmtTime(run.started_at) }}</span>
                  <span v-if="run.attempt > 1">第 {{ run.attempt }} 次</span>
                </div>

                <div
                  v-if="run.error"
                  class="mt-1.5 flex items-start gap-1.5 rounded-lg bg-red-50 px-2 py-1.5 text-[11px] leading-relaxed text-red-600 dark:bg-red-950/30 dark:text-red-400"
                >
                  <AlertCircle :size="11" class="mt-0.5 shrink-0" />
                  <span class="min-w-0 break-words">{{ run.error }}</span>
                </div>
              </li>
            </ul>
          </div>

          <footer class="shrink-0 border-t border-line px-4 py-2.5">
            <p class="text-[10.5px] leading-relaxed text-dim2">
              记录的是每次生成的模型、用量、成本与失败原文。成本按模型参考单价估算，非账单金额。
            </p>
          </footer>
        </aside>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.drawer-enter-active,
.drawer-leave-active {
  transition: opacity 180ms ease;
}
.drawer-enter-active > aside,
.drawer-leave-active > aside {
  transition: transform 220ms cubic-bezier(0.2, 0.8, 0.2, 1);
}
.drawer-enter-from,
.drawer-leave-to {
  opacity: 0;
}
.drawer-enter-from > aside,
.drawer-leave-to > aside {
  transform: translateX(16px);
}
</style>
