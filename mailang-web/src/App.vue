<script setup lang="ts">
import { onMounted } from 'vue'

import ToastHost from '@/components/ui/ToastHost.vue'
import { useAppStore } from '@/stores/app'
import { useSessionStore } from '@/stores/session'

const app = useAppStore()
const session = useSessionStore()

onMounted(() => {
  app.initTheme()
  void session.load()
})
</script>

<template>
  <RouterView />
  <ToastHost />
</template>
