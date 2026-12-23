<script setup lang="ts">
withDefaults(
  defineProps<{
    title?: string
    description?: string
  }>(),
  {},
)
</script>

<template>
  <div class="flex flex-col items-center justify-center px-6 py-16 text-center">
    <div class="mb-4 flex h-12 w-12 items-center justify-center rounded-2xl bg-hover text-dim">
      <slot name="icon" />
    </div>
    <h3 v-if="title" class="text-[length:calc(15px*var(--ml-font-scale))] font-semibold text-ink">{{ title }}</h3>
    <p v-if="description" class="mt-1.5 max-w-[380px] text-[length:calc(13px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">{{ description }}</p>
    <div v-if="$slots.action" class="mt-5">
      <slot name="action" />
    </div>
  </div>
</template>
