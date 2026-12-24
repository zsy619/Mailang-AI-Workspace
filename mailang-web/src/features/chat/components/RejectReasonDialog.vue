<script setup lang="ts">
import { ref, watch } from 'vue'
import { Loader2, X } from 'lucide-vue-next'

import ModalDialog from '@/components/ui/ModalDialog.vue'
import { useToast } from '@/lib/toast'

const props = defineProps<{
  modelValue: boolean
  /** 被驳回内容的简短说明，用于让人确认点对了东西 */
  subject?: string
}>()

const emit = defineEmits<{ 'update:modelValue': [value: boolean]; confirm: [note: string] }>()

const toast = useToast()
const note = ref('')
const LIMIT = 500

watch(
  () => props.modelValue,
  (open) => {
    if (open) note.value = ''
  },
)

function submit() {
  const value = note.value.trim()
  if (value.length > LIMIT) {
    toast.error(`原因过长（最多 ${LIMIT} 字）`)
    return
  }
  emit('confirm', value)
  emit('update:modelValue', false)
}
</script>

<template>
  <ModalDialog
    :model-value="modelValue"
    title="驳回这份回答"
    :description="subject ? `即将驳回：${subject}` : '说明哪里不能用，便于之后回溯'"
    :width="480"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <div>
      <label class="ml-label">驳回原因</label>
      <textarea
        v-model="note"
        class="ml-textarea min-h-[96px]"
        :maxlength="LIMIT"
        placeholder="例如：数据来源缺失 / 结论超出材料范围 / 语气与品牌不符"
      />
      <div class="mt-1 flex items-center justify-between">
        <p class="ml-hint">可留空，但写明原因对以后回看更有用。</p>
        <span class="text-[10.5px] tabular-nums text-dim2">{{ note.length }}/{{ LIMIT }}</span>
      </div>
    </div>

    <template #footer>
      <button type="button" class="ml-btn" @click="emit('update:modelValue', false)">取消</button>
      <button type="button" class="ml-btn ml-btn-danger" @click="submit">
        <Loader2 v-if="false" :size="13" class="animate-spin" />
        <X v-else :size="13" />
        确认驳回
      </button>
    </template>
  </ModalDialog>
</template>
