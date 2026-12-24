import { describe, expect, it } from 'vitest'
import {
  TOKYO_NIGHT_THEME,
  getTerminalLineHeight,
  isScrolledAwayFromBottom,
  shouldShowPasteSheet,
  toggleKeyBarExpanded,
} from './terminalTheme'

describe('TOKYO_NIGHT_THEME', () => {
  it('使用 Tokyo Night 背景、前景与完整 ANSI 色板', () => {
    expect(TOKYO_NIGHT_THEME.background).toBe('#1a1b26')
    expect(TOKYO_NIGHT_THEME.foreground).toBe('#c0caf5')
    expect(TOKYO_NIGHT_THEME.selectionBackground).toBe('#33467c')
    expect(TOKYO_NIGHT_THEME.cyan).toBe('#7dcfff')
    expect(TOKYO_NIGHT_THEME.blue).toBe('#7aa2f7')
    expect(TOKYO_NIGHT_THEME.green).toBe('#9ece6a')
  })
})

describe('getTerminalLineHeight', () => {
  it('手机端返回紧凑 1.12，桌面端返回 1.2', () => {
    expect(getTerminalLineHeight(true)).toBe(1.12)
    expect(getTerminalLineHeight(false)).toBe(1.2)
  })
})

describe('toggleKeyBarExpanded', () => {
  it('在默认折叠与展开之间来回切换', () => {
    expect(toggleKeyBarExpanded(false)).toBe(true)
    expect(toggleKeyBarExpanded(true)).toBe(false)
  })
})

describe('shouldShowPasteSheet', () => {
  it('仅在已连接且打开粘贴框时返回 true', () => {
    expect(shouldShowPasteSheet(false, false)).toBe(false)
    expect(shouldShowPasteSheet(false, true)).toBe(false)
    expect(shouldShowPasteSheet(true, false)).toBe(false)
    expect(shouldShowPasteSheet(true, true)).toBe(true)
  })
})

describe('isScrolledAwayFromBottom', () => {
  it('无回滚或已在底部时返回 false，上翻查看历史时返回 true', () => {
    expect(isScrolledAwayFromBottom(0, 0)).toBe(false)
    expect(isScrolledAwayFromBottom(120, 120)).toBe(false)
    expect(isScrolledAwayFromBottom(80, 120)).toBe(true)
    expect(isScrolledAwayFromBottom(0, 50)).toBe(true)
  })
})
