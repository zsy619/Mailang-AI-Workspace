import { defineStore } from 'pinia'
import { computed, ref } from 'vue'

import { http } from '@/lib/http'
import type { SessionData, User, Workspace } from '@/lib/types'

export const useSessionStore = defineStore('session', () => {
  const user = ref<User | null>(null)
  const workspace = ref<Workspace | null>(null)
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref<string | null>(null)

  const displayName = computed(() => user.value?.nickname || user.value?.username || '麦浪用户')
  const workspaceId = computed(() => workspace.value?.id ?? '')

  async function load(force = false) {
    if (loading.value) return
    if (loaded.value && !force) return
    loading.value = true
    error.value = null
    try {
      const data = await http.get<SessionData>('/session')
      user.value = data.user
      workspace.value = data.workspace
      loaded.value = true
    } catch (err) {
      error.value = (err as Error).message
    } finally {
      loading.value = false
    }
  }

  async function refresh() {
    if (!user.value) return
    try {
      user.value = await http.get<User>('/me')
    } catch {
      /* keep the cached value */
    }
  }

  async function updateProfile(patch: { nickname?: string; avatar?: string; locale?: string }) {
    user.value = await http.patch<User>('/me', patch)
  }

  return { user, workspace, loading, loaded, error, displayName, workspaceId, load, refresh, updateProfile }
})
