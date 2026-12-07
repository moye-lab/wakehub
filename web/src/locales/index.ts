// i18n 核心：语言状态、t()、回退与缺失发现。不引 vue-i18n，零新增依赖。
// 语言偏好：localStorage（wakehub_locale）> 浏览器语言（中文 → zh-CN，
// 其他 → en-US）> 默认 zh-CN。locale 为响应式 ref，t() 在渲染时读取它，
// 切换语言后所有调用 t() 的组件自动重渲染，不刷新页面、不丢表单与会话。
import { ref, type Ref } from 'vue'
import enMessages from './en-US'
import zhMessages from './zh-CN'

export type Locale = 'zh-CN' | 'en-US'

export const SUPPORTED_LOCALES: ReadonlyArray<{ code: Locale; label: string }> = [
  { code: 'zh-CN', label: '简体中文' },
  { code: 'en-US', label: 'English' },
]

const STORAGE_KEY = 'wakehub_locale'

function detectLocale(): Locale {
  // 非浏览器环境（node 下跑测试等）没有真实的浏览器语言，直接默认 zh-CN。
  if (typeof window === 'undefined') return 'zh-CN'
  try {
    const saved = typeof localStorage !== 'undefined' ? localStorage.getItem(STORAGE_KEY) : null
    if (saved === 'zh-CN' || saved === 'en-US') return saved
  } catch {
    // 存储不可用时继续按浏览器语言判定。
  }
  try {
    const lang = typeof navigator !== 'undefined' ? navigator.language || '' : ''
    if (lang.toLowerCase().startsWith('zh')) return 'zh-CN'
    if (lang) return 'en-US'
  } catch {
    // 忽略，落到默认语言。
  }
  return 'zh-CN'
}

export const locale: Ref<Locale> = ref<Locale>(detectLocale())

const messages: Record<Locale, Record<string, unknown>> = {
  'zh-CN': zhMessages as Record<string, unknown>,
  'en-US': enMessages as Record<string, unknown>,
}

function lookup(dict: Record<string, unknown>, key: string): string | undefined {
  let cur: unknown = dict
  for (const part of key.split('.')) {
    if (cur === null || typeof cur !== 'object') return undefined
    cur = (cur as Record<string, unknown>)[part]
  }
  return typeof cur === 'string' ? cur : undefined
}

function interpolate(template: string, params?: Record<string, string | number>): string {
  if (!params) return template
  return template.replace(/\{(\w+)\}/g, (m, name) => (name in params ? String(params[name]) : m))
}

/** 取翻译：当前语言 → 回退 zh-CN → 两边都缺失时返回 [key]（开发环境另打 console.warn），绝不静默显示错误语言。 */
export function t(key: string, params?: Record<string, string | number>): string {
  const hit = lookup(messages[locale.value], key) ?? lookup(messages['zh-CN'], key)
  if (hit === undefined) {
    if ((import.meta as unknown as { env?: { DEV?: boolean } }).env?.DEV) console.warn(`[WakeHub i18n] missing translation: ${key}`)
    return `[${key}]`
  }
  return interpolate(hit, params)
}

/** 供 Intl.DateTimeFormat / Intl.NumberFormat 使用的语言标签。 */
export function getLocaleTag(): string {
  return locale.value
}

export function setLocale(l: Locale): void {
  locale.value = l
  try {
    localStorage.setItem(STORAGE_KEY, l)
  } catch {
    // 存储不可用时仅内存生效。
  }
  try {
    document.documentElement.lang = l
  } catch {
    // 非浏览器环境忽略。
  }
}

/**
 * 应用启动时调用：locale 已在模块加载时按 saved → 浏览器语言 → 默认判定；
 * 此处只把初始值同步到 <html lang>（幂等，可重复调用）。
 */
export function initLocale(): void {
  try {
    document.documentElement.lang = locale.value
  } catch {
    // 非浏览器环境忽略。
  }
}
