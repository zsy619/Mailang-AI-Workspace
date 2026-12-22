import { API_BASE, ApiError, authHeaders } from './http'

export type SSEHandler = (event: string, data: any) => void

interface PostSSEOptions {
  signal?: AbortSignal
  onEvent: SSEHandler
}

/**
 * POST + SSE. Native EventSource cannot send a JSON body, and the contract
 * requires `POST /messages/stream`, so we read the stream ourselves.
 *
 * Also note: aborting the fetch is NOT how generation is cancelled — the UI
 * calls `POST /runs/:id/cancel`. Aborting only detaches this listener.
 */
export async function postSSE(path: string, body: unknown, { signal, onEvent }: PostSSEOptions): Promise<void> {
  let res: Response
  try {
    res = await fetch(`${API_BASE}${path}`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'text/event-stream',
        ...authHeaders(),
      },
      body: JSON.stringify(body),
      signal,
    })
  } catch (err) {
    if ((err as Error).name === 'AbortError') return
    throw new ApiError('无法连接后端服务，请确认 make dev-server 已启动。', -1, 0)
  }

  if (!res.ok) {
    const text = await res.text()
    let message = `请求失败（HTTP ${res.status}）`
    try {
      const parsed = JSON.parse(text)
      if (parsed?.message) message = parsed.message
    } catch {
      if (text) message = text.slice(0, 200)
    }
    throw new ApiError(message, res.status, res.status)
  }
  if (!res.body) {
    throw new ApiError('当前浏览器不支持流式响应', -1, res.status)
  }

  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''

  const flushFrame = (rawFrame: string) => {
    if (!rawFrame.trim()) return
    let event = 'message'
    const dataLines: string[] = []
    for (const line of rawFrame.split('\n')) {
      if (line.startsWith('event:')) event = line.slice(6).trim()
      else if (line.startsWith('data:')) dataLines.push(line.slice(5).trimStart())
    }
    if (!dataLines.length) return
    const raw = dataLines.join('\n')
    let parsed: any = raw
    try {
      parsed = JSON.parse(raw)
    } catch {
      /* keep raw string */
    }
    onEvent(event, parsed)
  }

  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, '\n')
      let index = buffer.indexOf('\n\n')
      while (index !== -1) {
        const frame = buffer.slice(0, index)
        buffer = buffer.slice(index + 2)
        flushFrame(frame)
        index = buffer.indexOf('\n\n')
      }
    }
    if (buffer.trim()) flushFrame(buffer)
  } catch (err) {
    if ((err as Error).name !== 'AbortError') throw err
  }
}
