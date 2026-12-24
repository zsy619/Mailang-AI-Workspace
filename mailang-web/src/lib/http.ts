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

function withTimeout(
  external?: AbortSignal | null,
  timeoutMs: number = REQUEST_TIMEOUT_MS,
): AbortSignal | undefined {
  if (typeof AbortSignal === 'undefined' || typeof AbortSignal.timeout !== 'function') {
    return external ?? undefined
  }
  const timeout = AbortSignal.timeout(timeoutMs)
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

/**
 * 该不该自动加 `Content-Type: application/json`。
 *
 * 两个条件任一成立就不加：
 *
 *  1. **body 是 FormData**。这是最主要的判断——multipart 必须让浏览器
 *     自己写 Content-Type（要带 boundary），手写 `application/json`
 *     会让请求体被当 JSON 解析，后端直接 400。
 *     只靠「调用方有没有自己设头」是不够的：postForm 本来就不设头。
 *
 *  2. 调用方已经显式设了 Content-Type。这时不该覆盖别人的选择。
 */
function shouldSetJsonContentType(init: RequestInit): boolean {
  // 条件 1：FormData 体。
  if (typeof FormData !== 'undefined' && init.body instanceof FormData) {
    return false
  }
  // 条件 2：调用方自己设了。
  const h = init.headers
  if (!h) return true
  if (h instanceof Headers) return !h.has('Content-Type')
  if (Array.isArray(h)) return !h.some(([k]) => k.toLowerCase() === 'content-type')
  return !Object.keys(h as Record<string, string>).some((k) => k.toLowerCase() === 'content-type')
}

/**
 * 上传类请求的超时。
 *
 * 普通请求 20 秒够用；图片上传（5MB）在慢网下可能更久，
 * 用同一个超时会误伤——用户看到「请求超时」但其实传到一半就断了。
 */
const UPLOAD_TIMEOUT_MS = 120_000

async function request<T>(
  path: string,
  init: RequestInit = {},
  // timeoutMs 为 0 表示不加超时（沿用调用方自己的 signal）。
  timeoutMs: number = REQUEST_TIMEOUT_MS,
): Promise<T> {
  let res: Response
  try {
    res = await fetch(`${API_BASE}${path}`, {
      ...init,
      signal: withTimeout(init.signal, timeoutMs),
      headers: {
        ...(shouldSetJsonContentType(init) ? { 'Content-Type': 'application/json' } : {}),
        ...authHeaders(),
        ...(init.headers as Record<string, string> | undefined),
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

/**
 * 取回二进制（图片等），返回 Blob。
 *
 * 为什么需要它：`<img src="...">` **发不出 Authorization 头**，
 * 而本平台的附件接口是要鉴权的，直接用 src 会 401。
 * 所以前端先用带 token 的 fetch 取回 Blob，再 createObjectURL。
 */
export async function requestBlob(path: string): Promise<Blob> {
  let res: Response
  try {
    res = await fetch(`${API_BASE}${path}`, {
      signal: withTimeout(undefined, UPLOAD_TIMEOUT_MS),
      headers: authHeaders(),
    })
  } catch (err) {
    if (isAbortError(err)) throw new ApiError('图片加载超时', -2, 0)
    throw new ApiError('无法连接后端服务', -1, 0)
  }
  if (!res.ok) {
    throw new ApiError(`图片加载失败（HTTP ${res.status}）`, -1, res.status)
  }
  return res.blob()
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
  /**
   * multipart 上传。
   *
   * 不设 Content-Type —— 让浏览器自动带 boundary。
   * 超时放宽到 2 分钟：图片上传比普通请求慢得多。
   */
  postForm: <T>(path: string, form: FormData) =>
    request<T>(path, { method: 'POST', body: form }, UPLOAD_TIMEOUT_MS),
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
