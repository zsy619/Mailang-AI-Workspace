<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  AlertTriangle,
  CheckCircle2,
  DatabaseBackup,
  Loader2,
  RefreshCw,
  ShieldCheck,
  Stethoscope,
  Trash2,
} from 'lucide-vue-next'

import PageHeader from '@/components/layout/PageHeader.vue'
import ModalDialog from '@/components/ui/ModalDialog.vue'
import {
  cleanupOrphans,
  fetchMaintenanceStats,
  inspectOrphans,
  runBackup,
} from './maintenance-api'
import type { CleanupReport, MaintenanceStatsResponse, OrphanReport } from './maintenance-api'
import { useToast } from '@/lib/toast'

const toast = useToast()

const stats = ref<MaintenanceStatsResponse | null>(null)
const orphans = ref<OrphanReport | null>(null)
const loading = ref(true)
const working = ref(false)
const cleanupReport = ref<CleanupReport | null>(null)
const confirmingCleanup = ref(false)
const confirmingBackup = ref(false)

/** janitor 关心的三件事 + Skill 回收站，翻译成人话。 */
const janitorRows = computed(() => {
  const s = stats.value?.stats
  if (!s) return []
  const days = stats.value?.retention_days ?? 30
  return [
    { label: '孤儿运行记录', hint: '指向已删除会话的运行记录', value: s.orphan_runs, retention: null },
    { label: '僵尸消息', hint: '服务重启时卡在生成中的消息', value: s.zombie_messages, retention: null },
    {
      label: '过期回收站会话',
      hint: '删除超过保留期的会话，连同消息一起销毁',
      value: s.expired_trash,
      retention: days > 0 ? `保留 ${days} 天` : '不清理',
    },
    {
      label: '过期回收站 Skill',
      hint: '删除超过保留期的 Skill，连同 Bot 绑定一起销毁',
      value: s.expired_skill_trash,
      retention: days > 0 ? `保留 ${days} 天` : '不清理',
    },
  ]
})

const janitorTotal = computed(() => janitorRows.value.reduce((sum, row) => sum + row.value, 0))

async function load() {
  loading.value = true
  try {
    const [statsData, orphanData] = await Promise.all([fetchMaintenanceStats(), inspectOrphans()])
    stats.value = statsData
    orphans.value = orphanData
    // 刷新后清掉上一次的试运行结果：
    // 那是上一轮的状态，留着会让人以为它描述的是当前数据。
    cleanupReport.value = null
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    loading.value = false
  }
}

onMounted(() => void load())

/** 试运行清理：只统计，不删除。 */
async function previewCleanup() {
  working.value = true
  try {
    const report = await cleanupOrphans(false)
    cleanupReport.value = report
    if (report.total === 0) {
      toast.success('没有需要清理的孤儿行')
      confirmingCleanup.value = false
    } else {
      toast.success(`试运行完成：将清理 ${report.total} 行`)
    }
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    working.value = false
  }
}

/** 确认清理：真正删除。 */
async function confirmCleanup() {
  working.value = true
  try {
    const report = await cleanupOrphans(true)
    cleanupReport.value = report
    confirmingCleanup.value = false
    toast.success(`已清理 ${report.total} 行孤儿数据`)
    await load()
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    working.value = false
  }
}

