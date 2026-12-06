// SSH 终端按键栏的键位定义（纯数据 + 纯函数，便于单测覆盖键位编排）。
//
// 电脑端与手机端共用同一批键：
// - 主栏（常用）：Ctrl+C、Tab、Esc；粘贴紧跟 Esc 之后；↑、↓。
// - 手机主栏只有 Esc、Ctrl+C，另有上翻、下翻两个本地滚动按钮
//   （滚终端回滚区，不发序列），点一下滚一屏，再加粘贴与“更多”入口，共 6 个键。
// - 手机“更多”里：Tab、↑、↓、Ctrl+D、←、→，另有复制、全屏两个动作按钮。
// 电脑端保持原来的两排布局（主栏 Ctrl+C、Tab、Esc、粘贴、↑、↓；
// 第二排 Ctrl+D、←、→、复制、全屏），不受手机端排布影响。

export interface SeqKey {
  label: string
  seq: string
}

/** 主栏前三个发送控制序列的键：Ctrl+C、Tab、Esc。 */
export const MAIN_KEYS: readonly SeqKey[] = [
  { label: 'Ctrl+C', seq: '\x03' },
  { label: 'Tab', seq: '\t' },
  { label: 'Esc', seq: '\x1b' },
]

/** 主栏的方向键：↑、↓。 */
export const MAIN_ARROWS: readonly SeqKey[] = [
  { label: '↑', seq: '\x1b[A' },
  { label: '↓', seq: '\x1b[B' },
]

/** “更多”里的次常用键：Ctrl+D、←、→。 */
export const MORE_KEYS: readonly SeqKey[] = [
  { label: 'Ctrl+D', seq: '\x04' },
  { label: '←', seq: '\x1b[D' },
  { label: '→', seq: '\x1b[C' },
]

/** 按 label 从主栏取键：下标取 MAIN_KEYS[2]/[0] 一旦重排就错位，改按 label 找。 */
function findMainKey(label: string): SeqKey {
  const key = MAIN_KEYS.find((k) => k.label === label)
  if (!key) throw new Error(`MAIN_KEYS 缺少 ${label}`)
  return key
}

/** 手机主栏的发序列键：Esc、Ctrl+C（Tab 与 ↑/↓ 移入“更多”）。 */
export const MOBILE_MAIN_KEYS: readonly SeqKey[] = [
  findMainKey('Esc'),
  findMainKey('Ctrl+C'),
]

/** 手机“更多”里的发序列键：Tab、↑、↓、Ctrl+D、←、→。 */
export const MOBILE_MORE_KEYS: readonly SeqKey[] = [
  findMainKey('Tab'),
  ...MAIN_ARROWS,
  ...MORE_KEYS,
]

/** 手机主栏完整顺序：Esc、Ctrl+C、上翻、下翻、粘贴
    （上翻/下翻是本地滚动按钮，不在键位数组里；Tab 与 ↑/↓ 在“更多”里）。 */
export function mobileMainLabels(): string[] {
  return [...MOBILE_MAIN_KEYS.map((k) => k.label), '上翻', '下翻', '粘贴']
}

/**
 * 右键粘贴判定：只处理真实鼠标右键（button === 2）且设备有精确指针
 * （桌面端，matchMedia('(pointer: fine)')）。触屏长按触发的 contextmenu
 * 是 button 0，不粘贴——长按走选词 + 复制气泡。
 */
export function shouldPasteOnContextMenu(button: number, hasFinePointer: boolean): boolean {
  return button === 2 && hasFinePointer
}

/** 右键菜单行为：'copy' = 复制当前选区，'paste' = 粘贴剪贴板内容。 */
export type ContextMenuAction = 'copy' | 'paste'

/**
 * 右键菜单行为判定（经典终端行为）：有选区 → 右键复制选区；
 * 无选区 → 右键粘贴。纯函数，便于单测；真正的读写剪贴板在组件里做。
 */
export function resolveContextMenuAction(hasSelection: boolean): ContextMenuAction {
  return hasSelection ? 'copy' : 'paste'
}

/** 按键滚动步长：viewport 高度的八成。留两成重叠，翻页后上下
    文不断——点一下滚一屏，连续点能接着翻。 */
export const PAGE_SCROLL_RATIO = 0.8

/** 按键滚动行数：viewport 行数的八成（PAGE_SCROLL_RATIO），留两成
    重叠，翻页后上下文不断。返回带符号的行数（上翻为负），直接传给
    term.scrollLines；xterm 内部按 buffer 的 ydisp 夹取，内容一屏
    装得下时不动。不要用像素 scrollTop：xterm.js 6.0 里 .xterm-viewport
    是空的覆盖层 div，真正的滚动由 Viewport 服务的 SmoothScrollableElement
    管，直接改 scrollTop 是空操作（89d0e4a 的按钮就是这么失效的）。 */
export function pageScrollLines(rows: number, direction: 'up' | 'down'): number {
  const lines = Math.round(Math.max(0, rows) * PAGE_SCROLL_RATIO)
  if (lines === 0) return 0 // 避免 -0（toBe(0) 会把它当不相等）
  return direction === 'up' ? -lines : lines
}
