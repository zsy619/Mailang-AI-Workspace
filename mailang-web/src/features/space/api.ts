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

export function listSkills(): Promise<Skill[]> {
  return http.get<Skill[]>('/skills')
}
