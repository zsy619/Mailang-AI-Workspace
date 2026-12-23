import type { ApiEnvelope } from './types'

export const API_BASE = import.meta.env.VITE_API_BASE ?? '/api/v1'
const TOKEN_KEY = 'mailang_token'
const WORKSPACE_KEY = 'mailang_workspace_id'

export class ApiError extends Error {
  code: number
  status: number

  constructor(message: string, code: number, status: number) {
    super(message)
    this.name = 'ApiError'
    this.code = code
    this.status = status
  }
}

/** 普通 REST 请求的硬超时：没有它，后端卡住时按钮会永远转圈。 */
const REQUEST_TIMEOUT_MS = 20_000

function withTimeout(external?: AbortSignal | null): AbortSignal | undefined {
  if (typeof AbortSignal === 'undefined' || typeof AbortSignal.timeout !== 'function') {
    return external ?? undefined
  }
  const timeout = AbortSignal.timeout(REQUEST_TIMEOUT_MS)
  if (!external) return timeout
  if (typeof AbortSignal.any === 'function') return AbortSignal.any([external, timeout])
  return timeout
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && (err.name === 'AbortError' || err.name === 'TimeoutError')
}

/**
 * 取鉴权 token。
 *
 * 1. localStorage 优先（生产：由用户或网关写入）；
 * 2. 其次是构建期注入的 VITE_DEV_TOKEN —— dev.sh 在开启鉴权时会带上，
 *    这样「dev 模式强制 token」不会让本地开发被迫手动配置。
 */
export function getToken(): string {
  try {
    const stored = localStorage.getItem(TOKEN_KEY)
    if (stored) return stored
  } catch {
    /* storage may be unavailable (private mode) */
  }
  return import.meta.env.VITE_DEV_TOKEN ?? ''
}

export function setToken(token: string) {
  try {
    if (token) localStorage.setItem(TOKEN_KEY, token)
    else localStorage.removeItem(TOKEN_KEY)
  } catch {
    /* storage may be unavailable (private mode) */
  }
}

export function getWorkspaceId(): string {
  try {
    return localStorage.getItem(WORKSPACE_KEY) ?? ''
  } catch {
    return ''
  }
}

export function setWorkspaceId(id: string) {
  try {
    if (id) localStorage.setItem(WORKSPACE_KEY, id)
    else localStorage.removeItem(WORKSPACE_KEY)
  } catch {
    /* storage may be unavailable (private mode) */
  }
}

export function authHeaders(): Record<string, string> {
  const headers: Record<string, string> = {}
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`
  const workspaceId = getWorkspaceId()
  if (workspaceId) headers['X-Workspace-Id'] = workspaceId
  return headers
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  let res: Response
  try {
    res = await fetch(`${API_BASE}${path}`, {
      ...init,
      signal: withTimeout(init.signal),
      headers: {
        'Content-Type': 'application/json',
        ...authHeaders(),
        ...(init.headers ?? {}),
      },
    })
  } catch (err) {
    if (isAbortError(err)) {
      throw new ApiError(`请求超时（${REQUEST_TIMEOUT_MS / 1000} 秒），请稍后重试。`, -2, 0)
    }
    throw new ApiError(
      `无法连接后端服务（${API_BASE}）。请确认 make dev-server 已启动。`,
      -1,
      0,
    )
  }

  const text = await res.text()
  let payload: ApiEnvelope<T> | null = null
  if (text) {
    try {
      payload = JSON.parse(text) as ApiEnvelope<T>
    } catch {
      throw new ApiError(`响应解析失败（HTTP ${res.status}）`, -1, res.status)
    }
  }

  if (!res.ok || !payload || payload.code !== 0) {
    throw new ApiError(payload?.message ?? `请求失败（HTTP ${res.status}）`, payload?.code ?? -1, res.status)
  }
  return payload.data
}

export const http = {
  get: <T>(path: string) => request<T>(path),
  post: <T>(path: string, body?: unknown) =>
    request<T>(path, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) }),
  put: <T>(path: string, body?: unknown) =>
    request<T>(path, { method: 'PUT', body: body === undefined ? undefined : JSON.stringify(body) }),
  patch: <T>(path: string, body?: unknown) =>
    request<T>(path, { method: 'PATCH', body: body === undefined ? undefined : JSON.stringify(body) }),
  del: <T>(path: string) => request<T>(path, { method: 'DELETE' }),
}

export function qs(params: Record<string, string | number | undefined | null>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    search.set(key, String(value))
  }
  const out = search.toString()
  return out ? `?${out}` : ''
}
