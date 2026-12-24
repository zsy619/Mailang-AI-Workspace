<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { ArrowUp, ImagePlus, Loader2, Square, X } from 'lucide-vue-next'

import { useToast } from '@/lib/toast'
import { ACCEPTED_IMAGE_TYPES, MAX_ATTACHMENTS, MAX_IMAGE_BYTES, uploadImage } from '../attachment-api'
import type { Attachment } from '../attachment-api'

const props = withDefaults(
  defineProps<{
    streaming?: boolean
    disabled?: boolean
    placeholder?: string
    modelName?: string
    /** 当前模型是否支持读图。false 时禁用「添加图片」。 */
    visionEnabled?: boolean
  }>(),
  { placeholder: '输入消息，Enter 发送，Shift + Enter 换行', visionEnabled: true },
)

const emit = defineEmits<{ send: [content: string, attachmentIds: string[]]; stop: [] }>()

const toast = useToast()
const content = ref('')
const textarea = ref<HTMLTextAreaElement | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)
/**
 * 已上传的图片。
 *
 * previewUrl 是**本地 File 的 objectURL**，不是接口地址——
 * 缩略图用本地 blob 有两个好处：
 *  1. 不用再发一次请求（接口要 token，`<img src>` 带不了）
 *  2. 上传完成前就能看到预览
 *
 * 移除或发送时必须 revoke，否则每个缩略图会钉住一份内存。
 */
interface PendingAttachment extends Attachment {
  previewUrl: string
}

const attachments = ref<PendingAttachment[]>([])
const uploading = ref(0)

const accept = ACCEPTED_IMAGE_TYPES.join(',')

// 只有图片时也允许发送：用户可能就想让模型看图。
const canSend = computed(
  () =>
    (content.value.trim().length > 0 || attachments.value.length > 0) &&
    !props.streaming &&
    !props.disabled &&
    uploading.value === 0,
)

/** 选择文件 → 逐个上传。 */
async function onPickFiles(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  // 清空 input.value：否则同一个文件第二次选不会触发 change。
  input.value = ''
  if (files.length === 0) return

  const room = MAX_ATTACHMENTS - attachments.value.length
  if (room <= 0) {
    toast.error(`最多带 ${MAX_ATTACHMENTS} 张图片`)
    return
  }
  const batch = files.slice(0, room)
  if (files.length > room) {
    toast.error(`最多带 ${MAX_ATTACHMENTS} 张图片，已忽略多余 ${files.length - room} 张`)
  }

  for (const file of batch) {
    if (!ACCEPTED_IMAGE_TYPES.includes(file.type)) {
      toast.error(`${file.name}：只支持 PNG / JPEG / GIF / WebP`)
      continue
    }
    if (file.size > MAX_IMAGE_BYTES) {
      toast.error(`${file.name}：不能超过 ${MAX_IMAGE_BYTES >> 20} MB`)
      continue
    }
    uploading.value += 1
    // 先建预览 URL：上传还没回来就能看到图。
    const previewUrl = URL.createObjectURL(file)
    try {
      const uploaded = await uploadImage(file)
      attachments.value = [...attachments.value, { ...uploaded, previewUrl }]
    } catch (err) {
      // 上传失败就把预览也放掉，不让它泄漏。
      URL.revokeObjectURL(previewUrl)
      toast.error((err as Error).message)
    } finally {
      uploading.value -= 1
    }
  }
}

function removeAttachment(id: string) {
  const target = attachments.value.find((a) => a.id === id)
  if (target) URL.revokeObjectURL(target.previewUrl)
  attachments.value = attachments.value.filter((a) => a.id !== id)
}

