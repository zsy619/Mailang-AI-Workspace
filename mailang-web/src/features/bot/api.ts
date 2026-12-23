import { http, qs } from '@/lib/http'
import type { Bot, BotInput, Contact, ListResult } from '@/lib/types'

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
