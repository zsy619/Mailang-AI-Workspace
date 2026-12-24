import { http, qs } from '@/lib/http'
import type { Bot, BotInput, BotRevision, BotRevisionDetail, Contact, ListResult } from '@/lib/types'

/**
 * 分页拉取 Bot（返回游标）。
 *
 * 服务端对 `limit` 有硬上限（200），**不传 limit 只会给默认页大小**，
 * 不再是「全部」。要全量请用游标翻页。
 */
export function listBotsPage(
  params: { q?: string; limit?: number; cursor?: string; workspace_id?: string } = {},
): Promise<ListResult<Bot>> {
  return http.get<ListResult<Bot>>(
    `/bots${qs({
      q: params.q,
      limit: params.limit,
      cursor: params.cursor,
      workspace_id: params.workspace_id,
    })}`,
  )
}

/**
 * 拉取 Bot 列表（只取第一页）。
 *
 * 保留「返回数组」的旧签名，避免所有调用方都要改 ——
 * 但**语义已经变了**：现在是「第一页」，不是「全部」。
 *
 * 需要「全部」的场景（比如下拉选择器）请显式传接近上限的 limit，
 * 并接受它仍有上限这一事实：一个空间里真有几万个 Bot 时，
 * 下拉选择器本身就该改成搜索框。
 */
export async function listBots(
  params: { q?: string; limit?: number; cursor?: string; workspace_id?: string } = {},
): Promise<Bot[]> {
  const data = await listBotsPage(params)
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
