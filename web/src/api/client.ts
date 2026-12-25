// 统一 API 客户端（契约 §1、§2.2）。
// - 同源 SPA：fetch 带 credentials: 'same-origin'，凭 HttpOnly Cookie 会话。
//   任何地方不得再拼 Authorization 头、不得把 token 写进 localStorage（F-N1）。
// - 响应信封 {code, message, data, warnings?}；code 等于 HTTP 状态码。
// - 错误处理（F-N4）：非 JSON 错误体不再抛 SyntaxError，
//   而是按状态码给可读文案；结构化字段错误（§1.2）原样带回。
import { t } from '../locales'
import { ApiError, type Envelope, type FieldError } from './types'

export type UnauthorizedHandler = () => void

let onUnauthorized: UnauthorizedHandler | null = null

export function setUnauthorizedHandler(fn: UnauthorizedHandler | null): void {
  onUnauthorized = fn
}

export interface RequestOptions {
  method?: string
  body?: unknown
  signal?: AbortSignal
}

/**
 * 这两个端点的 401 表示「凭据不对」而非「会话失效」：登录输错密码时本就
 * 未登录，改密输错当前密码时会话仍然有效。触发全局登出回调会把用户
 * 从设置页踢回登录页（改密场景），故豁免，只把错误抛给调用方展示。
 */
function isCredentialCheckPath(path: string): boolean {
  const pathname = path.split(/[?#]/, 1)[0]
  return /(?:^|\/)auth\/(?:login|change-password)\/?$/.test(pathname)
}

/**
 * 发请求并解析信封；所有失败（断网、非 JSON、401、非 0 code、429）统一抛 ApiError。
 * apiFetch 与 apiFetchWithWarnings 共用它（v0.4.3 之前后者是一份缺少断网与非 JSON
 * 容错的重复实现：断网抛裸 TypeError，网关 502 页面抛 SyntaxError）。
 */
async function request<T>(path: string, options: RequestOptions): Promise<Envelope<T> | null> {
  const init: RequestInit = {
    method: options.method ?? 'GET',
    credentials: 'same-origin',
    signal: options.signal,
  }
  if (options.body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' }
    init.body = JSON.stringify(options.body)
  }

  let resp: Response
  try {
    resp = await fetch(path, init)
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') throw e
    throw new ApiError(t('errors.networkFailed'), 0, 'network_error')
  }

  const text = await resp.text()
  let json: Envelope<T> | null = null
  if (text) {
    try {
      json = JSON.parse(text) as Envelope<T>
    } catch {
      // 后端返回了非 JSON（如网关 502 页面）：不要丢信息，
      // 把 HTTP 状态与原始片段放进错误文案（F-N4）。
      if (!resp.ok) {
        throw new ApiError(t('errors.requestFailedWithBody', { status: resp.status, text: text.slice(0, 120) }), resp.status)
      }
      throw new ApiError(t('errors.unparsableResponse'), resp.status)
    }
  }

  if (resp.status === 401) {
    if (!isCredentialCheckPath(path)) onUnauthorized?.()
    throw new ApiError(json?.message || t('errors.sessionExpired'), 401, 401)
  }
  if (!resp.ok || (json && json.code !== 0)) {
    const status = resp.status
    const code = json?.code ?? status
    const message = json?.message || t('errors.requestFailed', { status })
    let errors: FieldError[] = []
    if (json && json.data && typeof json.data === 'object') {
      const d = json.data as { errors?: FieldError[] }
      if (Array.isArray(d.errors)) errors = d.errors
    }
    if (status === 429) {
      const retryAfter = resp.headers.get('Retry-After')
      throw new ApiError(
        retryAfter ? message + t('errors.retryAfterSuffix', { seconds: retryAfter }) : message,
        status,
        code,
        errors,
      )
    }
    throw new ApiError(message, status, code, errors)
  }

  return json
}

/** 把各种失败响应统一成 ApiError；成功返回 data（信封外壳已剥掉）。 */
export async function apiFetch<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const json = await request<T>(path, options)
  return (json ? json.data : null) as T
}

/** 信封顶层 warnings（设备创建/更新时 Agent 离线警告，契约 §4.3）。 */
export async function apiFetchWithWarnings<T>(
  path: string,
  options: RequestOptions = {},
): Promise<{ data: T; warnings: Array<{ code: string; message: string }> }> {
  const json = await request<T>(path, options)
  return { data: (json ? json.data : null) as T, warnings: json?.warnings ?? [] }
}

/** SSH 终端 WebSocket 地址（v0.4.0）：同源，浏览器自动带会话 Cookie。
 * cols/rows 为初始尺寸（前端 fit 后传入），服务端据此开 pty。 */
export function terminalWsUrl(deviceId: string, cols?: number, rows?: number): string {
  const loc = window.location
  const proto = loc.protocol === 'https:' ? 'wss:' : 'ws:'
  const params = new URLSearchParams()
  if (cols && cols > 0) params.set('cols', String(cols))
  if (rows && rows > 0) params.set('rows', String(rows))
  const q = params.toString()
  return `${proto}//${loc.host}/api/v1/devices/${encodeURIComponent(deviceId)}/terminal${q ? `?${q}` : ''}`
}
