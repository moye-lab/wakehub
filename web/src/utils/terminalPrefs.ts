// 终端的本机偏好：字号与常用命令片段（存在浏览器 localStorage，不上传服务端）。
// 纯函数 + 带 try/catch 的存取，便于单测；存储不可用（隐私模式、被禁用）
// 时一律回落默认值、不抛异常。

export const MIN_FONT_SIZE = 9
export const MAX_FONT_SIZE = 20
export const DEFAULT_FONT_SIZE_MOBILE = 11
export const DEFAULT_FONT_SIZE_DESKTOP = 13

const FONT_KEY = 'wakehub_term_font_v4'
const SNIPPETS_KEY = 'wakehub_term_snippets'
const SNIPPET_ENTER_KEY = 'wakehub_term_snippet_enter'

/** 字号夹取到 [MIN, MAX] 并取整；非有限数回落到 fallback。 */
export function clampFontSize(size: number, fallback: number = DEFAULT_FONT_SIZE_MOBILE): number {
  if (!Number.isFinite(size)) return fallback
  return Math.min(MAX_FONT_SIZE, Math.max(MIN_FONT_SIZE, Math.round(size)))
}

/**
 * 双指捏合换算字号：按两指距离的比例缩放起始字号，夹取后取整。
 * startDist ≤ 0 时不变（避免除零）。
 */
export function pinchFontSize(startSize: number, startDist: number, curDist: number): number {
  if (!(startDist > 0) || !(curDist > 0)) return clampFontSize(startSize)
  return clampFontSize(startSize * (curDist / startDist), startSize)
}

/** 两个触点的直线距离。 */
export function touchDistance(a: { clientX: number; clientY: number }, b: { clientX: number; clientY: number }): number {
  return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)
}

function safeGet(key: string): string | null {
  try {
    return typeof localStorage !== 'undefined' ? localStorage.getItem(key) : null
  } catch {
    return null
  }
}

function safeSet(key: string, value: string): void {
  try {
    if (typeof localStorage !== 'undefined') localStorage.setItem(key, value)
  } catch {
    // 存储不可用时静默放弃：偏好只是便利，不影响功能。
  }
}

export function loadFontSize(fallback: number = DEFAULT_FONT_SIZE_MOBILE): number {
  const raw = safeGet(FONT_KEY)
  if (raw === null) return fallback
  const n = Number(raw)
  return Number.isFinite(n) ? clampFontSize(n, fallback) : fallback
}

export function saveFontSize(size: number): void {
  safeSet(FONT_KEY, String(clampFontSize(size)))
}

// --- 常用命令片段 ---

export interface Snippet {
  id: string
  /** 要发送到终端的文本（单行或多行）。 */
  text: string
}

export const MAX_SNIPPETS = 30
export const MAX_SNIPPET_LENGTH = 500

/** 首次使用时的示例片段：都是只读、无破坏性的常用命令。 */
export const DEFAULT_SNIPPETS: readonly Snippet[] = [
  { id: 'd1', text: 'ls -la' },
  { id: 'd2', text: 'df -h' },
  { id: 'd3', text: 'free -h' },
  { id: 'd4', text: 'docker ps' },
  { id: 'd5', text: 'journalctl -f' },
  { id: 'd6', text: 'cd ..' },
]

/** 解析并校验存储里的片段列表：只接受 {id, text} 且 text 为非空字符串，超长截断，数量封顶。 */
export function parseSnippets(raw: string | null): Snippet[] | null {
  if (raw === null) return null
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return null
  }
  if (!Array.isArray(parsed)) return null
  const out: Snippet[] = []
  for (const item of parsed) {
    if (out.length >= MAX_SNIPPETS) break
    if (item === null || typeof item !== 'object') continue
    const { id, text } = item as { id?: unknown; text?: unknown }
    if (typeof id !== 'string' || typeof text !== 'string') continue
    const trimmed = text.slice(0, MAX_SNIPPET_LENGTH)
    if (trimmed.trim() === '') continue
    out.push({ id, text: trimmed })
  }
  return out
}

export function loadSnippets(): Snippet[] {
  const parsed = parseSnippets(safeGet(SNIPPETS_KEY))
  return parsed ?? DEFAULT_SNIPPETS.map((s) => ({ ...s }))
}

export function saveSnippets(list: readonly Snippet[]): void {
  safeSet(SNIPPETS_KEY, JSON.stringify(list.slice(0, MAX_SNIPPETS)))
}

/** 生成片段 id：时间戳 + 随机后缀，足够在单机列表里唯一。 */
export function newSnippetId(): string {
  return `s${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`
}

/** 片段“发送后自动回车”开关：默认关（误点一条命令不会直接执行）。 */
export function loadSnippetAutoEnter(): boolean {
  return safeGet(SNIPPET_ENTER_KEY) === '1'
}

export function saveSnippetAutoEnter(on: boolean): void {
  safeSet(SNIPPET_ENTER_KEY, on ? '1' : '0')
}
