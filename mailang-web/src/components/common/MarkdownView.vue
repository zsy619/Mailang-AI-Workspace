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

function render() {
  if (!el.value) return
  el.value.innerHTML = renderMarkdown(props.content || '')
  void nextTick(() => {
    if (el.value) void highlightCodeBlocks(el.value, document.documentElement.classList.contains('dark'))
  })
}

function scheduleRender() {
  if (frame) return
  frame = window.requestAnimationFrame(() => {
    frame = 0
    render()
  })
}

watch(() => props.content, scheduleRender, { immediate: true })

// 主题切换不会重渲染 Markdown，代码块的内联颜色因此不会变。
// 监听暗色状态，强制重新高亮一次。
watch(
  () => app.dark,
  () => {
    if (el.value) void highlightCodeBlocks(el.value, app.dark, true)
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
