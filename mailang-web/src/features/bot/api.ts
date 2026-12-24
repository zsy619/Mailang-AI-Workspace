import { http, qs } from '@/lib/http'
import type { Bot, BotInput, BotRevision, BotRevisionDetail, Contact, ListResult } from '@/lib/types'

export async function listBots(params: { q?: string; limit?: number; workspace_id?: string } = {}): Promise<Bot[]> {
  const data = await http.get<ListResult<Bot>>(
    `/bots${qs({ q: params.q, limit: params.limit, workspace_id: params.workspace_id })}`,
  )
  return data.items ?? []
}

export function getBot(id: string): Promise<Bot> {
  return http.get<Bot>(`/bots/${id}`)
}

export function createBot(input: BotInput): Promise<Bot> {
  return http.post<Bot>('/bots', input)
}

export function updateBot(id: string, input: BotInput): Promise<Bot> {
  return http.put<Bot>(`/bots/${id}`, input)
}

export function deleteBot(id: string): Promise<{ deleted: boolean }> {
  return http.del<{ deleted: boolean }>(`/bots/${id}`)
}

export function listContacts(): Promise<Contact[]> {
  return http.get<Contact[]>('/contacts')
}

/** Bot 的版本历史（新版本在前）。 */
export async function listBotRevisions(botId: string): Promise<BotRevision[]> {
  const data = await http.get<{ items: BotRevision[] }>(`/bots/${botId}/revisions`)
  return data.items ?? []
}

/** 某个版本的完整快照。 */
export function getBotRevision(botId: string, version: number): Promise<BotRevisionDetail> {
  return http.get<BotRevisionDetail>(`/bots/${botId}/revisions/${version}`)
}

/** 把某个版本的配置写回 Bot。回滚本身也会产生一个新版本。 */
export function restoreBotRevision(botId: string, version: number): Promise<Bot> {
  return http.post<Bot>(`/bots/${botId}/revisions/${version}/restore`)
}
