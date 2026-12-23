<script setup lang="ts">
withDefaults(
  defineProps<{
    title: string
    description?: string
  }>(),
  {},
)
</script>

<template>
  <header class="flex min-h-16 shrink-0 items-center gap-4 border-b border-line bg-bg px-8 py-2">
    <div class="min-w-0 flex-1">
      <h1 class="truncate text-[length:calc(15px*var(--ml-font-scale))] font-semibold leading-[var(--ml-lh-title)] text-ink">{{ title }}</h1>
      <p v-if="description" class="truncate text-[length:calc(12px*var(--ml-font-scale))] leading-[var(--ml-lh-sidebar)] text-dim">{{ description }}</p>
    </div>
    <div class="flex shrink-0 items-center gap-2">
      <slot name="actions" />
    </div>
  </header>
</template>
