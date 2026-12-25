import type { ITheme } from '@xterm/xterm'

/** Tokyo Night 护眼终端配色：深靛蓝炭底 + 高对比度柔和 ANSI 色板，比纯黑更耐看。 */
export const TOKYO_NIGHT_THEME: ITheme = {
  background: '#1a1b26',
  foreground: '#c0caf5',
  cursor: '#c0caf5',
  cursorAccent: '#1a1b26',
  selectionBackground: '#33467c',
  selectionForeground: '#c0caf5',
  black: '#15161e',
  red: '#f7768e',
  green: '#9ece6a',
  yellow: '#e0af68',
  blue: '#7aa2f7',
  magenta: '#bb9af7',
  cyan: '#7dcfff',
  white: '#a9b1d6',
  brightBlack: '#414868',
  brightRed: '#f7768e',
  brightGreen: '#9ece6a',
  brightYellow: '#e0af68',
  brightBlue: '#7aa2f7',
  brightMagenta: '#bb9af7',
  brightCyan: '#7dcfff',
  brightWhite: '#c0caf5',
}

/** 手机竖屏用更紧凑的 1.12 行高以容纳更多可见行数，桌面保持 1.2 舒展排版。 */
export function getTerminalLineHeight(isMobile: boolean): number {
  return isMobile ? 1.12 : 1.2
}

/** 当存在回滚缓冲且视口不在底部时显示「滚到底部」悬浮按钮。 */
export function isScrolledAwayFromBottom(viewportY: number, baseY: number): boolean {
  return baseY > 0 && viewportY < baseY
}

/** 切换手机按键栏第二排（工具/快捷键）的展开状态。 */
export function toggleKeyBarExpanded(current: boolean): boolean {
  return !current
}

/** 粘贴输入框按需显示：仅在已连接且主动打开（或剪贴板 API 不可用回退）时渲染。 */
export function shouldShowPasteSheet(connected: boolean, showPasteSheet: boolean): boolean {
  return connected && showPasteSheet
}
