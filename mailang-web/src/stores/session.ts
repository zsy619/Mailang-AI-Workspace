import { defineStore } from 'pinia'
import { computed, ref } from 'vue'

import { getWorkspaceId, http, setWorkspaceId } from '@/lib/http'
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
    if (loading.value && !force) return
    if (loaded.value && !force) return
    loading.value = true
    error.value = null
    try {
      const data = await http.get<SessionData>('/session')
      user.value = data.user
      workspace.value = data.workspace
      if (data.workspace?.id) setWorkspaceId(data.workspace.id)
      loaded.value = true
    } catch (err) {
      if (getWorkspaceId()) {
        setWorkspaceId('')
        try {
          const data = await http.get<SessionData>('/session')
          user.value = data.user
          workspace.value = data.workspace
          if (data.workspace?.id) setWorkspaceId(data.workspace.id)
          loaded.value = true
          return
        } catch (retryErr) {
          error.value = (retryErr as Error).message
          return
        }
      }
      error.value = (err as Error).message
    } finally {
      loading.value = false
    }
  }

  async function switchWorkspace(id: string) {
    if (!id || id === workspace.value?.id) return
    setWorkspaceId(id)
    loaded.value = false
    await load(true)
  }

  async function refresh() {
    if (!user.value) return
    try {
      user.value = await http.get<User>('/me')
    } catch {
      /* keep the cached value */
    }
  }

  async function refreshWorkspace() {
    loaded.value = false
    await load(true)
  }

  async function updateProfile(patch: { nickname?: string; avatar?: string; locale?: string }) {
    user.value = await http.patch<User>('/me', patch)
  }

  return {
    user,
    workspace,
    loading,
    loaded,
    error,
    displayName,
    workspaceId,
    load,
    switchWorkspace,
    refresh,
    refreshWorkspace,
    updateProfile,
  }
})
