import { http, qs } from '@/lib/http'
import type { Conversation, ListResult, Message } from '@/lib/types'

export async function listConversations(
  params: { bot_id?: string; q?: string; limit?: number; workspace_id?: string } = {},
): Promise<Conversation[]> {
  const data = await http.get<ListResult<Conversation>>(
    `/conversations${qs({ bot_id: params.bot_id, q: params.q, limit: params.limit, workspace_id: params.workspace_id })}`,
  )
  return data.items ?? []
}

export function getConversation(id: string): Promise<Conversation> {
  return http.get<Conversation>(`/conversations/${id}`)
}

export function createConversation(input: { bot_id: string; title?: string }): Promise<Conversation> {
  return http.post<Conversation>('/conversations', input)
}

export function updateConversation(
  id: string,
  input: { title?: string; pinned?: boolean; model_config_id?: string; image_model_config_id?: string; video_model_config_id?: string },
): Promise<Conversation> {
  return http.patch<Conversation>(`/conversations/${id}`, input)
}

export function deleteConversation(id: string): Promise<{ deleted: boolean }> {
  return http.del<{ deleted: boolean }>(`/conversations/${id}`)
}

export async function listMessages(
  conversationId: string,
  params: { limit?: number; before?: string } = {},
): Promise<{ items: Message[]; has_more: boolean }> {
  return http.get<{ items: Message[]; has_more: boolean }>(
    `/conversations/${conversationId}/messages${qs({ limit: params.limit, before: params.before })}`,
  )
}

export function cancelRun(runId: string): Promise<{ cancelled: boolean }> {
  return http.post<{ cancelled: boolean }>(`/runs/${runId}/cancel`)
}
