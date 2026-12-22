<script setup lang="ts">
import { computed } from 'vue'

import type { TurnItem } from '@/lib/types'

const props = defineProps<{
  turns: TurnItem[]
  activeId: string | null
}>()

const emit = defineEmits<{ jump: [id: string] }>()

const total = computed(() => props.turns.length)
</script>

<template>
  <nav
    v-if="total > 2"
    class="pointer-events-none absolute right-1 top-1/2 z-20 -translate-y-1/2 select-none"
    aria-label="对话步骤导航"
  >
    <div class="relative flex flex-col items-end gap-1.5 py-2 pr-1.5">
      <!-- 竖线 -->
      <span class="absolute right-[9px] top-2 bottom-2 w-px bg-line" aria-hidden="true" />

      <div v-for="turn in turns" :key="turn.id" class="group pointer-events-auto relative flex items-center">
        <!-- hover 气泡 -->
        <span
          class="pointer-events-none absolute right-8 max-w-[240px] origin-right scale-95 truncate rounded-lg border border-line bg-surface px-2.5 py-1.5 text-[length:var(--ml-fs-chat-meta)] text-ink opacity-0 shadow-[var(--ml-shadow-lift)] transition duration-150 group-hover:scale-100 group-hover:opacity-100"
        >
          <span class="mr-1.5 text-dim2">{{ turn.index }}</span>{{ turn.label }}
        </span>

        <button
          type="button"
          class="relative flex h-4 items-center justify-end"
          :aria-label="`跳到第 ${turn.index} 个提问`"
          :aria-current="activeId === turn.id ? 'true' : undefined"
          @click="emit('jump', turn.id)"
        >
          <span
            class="h-[2px] rounded-full transition-all duration-200"
            :class="
              activeId === turn.id
                ? 'w-6 bg-ink'
                : 'w-3.5 bg-[var(--ml-text-tertiary)] opacity-60 group-hover:w-5 group-hover:bg-ink group-hover:opacity-100'
            "
          />
        </button>
      </div>
    </div>
  </nav>
</template>
