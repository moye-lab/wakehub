// 手机终端的粘滞修饰键（Ctrl / Alt）：纯函数，便于单测。
//
// 手机软键盘没有 Ctrl、Alt。按键栏上的 Ctrl/Alt 是“粘滞键”：
//   点一下  → 'once'：只作用于下一次输入，用完自动释放；
//   再点一下 → 'lock'：锁定，连续生效（如连按 Ctrl+方向键），直到再点关掉；
//   第三下  → 'off'。
// 输入来自两处——软键盘（term.onData）与按键栏按钮——都先过 applyModifiers，
// 所以“点 Ctrl，再按软键盘的 c”就是 Ctrl+C；“点 Ctrl，再点 ← ”就是 Ctrl+←（按词移动）。

export type ModMode = 'off' | 'once' | 'lock'

export interface Modifiers {
  ctrl: ModMode
  alt: ModMode
}

export const NO_MODIFIERS: Modifiers = { ctrl: 'off', alt: 'off' }

/** 点一下修饰键后的下一个状态：off → once → lock → off。 */
export function cycleMode(mode: ModMode): ModMode {
  if (mode === 'off') return 'once'
  if (mode === 'once') return 'lock'
  return 'off'
}

export function hasModifier(mods: Modifiers): boolean {
  return mods.ctrl !== 'off' || mods.alt !== 'off'
}

/** 一次输入用掉修饰键后的状态：'once' 释放，'lock' 保留。 */
function afterUse(mode: ModMode): ModMode {
  return mode === 'once' ? 'off' : mode
}

/** Ctrl + 单个可打印 ASCII 字符 → 控制字符；不适用时返回 null。 */
function ctrlChar(ch: string): string | null {
  if (ch.length !== 1) return null
  const c = ch.charCodeAt(0)
  // a-z / A-Z → 0x01-0x1a（大写是 iOS 自动首字母大写时的情况，同样适用）。
  if (c >= 0x41 && c <= 0x5a) return String.fromCharCode(c & 0x1f)
  if (c >= 0x61 && c <= 0x7a) return String.fromCharCode(c & 0x1f)
  switch (ch) {
    case ' ':
    case '@':
      return '\x00'
    case '[':
      return '\x1b'
    case '\\':
      return '\x1c'
    case ']':
      return '\x1d'
    case '^':
      return '\x1e'
    case '_':
      return '\x1f'
    case '?':
      return '\x7f'
    default:
      return null
  }
}

// xterm 修饰符编码：1 + (Shift=1, Alt=2, Ctrl=4)。这里只有 Alt、Ctrl。
function modifierParam(ctrl: boolean, alt: boolean): number {
  return 1 + (alt ? 2 : 0) + (ctrl ? 4 : 0)
}

/**
 * 把修饰键套到一次输入上。返回要发送的数据与用掉修饰键后的新状态。
 *
 * - 没有修饰键、或输入为空：原样返回。
 * - 方向键 / Home / End（ESC [ A-D、H、F）：改写成 ESC [ 1 ; <mod> X，
 *   终端程序据此识别 Ctrl+←（按词跳）、Alt+→ 等。
 * - Ctrl + 单字符：变成控制字符（Ctrl+C = 0x03）；Alt 同时按住则再前缀 ESC。
 * - Alt + 其他输入：前缀 ESC（readline 的 Meta 键约定，如 Alt+B / Alt+F）。
 * - 多字符输入（粘贴、输入法整词上屏）且不是方向键：不改写、不消耗修饰键，
 *   免得一次粘贴把用户点好的 Ctrl 吃掉。
 */
export function applyModifiers(data: string, mods: Modifiers): { data: string; mods: Modifiers } {
  if (!data || !hasModifier(mods)) return { data, mods }
  const ctrl = mods.ctrl !== 'off'
  const alt = mods.alt !== 'off'
  const next: Modifiers = { ctrl: afterUse(mods.ctrl), alt: afterUse(mods.alt) }

  const csi = /^\x1b\[([ABCDHF])$/.exec(data)
  if (csi) {
    return { data: `\x1b[1;${modifierParam(ctrl, alt)}${csi[1]}`, mods: next }
  }

  if (data.length === 1) {
    let out = data
    if (ctrl) {
      const cc = ctrlChar(data)
      if (cc !== null) out = cc
      else if (!alt) return { data, mods } // Ctrl+不支持的字符：原样发，不消耗
    }
    if (alt) out = '\x1b' + out
    return { data: out, mods: next }
  }

  // Alt + Tab、Alt + 其他控制序列：前缀 ESC；Ctrl 对它们没有意义。
  if (alt && !ctrl && data.startsWith('\x1b')) {
    return { data: '\x1b' + data, mods: next }
  }
  return { data, mods }
}
