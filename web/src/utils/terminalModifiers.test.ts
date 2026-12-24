import { describe, expect, it } from 'vitest'
import { NO_MODIFIERS, applyModifiers, cycleMode, hasModifier, type Modifiers } from './terminalModifiers'

const ctrlOnce: Modifiers = { ctrl: 'once', alt: 'off' }
const ctrlLock: Modifiers = { ctrl: 'lock', alt: 'off' }
const altOnce: Modifiers = { ctrl: 'off', alt: 'once' }

describe('cycleMode', () => {
  it('off → once → lock → off', () => {
    expect(cycleMode('off')).toBe('once')
    expect(cycleMode('once')).toBe('lock')
    expect(cycleMode('lock')).toBe('off')
  })
})

describe('hasModifier', () => {
  it('任一修饰键开着即为 true', () => {
    expect(hasModifier(NO_MODIFIERS)).toBe(false)
    expect(hasModifier(ctrlOnce)).toBe(true)
    expect(hasModifier(altOnce)).toBe(true)
  })
})

describe('applyModifiers：无修饰键', () => {
  it('原样返回', () => {
    expect(applyModifiers('c', NO_MODIFIERS)).toEqual({ data: 'c', mods: NO_MODIFIERS })
  })
  it('空输入原样返回，不消耗修饰键', () => {
    expect(applyModifiers('', ctrlOnce)).toEqual({ data: '', mods: ctrlOnce })
  })
})

describe('applyModifiers：Ctrl + 字符', () => {
  it('Ctrl+C = 0x03，once 用完释放', () => {
    expect(applyModifiers('c', ctrlOnce)).toEqual({ data: '\x03', mods: NO_MODIFIERS })
  })
  it('大写字母（iOS 首字母自动大写）同样适用', () => {
    expect(applyModifiers('C', ctrlOnce).data).toBe('\x03')
    expect(applyModifiers('X', ctrlOnce).data).toBe('\x18')
  })
  it('lock 模式连续生效、不释放', () => {
    const r = applyModifiers('d', ctrlLock)
    expect(r.data).toBe('\x04')
    expect(r.mods).toEqual(ctrlLock)
  })
  it('符号：Ctrl+[ = ESC，Ctrl+空格 = NUL，Ctrl+? = DEL', () => {
    expect(applyModifiers('[', ctrlOnce).data).toBe('\x1b')
    expect(applyModifiers(' ', ctrlOnce).data).toBe('\x00')
    expect(applyModifiers('?', ctrlOnce).data).toBe('\x7f')
  })
  it('Ctrl + 不支持的字符（如数字）原样发出，不消耗修饰键', () => {
    expect(applyModifiers('5', ctrlOnce)).toEqual({ data: '5', mods: ctrlOnce })
  })
})

describe('applyModifiers：Alt', () => {
  it('Alt+b 前缀 ESC（readline 按词后退）', () => {
    expect(applyModifiers('b', altOnce)).toEqual({ data: '\x1bb', mods: NO_MODIFIERS })
  })
  it('Ctrl+Alt+c = ESC + 0x03', () => {
    const r = applyModifiers('c', { ctrl: 'once', alt: 'once' })
    expect(r.data).toBe('\x1b\x03')
    expect(r.mods).toEqual(NO_MODIFIERS)
  })
  it('Alt + Tab 之类的控制序列：前缀 ESC', () => {
    expect(applyModifiers('\x1b[3~', altOnce).data).toBe('\x1b\x1b[3~')
  })
})

describe('applyModifiers：方向键与 Home/End', () => {
  it('Ctrl+← = ESC[1;5D', () => {
    expect(applyModifiers('\x1b[D', ctrlOnce)).toEqual({ data: '\x1b[1;5D', mods: NO_MODIFIERS })
  })
  it('Alt+→ = ESC[1;3C', () => {
    expect(applyModifiers('\x1b[C', altOnce).data).toBe('\x1b[1;3C')
  })
  it('Ctrl+Alt+↑ = ESC[1;7A', () => {
    expect(applyModifiers('\x1b[A', { ctrl: 'lock', alt: 'once' }).data).toBe('\x1b[1;7A')
  })
  it('Ctrl+End = ESC[1;5F', () => {
    expect(applyModifiers('\x1b[F', ctrlOnce).data).toBe('\x1b[1;5F')
  })
})

describe('applyModifiers：多字符输入', () => {
  it('粘贴整段文本不改写、不消耗 Ctrl', () => {
    expect(applyModifiers('hello world', ctrlOnce)).toEqual({ data: 'hello world', mods: ctrlOnce })
  })
})
