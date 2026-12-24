<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'

import { fetchAttachmentBlob } from '../attachment-api'

/**
 * 消息里的图片。
 *
 * ## 为什么不能直接 `<img :src="'/api/v1/attachments/' + id">`
 *
 * 附件接口要鉴权（Bearer token 在请求头里），
 * 而 `<img src>` 由浏览器自己发请求、**带不了自定义头** → 一律 401。
 *
 * 所以这里用带 token 的 fetch 取回 Blob，再 createObjectURL。
 *
 * ## 为什么必须 revokeObjectURL
 *
 * blob URL 会把整个 Blob 钉在内存里，直到页面卸载。
 * 聊天里滚过几十张图就会吃掉几十 MB。所以卸载时统一 revoke。
 */
const props = defineProps<{
  /** 附件 id 列表（part_type=image 的 content）。 */
  ids: string[]
  /** 图片高度（px）。用户气泡与助手气泡用不同尺寸。 */
  height?: number
  /** 最大宽度（px）。 */
  maxWidth?: number
}>()

/** id → blob URL。加载完成前该 id 不在表里。 */
const urls = ref<Record<string, string>>({})
/** id → 是否加载失败（显示占位而不是一直空着）。 */
const failed = ref<Record<string, boolean>>({})

let disposed = false

async function load(ids: string[]) {
  for (const id of ids) {
    if (!id) continue
    if (urls.value[id] || failed.value[id]) continue
    try {
      const blob = await fetchAttachmentBlob(id)
      if (disposed) return
      // 卸载后再建 URL 会泄漏：先检查。
      urls.value = { ...urls.value, [id]: URL.createObjectURL(blob) }
    } catch {
      if (disposed) return
      failed.value = { ...failed.value, [id]: true }
    }
  }
}

function revokeAll() {
  for (const url of Object.values(urls.value)) {
    URL.revokeObjectURL(url)
  }
  urls.value = {}
}

watch(
  () => props.ids,
  (ids) => {
    // id 变了先把旧的放掉，避免残留。
    revokeAll()
    void load(ids ?? [])
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  disposed = true
  revokeAll()
})

/**
 * 当前放大的图片（null = 未放大）。
 *
 * 为什么用应用内灯箱而不是 `window.open`：
 *  - `window.open` 会被浏览器弹窗拦截器挡掉，用户点了没反应
 *  - 新标签页会丢掉对话上下文，看完还得关掉切回来
 *  - 不需要把 blob URL 暴露给新标签（blob URL 是同源的，跨标签可用但没意义）
 */
const preview = ref<string | null>(null)

function closePreview() {
  preview.value = null
}

/** Esc 关闭放大。 */
function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') closePreview()
}

watch(preview, (open) => {
  if (typeof document === 'undefined') return
  if (open) document.addEventListener('keydown', onKeydown)
  else document.removeEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  if (typeof document !== 'undefined') document.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div v-if="ids.length" class="mb-2 flex flex-wrap gap-2">
    <template v-for="id in ids" :key="id">
      <!-- 加载失败：显示明确占位，而不是空白 -->
      <div
        v-if="failed[id]"
        class="flex items-center justify-center rounded-lg border border-dashed border-line px-3 text-[11px] text-dim2"
        :style="{ height: `${height ?? 128}px`, minWidth: '96px' }"
      >
        图片不可用
      </div>
      <!-- 加载中：骨架 -->
      <div
        v-else-if="!urls[id]"
        class="ml-skeleton rounded-lg"
        :style="{
          height: `${height ?? 128}px`,
          width: `${Math.round((height ?? 128) * 1.2)}px`,
        }"
      />
      <button
        v-else
        type="button"
        class="block overflow-hidden rounded-lg border border-line transition hover:opacity-90"
        title="查看原图"
        @click="preview = urls[id]"
      >
        <img
          :src="urls[id]"
          alt="图片附件"
          class="w-auto object-cover"
          :style="{ height: `${height ?? 128}px`, maxWidth: `${maxWidth ?? 240}px` }"
        />
      </button>
    </template>

    <!-- 放大预览：点背景或按 Esc 关闭 -->
    <Teleport to="body">
      <div
        v-if="preview"
        class="fixed inset-0 z-[70] flex items-center justify-center bg-black/75 p-6"
        role="dialog"
        aria-modal="true"
        aria-label="图片预览"
        @click="closePreview"
      >
        <img
          :src="preview"
          alt="图片预览"
          class="max-h-[90vh] max-w-[92vw] rounded-lg object-contain shadow-[var(--ml-shadow-lift)]"
          @click.stop
        />
        <button
          type="button"
          class="absolute right-4 top-4 flex h-9 w-9 items-center justify-center rounded-full bg-white/15 text-white transition hover:bg-white/25"
          title="关闭（Esc）"
          @click.stop="closePreview"
        >
          ✕
        </button>
      </div>
    </Teleport>
  </div>
</template>
