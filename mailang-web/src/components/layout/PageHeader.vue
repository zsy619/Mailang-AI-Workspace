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
  <header class="flex h-16 shrink-0 items-center gap-4 border-b border-line bg-bg px-8">
    <div class="min-w-0 flex-1">
      <h1 class="truncate text-[15px] font-semibold leading-6 text-ink">{{ title }}</h1>
      <p v-if="description" class="truncate text-[12px] leading-4 text-dim">{{ description }}</p>
    </div>
    <div class="flex shrink-0 items-center gap-2">
      <slot name="actions" />
    </div>
  </header>
</template>
