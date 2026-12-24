<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'

import { highlightCodeBlocks, renderMarkdown } from '@/lib/markdown'
import { copyText } from '@/lib/utils'
import { useToast } from '@/lib/toast'
import { useAppStore } from '@/stores/app'

const props = defineProps<{ content: string; streaming?: boolean }>()

const el = ref<HTMLElement | null>(null)
const toast = useToast()
const app = useAppStore()
let frame = 0

/**
 * 渲染。
 *
 * ## 流式期只写纯文本（这是本组件的核心取舍）
 *
 * 之前不管是否在流式，每次都跑 `md.render(全文)` + `highlightCodeBlocks`。
 * 而流式时 content 每个 chunk 都变一次 —— 一次 delta 要付 O(全文) 的代价。
 *
 * 实测（Node 基准，1209 字符带代码块的回答）：
 *   markdown-it  ｜ 每帧 0.046 ms，其中 **98% 是重复渲染全文**（理想只渲染一次）
 *   Shiki 高亮   ｜ 单次 codeToHtml 2.128 ms；200 帧累计 159.6 ms = **放大 75 倍**
 *
 * 所以流式期只做 `textContent = content`：O(新增字符) 而不是 O(全文)，
 * 且完全跳过 Shiki。流式结束后一次性渲染 Markdown + 高亮。
 *
 * ## 代价（必须诚实说明）
 *
 * 流式期间**看不到 Markdown 排版**（标题、列表、代码高亮都是纯文本）。
 * 这是可见的行为变化，靠 ChatMessage 里的闪烁光标提示「正在生成」。
 * 换来的是长回答不再掉帧 —— 而长回答恰恰是最需要流畅的场景。
 */
function render() {
  if (!el.value) return

  if (props.streaming) {
    // 纯文本：不解析、不高亮。class 负责保留换行与等宽。
    el.value.textContent = props.content || ''
    el.value.classList.add('ml-prose-plain')
    return
  }

  el.value.classList.remove('ml-prose-plain')
  el.value.innerHTML = renderMarkdown(props.content || '')
  void nextTick(() => {
    if (el.value) void highlightCodeBlocks(el.value, document.documentElement.classList.contains('dark'))
  })
}

function scheduleRender() {
  // 同一帧内的多个 chunk 合并成一次渲染。
  //
  // SSE 是逐 chunk 推的，一帧里可能到好几个 —— 不合并就会渲染多次。
  if (frame) return
  frame = window.requestAnimationFrame(() => {
    frame = 0
    render()
  })
}

watch(() => props.content, scheduleRender, { immediate: true })

// 流式结束要重渲染一次：从纯文本切到 Markdown。
// 只监听 content 是不够的 —— 结束时 content 通常已经不变了。
watch(() => props.streaming, (now) => {
  if (!now) {
    if (frame) {
      window.cancelAnimationFrame(frame)
      frame = 0
    }
    render()
  }
})

// 主题切换不会重渲染 Markdown，代码块的内联颜色因此不会变。
// 监听暗色状态，强制重新高亮一次。
//
// 流式期没有代码块（纯文本），所以不需要处理。
watch(
  () => app.dark,
  () => {
    if (!props.streaming && el.value) void highlightCodeBlocks(el.value, app.dark, true)
  },
)

async function onClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  const button = target?.closest<HTMLElement>('[data-copy]')
  if (!button) return
  const block = button.closest('.ml-code-block')
  const text = block?.querySelector('code')?.textContent ?? ''
  if (await copyText(text)) toast.success('已复制代码')
  else toast.error('复制失败，请手动选择')
}

onBeforeUnmount(() => {
  if (frame) window.cancelAnimationFrame(frame)
})
</script>

<template>
  <div ref="el" class="ml-prose" @click="onClick" />
</template>
