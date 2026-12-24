// 第一阶段 A/B 实验（2026-12-06，任务书 §四）：.terminal-box 的
// touch-action 用 URL 参数切换，一次构建分别测 A/B，默认（无参数）
// 保持现行 pan-y 不变。
//
//   ?touch=a  → A 方案：touch-action: pan-x pinch-zoom（保留横向平移与双指缩放）
//   ?touch=b  → B 方案：touch-action: none（完全禁止浏览器接管该区域的触摸手势）
//   无参数    → 现行行为：touch-action: pan-y
//
// ?vv=1 在页面顶部显示 visualViewport 调试条（实时 offsetTop / 高度 /
// 键盘状态 / 当前方案），供录屏复验时对数。实验结束删除本文件与
// TerminalView 里的接线，不要留成正式功能。
import { t } from '../locales'

export type TouchVariant = 'a' | 'b' | null

/** 从 location.search 解析实验方案：非法值按无参数处理。 */
export function parseTouchExperiment(search: string): TouchVariant {
  const v = new URLSearchParams(search).get('touch')
  return v === 'a' || v === 'b' ? v : null
}

/** ?vv=1（或 ?vv）时显示 visualViewport 调试条。 */
export function hasViewportDebug(search: string): boolean {
  return new URLSearchParams(search).has('vv')
}

/**
 * 调试条文案：top 是 visualViewport.offsetTop（拖动时它变，就说明
 * 浏览器在平移可视区），h 是可视高度，in 是布局高度，kb 是键盘状态，
 * touch 是当前实验方案（A / B / — 默认）。
 */
export function formatViewportDebug(
  offsetTop: number,
  visualHeight: number,
  innerHeight: number,
  keyboardOpen: boolean,
  variant: TouchVariant,
): string {
  const touch = variant === 'a' ? 'A' : variant === 'b' ? 'B' : '—'
  return `top=${Math.round(offsetTop)} h=${Math.round(visualHeight)} in=${innerHeight} kb=${keyboardOpen ? t('terminal.viewportKeyboardOn') : t('terminal.viewportKeyboardOff')} touch=${touch}`
}
