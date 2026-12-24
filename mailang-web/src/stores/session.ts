import { defineStore } from 'pinia'
import { computed, ref } from 'vue'

import { getWorkspaceId, http, setWorkspaceId } from '@/lib/http'
import { fetchBootstrap } from '@/features/bootstrap/api'
import type { Bot, Contact, Conversation, ModelConfig, SessionData, Skill, User, Workspace } from '@/lib/types'

export const useSessionStore = defineStore('session', () => {
  const user = ref<User | null>(null)
  const workspace = ref<Workspace | null>(null)
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref<string | null>(null)

  // 首屏目录：由 /bootstrap 一次填充，侧栏与会话直接消费，避免重复请求。
  const bots = ref<Bot[]>([])
  const contacts = ref<Contact[]>([])
  const conversations = ref<Conversation[]>([])
  const modelConfigs = ref<ModelConfig[]>([])
  const skills = ref<Skill[]>([])
  const dirsLoaded = ref(false)

  const displayName = computed(() => user.value?.nickname || user.value?.username || '麦浪用户')
  const workspaceId = computed(() => workspace.value?.id ?? '')

  async function load(force = false) {
    if (loading.value && !force) return
    if (loaded.value && !force) return
    loading.value = true
    error.value = null
    try {
      const data = await fetchBootstrap()
      applyBootstrap(data)
    } catch (err) {
      // 聚合接口不可用时退回会话接口，保证老后端也能跑。
      try {
        const data = await http.get<SessionData>('/session')
        user.value = data.user
        workspace.value = data.workspace
        if (data.workspace?.id) setWorkspaceId(data.workspace.id)
        loaded.value = true
        return
      } catch {
        /* 落到下面的错误处理 */
      }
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

  function applyBootstrap(data: Awaited<ReturnType<typeof fetchBootstrap>>) {
    user.value = data.user
    workspace.value = data.workspace
    bots.value = data.bots ?? []
    contacts.value = data.contacts ?? []
    conversations.value = data.conversations ?? []
    modelConfigs.value = data.model_configs ?? []
    skills.value = data.skills ?? []
    if (data.workspace?.id) setWorkspaceId(data.workspace.id)
    loaded.value = true
    dirsLoaded.value = true
  }

  /** 只刷新目录（Bot 增删、会话变动后调用），不动用户与空间。 */
  async function refreshDirs() {
    try {
      const data = await fetchBootstrap()
      bots.value = data.bots ?? []
      contacts.value = data.contacts ?? []
      conversations.value = data.conversations ?? []
      modelConfigs.value = data.model_configs ?? []
      skills.value = data.skills ?? []
      workspace.value = data.workspace
      dirsLoaded.value = true
    } catch {
      /* 静默失败：侧栏保留上次数据，不打断使用 */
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
    bots,
    contacts,
    conversations,
    modelConfigs,
    skills,
    dirsLoaded,
    refreshDirs,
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
