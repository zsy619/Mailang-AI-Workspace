import { http, qs } from '@/lib/http'
import type { Conversation, ListResult, Message, ReviewItem, RunRecord } from '@/lib/types'

/**
 * 分页拉取会话（返回游标）。
 *
 * 服务端对 `limit` 有硬上限（100），不传 limit 只给默认页大小（30）。
 */
export function listConversationsPage(
  params: { bot_id?: string; q?: string; limit?: number; cursor?: string; workspace_id?: string } = {},
): Promise<ListResult<Conversation>> {
  return http.get<ListResult<Conversation>>(
    `/conversations${qs({
      bot_id: params.bot_id,
      q: params.q,
      limit: params.limit,
      cursor: params.cursor,
      workspace_id: params.workspace_id,
    })}`,
  )
}

/** 拉取会话列表（只取第一页；语义已从「全部」变成「第一页」）。 */
export async function listConversations(
  params: { bot_id?: string; q?: string; limit?: number; cursor?: string; workspace_id?: string } = {},
): Promise<Conversation[]> {
  const data = await listConversationsPage(params)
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

export async function listRuns(conversationId: string, limit = 20): Promise<RunRecord[]> {
  const data = await http.get<{ items: RunRecord[] }>(
    `/conversations/${conversationId}/runs${qs({ limit })}`,
  )
  return data.items ?? []
}

export function getRun(runId: string): Promise<RunRecord> {
  return http.get<RunRecord>(`/runs/${runId}`)
}

/** 回收站：已软删除的会话，按删除时间倒序 */
export async function listDeletedConversations(limit = 30): Promise<Conversation[]> {
  const data = await http.get<{ items: Conversation[] }>(
    `/conversations/deleted${qs({ limit })}`,
  )
  return data.items ?? []
}

/** 恢复一个已软删除的会话；消息与历史原样保留 */
export function restoreConversation(id: string): Promise<Conversation> {
  return http.post<Conversation>(`/conversations/${id}/restore`)
}

/** 彻底删除：仅对已在回收站的会话有效，不可恢复。 */
export function purgeConversation(id: string): Promise<{ purged: boolean }> {
  return http.del<{ purged: boolean }>(`/conversations/${id}/purge`)
}

/** 清空回收站：销毁当前空间内所有已软删除的会话，返回销毁数量。 */
export function purgeAllTrashed(): Promise<{ purged: number }> {
  return http.del<{ purged: number }>('/conversations/deleted')
}

/** 记录人工验收结果。只接受 accepted / rejected。 */
export function setMessageReview(
  messageId: string,
  status: 'accepted' | 'rejected',
  note = '',
): Promise<Message> {
  return http.post<Message>(`/messages/${messageId}/review`, { status, note })
}

/** 待审核收件箱：本空间内未删除会话里的待验收回答 */
export async function listPendingReviews(limit = 30): Promise<ReviewItem[]> {
  const data = await http.get<{ items: ReviewItem[]; count: number }>(
    `/reviews/pending${qs({ limit })}`,
  )
  return data.items ?? []
}
