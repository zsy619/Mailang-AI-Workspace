<script setup lang="ts">
import { computed } from 'vue'
import { Cpu } from 'lucide-vue-next'

import type { ModelConfig } from '@/lib/types'

const props = defineProps<{
  configs: ModelConfig[]
  modelValue: string
  disabled?: boolean
  label?: string
}>()

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const current = computed(() => props.configs.find((c) => c.id === props.modelValue))
</script>

<template>
  <label
    class="ml-btn ml-btn-sm gap-1.5 border-line bg-surface text-[length:calc(12px*var(--ml-font-scale))] text-dim"
    :class="disabled ? 'pointer-events-none opacity-50' : ''"
    :title="current ? `当前${label || '模型'}：${current.display_name}` : `选择${label || '模型'}`"
  >
    <Cpu :size="13" />
    <span v-if="label" class="hidden text-dim2 sm:inline">{{ label }}</span>
    <select
      class="max-w-[150px] cursor-pointer appearance-none bg-transparent text-[length:calc(12px*var(--ml-font-scale))] font-medium text-ink outline-none"
      :value="modelValue"
      :disabled="disabled"
      @change="emit('update:modelValue', ($event.target as HTMLSelectElement).value)"
    >
      <option v-if="!configs.length" value="">未配置</option>
      <option v-for="cfg in configs" :key="cfg.id" :value="cfg.id">
        {{ cfg.display_name }}{{ cfg.is_default ? '（默认）' : '' }}
      </option>
    </select>
  </label>
</template>
