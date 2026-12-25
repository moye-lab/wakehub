import { describe, expect, it } from 'vitest'
import { CTRL_SHORTCUT_KEYS, EDIT_KEYS, MOBILE_ARROWS, MOBILE_ROW1_KEYS, SYMBOL_KEYS } from './terminalKeys'

describe('手机按键栏 v2 键位', () => {
  it('第一排左侧是 Esc、Tab', () => {
    expect(MOBILE_ROW1_KEYS.map((k) => k.label)).toEqual(['Esc', 'Tab'])
    expect(MOBILE_ROW1_KEYS.map((k) => k.seq)).toEqual(['\x1b', '\t'])
  })
  it('方向键顺序 ← ↓ ↑ →，序列正确', () => {
    expect(MOBILE_ARROWS.map((k) => k.label)).toEqual(['←', '↓', '↑', '→'])
    expect(MOBILE_ARROWS.map((k) => k.seq)).toEqual(['\x1b[D', '\x1b[B', '\x1b[A', '\x1b[C'])
  })
  it('符号键发字符本身', () => {
    for (const k of SYMBOL_KEYS) expect(k.seq).toBe(k.label)
    expect(SYMBOL_KEYS.map((k) => k.label).includes('|')).toBe(true)
    expect(SYMBOL_KEYS.map((k) => k.label).includes('~')).toBe(true)
  })
  it('编辑键序列', () => {
    expect(EDIT_KEYS.map((k) => k.label)).toEqual(['Home', 'End', 'PgUp', 'PgDn', 'Del'])
    expect(EDIT_KEYS[2]?.seq).toBe('\x1b[5~')
  })
  it('Ctrl 快捷键是对应控制字符', () => {
    expect(CTRL_SHORTCUT_KEYS.map((k) => k.label)).toEqual(['^C', '^D', '^Z', '^L', '^A', '^E', '^R', '^U'])
    expect(CTRL_SHORTCUT_KEYS[0]?.seq).toBe('\x03')
    expect(CTRL_SHORTCUT_KEYS[6]?.seq).toBe('\x12')
  })
})