async function backup(confirm: boolean) {
  working.value = true
  try {
    const res = await runBackup(confirm)
    confirmingBackup.value = false
    if (res.dry_run) {
      toast.success('试运行完成，未写入备份文件')
    } else {
      toast.success(`备份完成：${res.result.path}`)
    }
  } catch (err) {
    toast.error((err as Error).message)
  } finally {
    working.value = false
  }
}
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <PageHeader title="数据维护" description="巡检与清理：看看有没有孤儿数据，需要时手动处理">
      <template #actions>
        <button type="button" class="ml-btn" :disabled="loading || working" @click="load">
          <RefreshCw :size="14" :class="loading ? 'animate-spin' : ''" />
          刷新
        </button>
      </template>
    </PageHeader>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div class="mx-auto w-full max-w-[960px] px-8 py-7 pb-16">
        <div v-if="loading" class="space-y-3">
          <div v-for="i in 3" :key="i" class="ml-skeleton h-32" />
        </div>

        <template v-else>
          <!-- 孤儿行巡检 -->
          <section class="ml-card p-5">
            <div class="flex items-start justify-between gap-3">
              <div class="flex items-start gap-2.5">
                <span
                  class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl"
                  :class="orphans?.clean ? 'bg-hover text-dim' : 'bg-red-500/10 text-red-500'"
                >
                  <ShieldCheck :size="16" />
                </span>
                <div>
                  <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">
                    孤儿行巡检
                  </h2>
                  <p class="mt-0.5 text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
                    指向已不存在对象的数据行。它们不会报错，只是安静地占着空间、让统计失真。
                  </p>
                </div>
              </div>
              <span v-if="orphans?.clean" class="ml-chip ml-chip-accent shrink-0">
                <CheckCircle2 :size="12" />
                干净
              </span>
              <span v-else class="ml-chip shrink-0 !bg-red-500/10 !text-red-500">
                {{ orphans?.total }} 行
              </span>
            </div>

            <div v-if="orphans && !orphans.clean" class="mt-4 space-y-2">
              <div
                v-for="item in orphans.items"
                :key="`${item.table}-${item.desc}`"
                class="rounded-xl border border-line px-3 py-2.5"
              >
                <div class="flex items-center justify-between gap-3">
                  <span class="truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">
                    {{ item.desc }}
                  </span>
                  <span class="ml-chip shrink-0">{{ item.table }} · {{ item.count }}</span>
                </div>
                <code
                  class="mt-1.5 block overflow-x-auto rounded-lg bg-hover px-2 py-1.5 text-[10.5px] leading-relaxed text-dim2"
                >{{ item.query }}</code>
              </div>
            </div>

            <p v-else class="mt-4 rounded-xl border border-dashed border-line px-3 py-4 text-center text-[12px] text-dim2">
              没有发现孤儿数据。
            </p>

            <div class="mt-4 flex flex-wrap items-center gap-2">
              <button
                type="button"
                class="ml-btn"
                :disabled="working"
                title="先试运行，看看会删掉什么"
                @click="previewCleanup"
              >
                <Loader2 v-if="working" :size="13" class="animate-spin" />
                <Stethoscope v-else :size="13" />
                试运行清理
              </button>
              <button
                v-if="orphans?.total"
                type="button"
                class="ml-btn ml-btn-danger"
                :disabled="working"
                @click="confirmingCleanup = true"
              >
                <Trash2 :size="13" />
                清理孤儿数据
              </button>
              <p class="text-[11px] leading-relaxed text-dim2">
                清理不可逆。先试运行看清楚要删什么，再确认执行。
              </p>
            </div>

            <div
              v-if="cleanupReport"
              class="mt-3 rounded-xl bg-hover px-3 py-2.5 text-[11.5px] leading-relaxed text-dim"
            >
              <div class="font-medium text-ink">
                {{ cleanupReport.dry_run ? '试运行结果' : '清理结果' }}：{{ cleanupReport.total }} 行
              </div>
              <ul v-if="cleanupReport.items.length" class="mt-1 space-y-0.5">
                <li v-for="item in cleanupReport.items" :key="item.table">
                  · {{ item.table }} —— {{ item.desc }}：{{ item.count }}
                </li>
              </ul>
            </div>
          </section>

          <!-- 定时清洁任务 -->
          <section class="ml-card mt-4 p-5">
            <div class="flex items-start gap-2.5">
              <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-hover text-dim">
                <RefreshCw :size="16" />
              </span>
              <div>
                <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">
                  定时清洁任务
                </h2>
                <p class="mt-0.5 text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
                  后台每 6 小时自动执行一次，回收站保留
                  <span class="font-medium text-ink">{{ stats?.retention_days ?? 30 }}</span> 天。
                </p>
              </div>
            </div>

            <div class="mt-4 divide-y divide-[var(--ml-border)] overflow-hidden rounded-xl border border-line">
              <div
                v-for="row in janitorRows"
                :key="row.label"
                class="flex items-center justify-between gap-3 px-3 py-2.5"
              >
                <div class="min-w-0">
                  <div class="truncate text-[length:calc(12.5px*var(--ml-font-scale))] font-medium text-ink">
                    {{ row.label }}
                  </div>
                  <div class="truncate text-[11px] text-dim2">{{ row.hint }}</div>
                </div>
                <div class="flex shrink-0 items-center gap-2">
                  <span v-if="row.retention" class="ml-chip">{{ row.retention }}</span>
                  <span class="ml-chip" :class="row.value > 0 ? '!bg-amber-500/15 !text-amber-600' : ''">
                    {{ row.value }}
                  </span>
                </div>
              </div>
            </div>

            <p class="mt-3 text-[11px] leading-relaxed text-dim2">
              <template v-if="janitorTotal > 0">
                后台任务会自动处理这些数据，无需手动干预。
              </template>
              <template v-else>
                当前没有待处理的数据。
              </template>
            </p>
          </section>

          <!-- 备份 -->
          <section class="ml-card mt-4 p-5">
            <div class="flex items-start gap-2.5">
              <span class="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-hover text-dim">
                <DatabaseBackup :size="16" />
              </span>
              <div>
                <h2 class="text-[length:calc(13px*var(--ml-font-scale))] font-semibold text-ink">
                  手动备份
                </h2>
                <p class="mt-0.5 text-[length:calc(11.5px*var(--ml-font-scale))] text-dim2">
                  把整个数据库复制一份到备份目录。后台也会每天自动备份一次。
                </p>
              </div>
            </div>

            <div class="mt-4 flex flex-wrap items-center gap-2">
              <button type="button" class="ml-btn" :disabled="working" @click="backup(false)">
                <Loader2 v-if="working" :size="13" class="animate-spin" />
                <Stethoscope v-else :size="13" />
                试运行
              </button>
              <button type="button" class="ml-btn ml-btn-primary" :disabled="working" @click="confirmingBackup = true">
                <DatabaseBackup :size="13" />
                立即备份
              </button>
            </div>
          </section>
        </template>
      </div>
    </div>

    <!-- 确认清理：不可逆操作 -->
    <ModalDialog
      :model-value="confirmingCleanup"
      title="清理孤儿数据"
      :width="420"
      @update:model-value="confirmingCleanup = false"
    >
      <div class="flex items-start gap-2.5">
        <span class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-red-500/10 text-red-500">
          <AlertTriangle :size="16" />
        </span>
        <div class="min-w-0">
          <p class="text-[12.5px] leading-relaxed text-dim">
            将删除
            <span class="font-medium text-ink">{{ orphans?.total ?? 0 }} 行</span>
            指向已不存在对象的数据。
            <span class="font-medium text-ink">此操作不可撤销</span>。
          </p>
          <p class="mt-1 text-[11.5px] leading-relaxed text-dim2">
            建议先点「试运行清理」看清楚具体会删掉哪些行。在用的数据不会受影响。
          </p>
        </div>
      </div>
      <footer class="mt-5 flex justify-end gap-2">
        <button type="button" class="ml-btn" @click="confirmingCleanup = false">取消</button>
        <button type="button" class="ml-btn ml-btn-danger" :disabled="working" @click="confirmCleanup">
          <Loader2 v-if="working" :size="13" class="animate-spin" />
          <Trash2 v-else :size="13" />
          确认清理
        </button>
      </footer>
    </ModalDialog>

    <!-- 确认备份 -->
    <ModalDialog
      :model-value="confirmingBackup"
      title="立即备份"
      :width="420"
      @update:model-value="confirmingBackup = false"
    >
      <p class="text-[12.5px] leading-relaxed text-dim">
        将把整个数据库复制一份到备份目录，并按保留份数清理旧备份。
      </p>
      <footer class="mt-5 flex justify-end gap-2">
        <button type="button" class="ml-btn" @click="confirmingBackup = false">取消</button>
        <button type="button" class="ml-btn ml-btn-primary" :disabled="working" @click="backup(true)">
          <Loader2 v-if="working" :size="13" class="animate-spin" />
          <DatabaseBackup v-else :size="13" />
          开始备份
        </button>
      </footer>
    </ModalDialog>
  </div>
</template>
