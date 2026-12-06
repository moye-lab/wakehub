import { describe, expect, it } from 'vitest'
import { MAIN_ARROWS, MAIN_KEYS, MOBILE_MAIN_KEYS, MOBILE_MORE_KEYS, MORE_KEYS, PAGE_SCROLL_RATIO, mobileMainLabels, pageScrollLines, resolveContextMenuAction, shouldPasteOnContextMenu } from './terminalKeys'

describe('mobileMainLabels', () => {
  it('主栏 6 个键：Esc、Ctrl+C、上翻、下翻、粘贴（另有“更多”入口）', () => {
    expect(mobileMainLabels()).toEqual(['Esc', 'Ctrl+C', '上翻', '下翻', '粘贴'])
  })

  it('主栏不含 Tab、↑、↓（它们在“更多”里），也不含次常用键', () => {
    const labels = mobileMainLabels()
    for (const k of ['Tab', '↑', '↓', 'Ctrl+D', '←', '→']) expect(labels).not.toContain(k)
  })
})

describe('MORE_KEYS', () => {
  it('更多里是 Ctrl+D、←、→', () => {
    expect(MORE_KEYS.map((k) => k.label)).toEqual(['Ctrl+D', '←', '→'])
  })

  it('与主栏无交集', () => {
    const main = new Set(mobileMainLabels())
    for (const k of MORE_KEYS) expect(main.has(k.label)).toBe(false)
  })
})

describe('键位覆盖', () => {
  it('主栏 + 更多覆盖 8 个控制/方向键，恰好各出现一次', () => {
    const all = [...MAIN_KEYS, ...MAIN_ARROWS, ...MORE_KEYS].map((k) => k.label)
    expect(new Set(all).size).toBe(all.length)
    expect(new Set(all)).toEqual(new Set(['Ctrl+C', 'Ctrl+D', 'Tab', 'Esc', '↑', '↓', '←', '→']))
  })
})

describe('MOBILE_MAIN_KEYS / MOBILE_MORE_KEYS', () => {
  it('手机主栏的发序列键是 Esc、Ctrl+C', () => {
    expect(MOBILE_MAIN_KEYS.map((k) => k.label)).toEqual(['Esc', 'Ctrl+C'])
    expect(MOBILE_MAIN_KEYS.map((k) => k.seq)).toEqual(['\x1b', '\x03'])
  })

  it('手机“更多”里的发序列键是 Tab、↑、↓、Ctrl+D、←、→', () => {
    expect(MOBILE_MORE_KEYS.map((k) => k.label)).toEqual(['Tab', '↑', '↓', 'Ctrl+D', '←', '→'])
  })

  it('手机两排合起来覆盖 8 个控制/方向键，恰好各出现一次', () => {
    const all = [...MOBILE_MAIN_KEYS, ...MOBILE_MORE_KEYS].map((k) => k.label)
    expect(new Set(all).size).toBe(all.length)
    expect(new Set(all)).toEqual(new Set(['Ctrl+C', 'Ctrl+D', 'Tab', 'Esc', '↑', '↓', '←', '→']))
  })
})

describe('shouldPasteOnContextMenu', () => {
  it('鼠标右键 + 精确指针 → 粘贴', () => {
    expect(shouldPasteOnContextMenu(2, true)).toBe(true)
  })

  it('触屏长按（button 0）→ 不粘贴', () => {
    expect(shouldPasteOnContextMenu(0, true)).toBe(false)
  })

  it('没有精确指针的设备 → 不粘贴', () => {
    expect(shouldPasteOnContextMenu(2, false)).toBe(false)
  })

  it('中键 → 不粘贴', () => {
    expect(shouldPasteOnContextMenu(1, true)).toBe(false)
  })
})

describe('resolveContextMenuAction', () => {
  it('有选区 → 右键复制选区（经典终端行为）', () => {
    expect(resolveContextMenuAction(true)).toBe('copy')
  })

  it('无选区 → 右键粘贴', () => {
    expect(resolveContextMenuAction(false)).toBe('paste')
  })
})

describe('pageScrollLines', () => {
  it('步长是 viewport 行数的八成', () => {
    expect(PAGE_SCROLL_RATIO).toBe(0.8)
  })

  it('下翻：25 行滚 20 行', () => {
    expect(pageScrollLines(25, 'down')).toBe(20)
  })

  it('上翻：25 行滚 -20 行', () => {
    expect(pageScrollLines(25, 'up')).toBe(-20)
  })

  it('行数四舍五入：24 行滚 19 行', () => {
    expect(pageScrollLines(24, 'down')).toBe(19)
    expect(pageScrollLines(24, 'up')).toBe(-19)
  })

  it('行数为 0 或负数时不动', () => {
    expect(pageScrollLines(0, 'down')).toBe(0)
    expect(pageScrollLines(0, 'up')).toBe(0)
    expect(pageScrollLines(-5, 'down')).toBe(0)
  })
})