/** 粘贴图片也能上传（截图后直接 Ctrl+V）。 */
async function onPaste(event: ClipboardEvent) {
  const items = Array.from(event.clipboardData?.items ?? [])
  const images = items.filter((i) => i.kind === 'file' && i.type.startsWith('image/'))
  if (images.length === 0) return
  event.preventDefault()
  const dt = new DataTransfer()
  for (const item of images) {
    const file = item.getAsFile()
    if (file) dt.items.add(file)
  }
  const fake = document.createElement('input')
  fake.files = dt.files
  await onPickFiles({ target: fake } as unknown as Event)
}

function resize() {
  const el = textarea.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${Math.min(el.scrollHeight, 200)}px`
}

function submit() {
  if (!canSend.value) return
  const ids = attachments.value.map((a) => a.id)
  emit('send', content.value.trim(), ids)
  content.value = ''
  for (const a of attachments.value) URL.revokeObjectURL(a.previewUrl)
  attachments.value = []
  void nextTick(resize)
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
    event.preventDefault()
    submit()
  }
}

watch(content, () => void nextTick(resize))

onBeforeUnmount(() => {
  for (const a of attachments.value) URL.revokeObjectURL(a.previewUrl)
})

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
      <!-- 已选图片缩略图 -->
      <div v-if="attachments.length || uploading" class="flex flex-wrap gap-2 px-1.5 pt-1.5">
        <div
          v-for="item in attachments"
          :key="item.id"
          class="group relative h-16 w-16 overflow-hidden rounded-lg border border-line"
        >
          <img :src="item.previewUrl" :alt="item.filename" class="h-full w-full object-cover" />
          <!-- 服务端缩放过：给个提示，免得用户以为存的是原图 -->
          <span
            v-if="item.resized"
            class="absolute bottom-0 left-0 right-0 bg-black/60 px-1 py-0.5 text-center text-[9px] leading-tight text-white"
            :title="`已从 ${item.original_width}×${item.original_height} 压缩到 ${item.width}×${item.height}`"
          >
            已压缩
          </span>
          <button
            type="button"
            class="absolute right-1 top-1 flex h-5 w-5 items-center justify-center rounded-full bg-black/55 text-white opacity-0 transition group-hover:opacity-100 focus:opacity-100"
            :title="`移除 ${item.filename}`"
            @click="removeAttachment(item.id)"
          >
            <X :size="11" />
          </button>
        </div>
        <div
          v-if="uploading"
          class="flex h-16 w-16 items-center justify-center rounded-lg border border-dashed border-line text-dim2"
          title="上传中"
        >
          <Loader2 :size="16" class="animate-spin" />
        </div>
      </div>

      <textarea
        ref="textarea"
        v-model="content"
        rows="1"
        class="max-h-[200px] w-full resize-none border-none bg-transparent px-2.5 py-2 text-[length:var(--ml-fs-chat)] leading-[var(--ml-lh-relaxed)] text-ink outline-none placeholder:text-dim2"
        :placeholder="placeholder"
        :disabled="disabled"
        @keydown="onKeydown"
        @paste="onPaste"
      />
      <div class="flex items-center justify-between gap-2 px-1 pt-1">
        <div class="flex min-w-0 items-center gap-2">
          <!-- 选择图片 -->
          <input
            ref="fileInput"
            type="file"
            class="hidden"
            :accept="accept"
            multiple
            @change="onPickFiles"
          />
          <button
            type="button"
            class="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-dim transition enabled:hover:bg-hover enabled:hover:text-ink disabled:opacity-35"
            :disabled="disabled || streaming || attachments.length >= 4 || !visionEnabled"
            :title="
              !visionEnabled
                ? '当前模型不支持读图，请换一个支持视觉的模型'
                : attachments.length >= 4
                  ? '最多 4 张图片'
                  : '添加图片'
            "
            @click="fileInput?.click()"
          >
            <ImagePlus :size="16" />
          </button>
          <span v-if="modelName" class="ml-chip-accent ml-chip max-w-[200px] truncate">{{ modelName }}</span>
          <span class="hidden text-[length:var(--ml-fs-chat-meta)] text-dim2 sm:inline">Shift + Enter 换行 · 可粘贴截图</span>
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
