import { http } from '@/lib/http'
import type { Skill, Workspace } from '@/lib/types'

export function listWorkspaces(): Promise<Workspace[]> {
  return http.get<Workspace[]>('/workspaces')
}

export function getWorkspace(id: string): Promise<Workspace> {
  return http.get<Workspace>(`/spaces/${id}`)
}

export function createWorkspace(input: { name: string; description?: string }): Promise<Workspace> {
  return http.post<Workspace>('/workspaces', input)
}

export function updateWorkspace(id: string, input: { name?: string; description?: string }): Promise<Workspace> {
  return http.patch<Workspace>(`/workspaces/${id}`, input)
}

export function deleteWorkspace(id: string): Promise<{ deleted: boolean }> {
  return http.del<{ deleted: boolean }>(`/workspaces/${id}`)
}

export function listSkills(): Promise<Skill[]> {
  return http.get<Skill[]>('/skills')
}
