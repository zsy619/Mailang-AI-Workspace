<script setup lang="ts">
import { CheckCircle2, Info, X, XCircle } from 'lucide-vue-next'

import { useToast } from '@/lib/toast'

const toast = useToast()
</script>

<template>
  <Teleport to="body">
    <div class="pointer-events-none fixed bottom-6 right-6 z-[100] flex w-[min(360px,calc(100vw-3rem))] flex-col gap-2">
      <TransitionGroup name="toast">
        <div
          v-for="item in toast.items"
          :key="item.id"
          class="pointer-events-auto flex items-start gap-2.5 rounded-xl border border-line bg-surface px-3.5 py-3 text-[length:calc(13px*var(--ml-font-scale))] shadow-[var(--ml-shadow-lift)]"
        >
          <CheckCircle2 v-if="item.tone === 'success'" :size="16" class="mt-0.5 shrink-0 text-emerald-500" />
          <XCircle v-else-if="item.tone === 'error'" :size="16" class="mt-0.5 shrink-0 text-red-500" />
          <Info v-else :size="16" class="mt-0.5 shrink-0 text-accent" />
          <span class="flex-1 leading-[var(--ml-lh-relaxed)] text-ink">{{ item.message }}</span>
          <button
            class="shrink-0 rounded p-0.5 text-dim2 transition hover:bg-hover hover:text-ink"
            type="button"
            @click="toast.dismiss(item.id)"
          >
            <X :size="13" />
          </button>
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>

<style scoped>
.toast-enter-active,
.toast-leave-active {
  transition: all 200ms cubic-bezier(0.2, 0.8, 0.2, 1);
}
.toast-enter-from,
.toast-leave-to {
  opacity: 0;
  transform: translateY(8px) scale(0.98);
}
</style>
