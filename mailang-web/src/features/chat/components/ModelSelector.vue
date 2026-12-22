<script setup lang="ts">
import { computed } from 'vue'
import { Cpu } from 'lucide-vue-next'

import type { ModelConfig } from '@/lib/types'

const props = defineProps<{
  configs: ModelConfig[]
  modelValue: string
  disabled?: boolean
}>()

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const current = computed(() => props.configs.find((c) => c.id === props.modelValue))
</script>

<template>
  <label
    class="ml-btn ml-btn-sm gap-1.5 border-line bg-surface text-[12px] text-dim"
    :class="disabled ? 'pointer-events-none opacity-50' : ''"
    :title="current ? `当前模型：${current.display_name}` : '选择模型'"
  >
    <Cpu :size="13" />
    <select
      class="max-w-[150px] cursor-pointer appearance-none bg-transparent text-[12px] font-medium text-ink outline-none"
      :value="modelValue"
      :disabled="disabled"
      @change="emit('update:modelValue', ($event.target as HTMLSelectElement).value)"
    >
      <option v-for="cfg in configs" :key="cfg.id" :value="cfg.id">
        {{ cfg.display_name }}{{ cfg.is_default ? '（默认）' : '' }}
      </option>
    </select>
  </label>
</template>
