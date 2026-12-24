import { http } from '@/lib/http'
import type { Skill, SkillInput } from '@/lib/types'

export function listSkills(): Promise<Skill[]> {
  return http.get<Skill[]>('/skills')
}

export function createSkill(input: SkillInput): Promise<Skill> {
  return http.post<Skill>('/skills', input)
}

export function updateSkill(id: string, input: SkillInput): Promise<Skill> {
  return http.put<Skill>(`/skills/${id}`, input)
}

export function deleteSkill(id: string): Promise<{ deleted: boolean }> {
  return http.del<{ deleted: boolean }>(`/skills/${id}`)
}

/** 回收站：已软删除的 Skill，按删除时间倒序。 */
export function listDeletedSkills(limit = 30): Promise<Skill[]> {
  return http.get<Skill[]>(`/skills/deleted?limit=${limit}`)
}

/** 从回收站恢复。绑定关系原样回来。 */
export function restoreSkill(id: string): Promise<Skill> {
  return http.post<Skill>(`/skills/${id}/restore`)
}

/** 彻底删除：仅对已在回收站的 Skill 有效，不可恢复。 */
export function purgeSkill(id: string): Promise<{ deleted: boolean }> {
  return http.del<{ deleted: boolean }>(`/skills/${id}/purge`)
}

/** 清空回收站：销毁当前空间内所有已软删除的 Skill，返回销毁数量。 */
export function purgeAllTrashedSkills(): Promise<{ purged: number }> {
  return http.del<{ purged: number }>('/skills/deleted')
}

export interface ToolInfo {
  name: string
  description: string
}

/** 当前可用的工具清单，供「工具型 Skill」选择。 */
export function listTools(): Promise<ToolInfo[]> {
  return http
    .get<{ items: ToolInfo[] }>('/tools')
    .then((data) => data.items ?? [])
}

export function getBotSkillIds(botId: string): Promise<string[]> {
  return http.get<{ skill_ids: string[] }>(`/bots/${botId}/skills`).then((data) => data.skill_ids ?? [])
}

export function setBotSkillIds(botId: string, skillIds: string[]): Promise<string[]> {
  return http
    .put<{ skill_ids: string[] }>(`/bots/${botId}/skills`, { skill_ids: skillIds })
    .then((data) => data.skill_ids ?? [])
}
