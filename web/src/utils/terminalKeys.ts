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

// --- 手机按键栏 v2（v0.4.3）：Esc/Tab/Ctrl/Alt/方向键常驻第一排，
// 符号与编辑键、Ctrl 快捷键放第二排（横向滑动）。 ---

/** 第一排左侧的两个发序列键：Esc、Tab（Ctrl/Alt 是粘滞修饰键，由组件单独渲染）。 */
export const MOBILE_ROW1_KEYS: readonly SeqKey[] = [
  findMainKey('Esc'),
  findMainKey('Tab'),
]

/** 第一排右侧的方向键，顺序同实体键盘：← ↓ ↑ →（按住连发）。 */
export const MOBILE_ARROWS: readonly SeqKey[] = [
  { label: '←', seq: '\x1b[D' },
  { label: '↓', seq: '\x1b[B' },
  { label: '↑', seq: '\x1b[A' },
  { label: '→', seq: '\x1b[C' },
]

/** 软键盘上难按的符号：发的就是字符本身（也会经过粘滞修饰键）。 */
export const SYMBOL_KEYS: readonly SeqKey[] = ['/', '-', '|', '~', '_', '.', ':', '*', '>', '&', '$', '"', "'", '\\', '=', '#'].map(
  (c) => ({ label: c, seq: c }),
)

/** 编辑/翻页键（xterm 序列）。 */
export const EDIT_KEYS: readonly SeqKey[] = [
  { label: 'Home', seq: '\x1b[H' },
  { label: 'End', seq: '\x1b[F' },
  { label: 'PgUp', seq: '\x1b[5~' },
  { label: 'PgDn', seq: '\x1b[6~' },
  { label: 'Del', seq: '\x1b[3~' },
]

/** 常用 Ctrl 组合（命令行最常用的中断、退出、清屏、行编辑、历史搜索）。 */
export const CTRL_SHORTCUT_KEYS: readonly SeqKey[] = [
  { label: '^C', seq: '\x03' },
  { label: '^D', seq: '\x04' },
  { label: '^Z', seq: '\x1a' },
  { label: '^L', seq: '\x0c' },
  { label: '^A', seq: '\x01' },
  { label: '^E', seq: '\x05' },
  { label: '^R', seq: '\x12' },
  { label: '^U', seq: '\x15' },
]
