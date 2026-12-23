<script setup lang="ts">
import { computed } from 'vue'

import { avatarTint, initials, isImageAvatar } from '@/lib/utils'

const props = withDefaults(
  defineProps<{
    avatar?: string | null
    name?: string | null
    size?: number
    rounded?: 'full' | 'xl' | 'lg'
    ring?: boolean
  }>(),
  { size: 28, rounded: 'xl', ring: false },
)

const isImage = computed(() => isImageAvatar(props.avatar))
const label = computed(() => {
  const raw = props.avatar?.trim()
  if (raw && !isImage.value) return [...raw].slice(0, 2).join('')
  return initials(props.name)
})
const radius = computed(() => (props.rounded === 'full' ? '9999px' : props.rounded === 'lg' ? '12px' : '9px'))
const style = computed(() => ({
  width: `${props.size}px`,
  height: `${props.size}px`,
  borderRadius: radius.value,
  background: isImage.value ? 'transparent' : avatarTint(props.name ?? props.avatar),
  fontSize: `calc(${Math.max(10, Math.round(props.size * 0.4))}px * var(--ml-font-scale))`,
  boxShadow: props.ring ? '0 0 0 2px var(--ml-surface)' : undefined,
}))
</script>

<template>
  <span class="ml-avatar" :style="style" :title="name ?? undefined">
    <img v-if="isImage" :src="avatar ?? ''" :alt="name ?? 'avatar'" />
    <template v-else>{{ label }}</template>
  </span>
</template>

<style scoped>
.ml-avatar {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  color: #4a4a55;
  font-weight: 600;
  line-height: 1;
  overflow: hidden;
  user-select: none;
}
.dark .ml-avatar {
  color: #d6d6dd;
}
.ml-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
</style>
