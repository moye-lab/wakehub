import { describe, expect, it } from 'vitest'
import {
  DEFAULT_SNIPPETS,
  MAX_FONT_SIZE,
  MAX_SNIPPETS,
  MAX_SNIPPET_LENGTH,
  MIN_FONT_SIZE,
  clampFontSize,
  loadFontSize,
  loadSnippets,
  newSnippetId,
  parseSnippets,
  pinchFontSize,
  touchDistance,
} from './terminalPrefs'

describe('clampFontSize', () => {
  it('夹取到上下限并取整', () => {
    expect(clampFontSize(2)).toBe(MIN_FONT_SIZE)
    expect(clampFontSize(99)).toBe(MAX_FONT_SIZE)
    expect(clampFontSize(13.4)).toBe(13)
    expect(clampFontSize(13.6)).toBe(14)
  })
  it('非有限数回落 fallback', () => {
    expect(clampFontSize(NaN, 12)).toBe(12)
    expect(clampFontSize(Infinity, 12)).toBe(12)
  })
})

describe('pinchFontSize', () => {
  it('两指拉开放大、捏合缩小', () => {
    expect(pinchFontSize(12, 100, 150)).toBe(18)
    expect(pinchFontSize(12, 100, 50)).toBe(MIN_FONT_SIZE)
  })
  it('起始距离无效时保持原字号', () => {
    expect(pinchFontSize(12, 0, 100)).toBe(12)
    expect(pinchFontSize(12, 100, 0)).toBe(12)
  })
  it('结果被夹取', () => {
    expect(pinchFontSize(20, 100, 400)).toBe(MAX_FONT_SIZE)
    expect(pinchFontSize(10, 100, 10)).toBe(MIN_FONT_SIZE)
  })
})

describe('touchDistance', () => {
  it('勾股距离', () => {
    expect(touchDistance({ clientX: 0, clientY: 0 }, { clientX: 3, clientY: 4 })).toBe(5)
  })
})

describe('存储不可用（node 环境无 localStorage）', () => {
  it('loadFontSize 回落默认', () => {
    expect(loadFontSize(13)).toBe(13)
  })
  it('loadSnippets 回落示例片段', () => {
    expect(loadSnippets()).toEqual(DEFAULT_SNIPPETS.map((s) => ({ ...s })))
  })
})

describe('parseSnippets', () => {
  it('null / 非法 JSON / 非数组 → null', () => {
    expect(parseSnippets(null)).toBeNull()
    expect(parseSnippets('{bad')).toBeNull()
    expect(parseSnippets('{"a":1}')).toBeNull()
  })
  it('只保留 {id,text} 且 text 非空的项', () => {
    const raw = JSON.stringify([
      { id: 'a', text: 'ls' },
      { id: 'b', text: '   ' },
      { id: 'c' },
      { text: 'x' },
      null,
      7,
    ])
    expect(parseSnippets(raw)).toEqual([{ id: 'a', text: 'ls' }])
  })
  it('超长截断、数量封顶', () => {
    const long = 'x'.repeat(MAX_SNIPPET_LENGTH + 50)
    const one = parseSnippets(JSON.stringify([{ id: 'a', text: long }]))
    expect(one?.[0]?.text.length).toBe(MAX_SNIPPET_LENGTH)
    const many = Array.from({ length: MAX_SNIPPETS + 10 }, (_, i) => ({ id: `i${i}`, text: 'ls' }))
    expect(parseSnippets(JSON.stringify(many))?.length).toBe(MAX_SNIPPETS)
  })
  it('空数组是合法的（用户删光了）', () => {
    expect(parseSnippets('[]')).toEqual([])
  })
})

describe('newSnippetId', () => {
  it('每次不同', () => {
    expect(newSnippetId() === newSnippetId()).toBe(false)
  })
})
