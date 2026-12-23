<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { ArrowUp, Square } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    streaming?: boolean
    disabled?: boolean
    placeholder?: string
    modelName?: string
  }>(),
  { placeholder: '输入消息，Enter 发送，Shift + Enter 换行' },
)

const emit = defineEmits<{ send: [content: string]; stop: [] }>()

const content = ref('')
const textarea = ref<HTMLTextAreaElement | null>(null)

const canSend = computed(() => content.value.trim().length > 0 && !props.streaming && !props.disabled)

function resize() {
  const el = textarea.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${Math.min(el.scrollHeight, 200)}px`
}

function submit() {
  if (!canSend.value) return
  emit('send', content.value.trim())
  content.value = ''
  void nextTick(resize)
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
    event.preventDefault()
    submit()
  }
}

watch(content, () => void nextTick(resize))

defineExpose({
  focus: () => textarea.value?.focus(),
  setContent: (value: string) => {
    content.value = value
    void nextTick(resize)
  },
})
</script>

<template>
  <div class="mx-auto w-full max-w-[760px]">
    <div
      class="rounded-2xl border border-line bg-surface p-2 shadow-[var(--ml-shadow)] transition focus-within:border-accent/60 focus-within:shadow-[0_0_0_3px_var(--ml-accent-soft)]"
    >
      <textarea
        ref="textarea"
        v-model="content"
        rows="1"
        class="max-h-[200px] w-full resize-none border-none bg-transparent px-2.5 py-2 text-[length:var(--ml-fs-chat)] leading-[var(--ml-lh-relaxed)] text-ink outline-none placeholder:text-dim2"
        :placeholder="placeholder"
        :disabled="disabled"
        @keydown="onKeydown"
      />
      <div class="flex items-center justify-between gap-2 px-1 pt-1">
        <div class="flex min-w-0 items-center gap-2">
          <span v-if="modelName" class="ml-chip-accent ml-chip max-w-[200px] truncate">{{ modelName }}</span>
          <span class="text-[length:var(--ml-fs-chat-meta)] text-dim2">Shift + Enter 换行</span>
        </div>
        <button
          v-if="!streaming"
          type="button"
          class="flex h-8 w-8 items-center justify-center rounded-lg border border-line text-ink transition enabled:hover:bg-hover disabled:opacity-35"
          :disabled="!canSend"
          title="发送"
          @click="submit"
        >
          <ArrowUp :size="16" />
        </button>
        <button
          v-else
          type="button"
          class="flex h-8 items-center gap-1.5 rounded-lg border border-line px-2.5 text-[length:calc(12px*var(--ml-font-scale))] text-ink transition hover:bg-hover"
          title="停止生成"
          @click="emit('stop')"
        >
          <Square :size="11" class="fill-current" />
          停止
        </button>
      </div>
    </div>
    <p class="mt-2 text-center text-[length:var(--ml-fs-chat-meta)] text-dim2">AI 生成内容可能存在错误，请自行核实关键信息</p>
  </div>
</template>
