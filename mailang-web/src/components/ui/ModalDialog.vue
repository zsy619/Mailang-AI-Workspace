<script setup lang="ts">
import { onBeforeUnmount, onMounted, watch } from 'vue'
import { X } from 'lucide-vue-next'

const props = withDefaults(
  defineProps<{
    modelValue: boolean
    title?: string
    description?: string
    width?: number
    closable?: boolean
  }>(),
  { width: 560, closable: true },
)

const emit = defineEmits<{ 'update:modelValue': [value: boolean] }>()

function close() {
  if (props.closable) emit('update:modelValue', false)
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') close()
}

watch(
  () => props.modelValue,
  (open) => {
    document.body.style.overflow = open ? 'hidden' : ''
    if (open) window.addEventListener('keydown', onKeydown)
    else window.removeEventListener('keydown', onKeydown)
  },
)

onMounted(() => {
  if (props.modelValue) window.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  document.body.style.overflow = ''
})
</script>

<template>
  <Teleport to="body">
    <Transition name="dialog">
      <div v-if="modelValue" class="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto p-4 sm:items-center">
        <div class="fixed inset-0 bg-black/30 backdrop-blur-[2px]" @click="close" />
        <div
          class="relative z-10 my-auto w-full rounded-2xl border border-line bg-surface shadow-[var(--ml-shadow-lift)]"
          :style="{ maxWidth: `${width}px` }"
          role="dialog"
          aria-modal="true"
        >
          <header v-if="title || $slots.header" class="flex items-start justify-between gap-3 px-5 pt-5">
            <div>
              <slot name="header">
                <h2 class="text-[length:calc(16px*var(--ml-font-scale))] font-semibold text-ink">{{ title }}</h2>
                <p v-if="description" class="mt-1 text-[length:calc(12.5px*var(--ml-font-scale))] leading-[var(--ml-lh-relaxed)] text-dim">{{ description }}</p>
              </slot>
            </div>
            <button
              v-if="closable"
              type="button"
              class="rounded-lg p-1.5 text-dim2 transition hover:bg-hover hover:text-ink"
              @click="close"
            >
              <X :size="16" />
            </button>
          </header>
          <div class="px-5 py-4">
            <slot />
          </div>
          <footer v-if="$slots.footer" class="flex items-center justify-end gap-2 border-t border-line px-5 py-3.5">
            <slot name="footer" />
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.dialog-enter-active,
.dialog-leave-active {
  transition: opacity 180ms ease;
}
.dialog-enter-active > div:last-child,
.dialog-leave-active > div:last-child {
  transition: transform 200ms cubic-bezier(0.2, 0.8, 0.2, 1);
}
.dialog-enter-from,
.dialog-leave-to {
  opacity: 0;
}
.dialog-enter-from > div:last-child,
.dialog-leave-to > div:last-child {
  transform: translateY(8px) scale(0.985);
}
</style>
