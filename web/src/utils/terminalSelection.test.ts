import { describe, expect, it } from 'vitest'
import { cellColToCharIndex, charRangeToCellRange, compareCells, findWordRange, isWordDelimiter, pointToCell, rangeBetween } from './terminalSelection'
import type { CellWidthLine } from './terminalSelection'

/** 按格宽数组造假行：widths[i] 是第 i 格的 getWidth()；chars[i] 是第 i 格的 getChars()（组合格含多个码点时传完整串；不传则 getChars 为 undefined，沿用代理对启发式）。 */
function fakeLine(widths: number[], chars?: string[]): CellWidthLine {
  return {
    length: widths.length,
    getCell(x: number) {
      if (x < 0 || x >= widths.length) return undefined
      return {
        getWidth: () => widths[x],
        getChars: chars ? () => chars[x] ?? '' : undefined,
      }
    },
  }
}

describe('charRangeToCellRange', () => {
  it('纯 ASCII：字符下标就是格子列', () => {
    const line = fakeLine([1, 1, 1, 1, 1, 1])
    expect(charRangeToCellRange(line, 'ls -la', 0, 2)).toEqual({ col: 0, length: 2 })
    expect(charRangeToCellRange(line, 'ls -la', 3, 2)).toEqual({ col: 3, length: 2 })
  })

  it('中文占两格：词区按格宽换算，不偏左、不少选', () => {
    // 'ab中文c'：a b 各 1 格，中 文 各 2 格（次格宽度 0），c 1 格。
    const line = fakeLine([1, 1, 2, 0, 2, 0, 1])
    expect(charRangeToCellRange(line, 'ab中文c', 2, 2)).toEqual({ col: 2, length: 4 })
    expect(charRangeToCellRange(line, 'ab中文c', 4, 1)).toEqual({ col: 6, length: 1 })
    expect(charRangeToCellRange(line, 'ab中文c', 0, 2)).toEqual({ col: 0, length: 2 })
  })

  it('中文后面的 ASCII 词：起始列按前面宽字符多占的格子后移', () => {
    // '中文test'：中 文 各 2 格，test 各 1 格。
    const line = fakeLine([2, 0, 2, 0, 1, 1, 1, 1])
    expect(charRangeToCellRange(line, '中文test', 2, 4)).toEqual({ col: 4, length: 4 })
  })

  it('emoji 占两个 UTF-16 码元、两格：一次消耗两个下标', () => {
    // 'a😀b'：a 1 格，😀 2 格（次格 0），b 1 格。
    const line = fakeLine([1, 2, 0, 1])
    expect(charRangeToCellRange(line, 'a\uD83D\uDE00b', 1, 2)).toEqual({ col: 1, length: 2 })
    expect(charRangeToCellRange(line, 'a\uD83D\uDE00b', 3, 1)).toEqual({ col: 3, length: 1 })
  })

  it('组合字符：e+◌́ 占一格、两个码点，换算按格实际字符数推进', () => {
    // 'e\u0301 test'：e+◌́ 叠进一格（宽 1、字符 2），空格 1 格，test 各 1 格。
    const line = fakeLine([1, 1, 1, 1, 1, 1], ['e\u0301', ' ', 't', 'e', 's', 't'])
    expect(charRangeToCellRange(line, 'e\u0301 test', 3, 4)).toEqual({ col: 2, length: 4 })
    expect(charRangeToCellRange(line, 'e\u0301 test', 0, 2)).toEqual({ col: 0, length: 1 })
  })

  it('ZWJ Emoji：家庭 Emoji 占三格、八个码元，换算按格实际字符数推进', () => {
    // '👨‍👩‍👧 test'：👨+ZWJ、👩+ZWJ、👧 各占一首格（宽 2、次格 0），空格、test 各 1 格。
    const line = fakeLine(
      [2, 0, 2, 0, 2, 0, 1, 1, 1, 1, 1],
      ['\uD83D\uDC68\u200D', '', '\uD83D\uDC69\u200D', '', '\uD83D\uDC67', '', ' ', 't', 'e', 's', 't'],
    )
    expect(charRangeToCellRange(line, '\uD83D\uDC68\u200D\uD83D\uDC69\u200D\uD83D\uDC67 test', 9, 4)).toEqual({ col: 7, length: 4 })
    expect(charRangeToCellRange(line, '\uD83D\uDC68\u200D\uD83D\uDC69\u200D\uD83D\uDC67 test', 0, 8)).toEqual({ col: 0, length: 6 })
  })

  it('VS16：❤️ 占一格、两个码点，换算按格实际字符数推进', () => {
    // '❤️ test'：❤️（U+2764+U+FE0F）叠进一格（宽 1、字符 2），空格、test 各 1 格。
    const line = fakeLine([1, 1, 1, 1, 1, 1], ['\u2764\uFE0F', ' ', 't', 'e', 's', 't'])
    expect(charRangeToCellRange(line, '\u2764\uFE0F test', 3, 4)).toEqual({ col: 2, length: 4 })
  })

  it('多组合音标叠加：一格含三个码点', () => {
    // 'a\u0301\u0302b'：a+两个组合音标叠进一格（宽 1、字符 3），b 1 格。
    const line = fakeLine([1, 1], ['a\u0301\u0302', 'b'])
    expect(charRangeToCellRange(line, 'a\u0301\u0302b', 3, 1)).toEqual({ col: 1, length: 1 })
  })

  it('入参非法时原样返回（退化为旧行为）', () => {
    const line = fakeLine([1, 1, 2, 0, 2, 0, 1])
    expect(charRangeToCellRange(null, 'ab中文c', 2, 2)).toEqual({ col: 2, length: 2 })
    expect(charRangeToCellRange(line, 'ab中文c', 2, 0)).toEqual({ col: 2, length: 0 })
    expect(charRangeToCellRange(line, 'ab中文c', 4, 5)).toEqual({ col: 4, length: 5 })
  })
})

describe('cellColToCharIndex', () => {
  it('中文行：格子列按格宽反向换算成字符下标', () => {
    // '中文 test'：中 文 各 2 格（次格 0），空格 1 格，test 各 1 格。
    const line = fakeLine([2, 0, 2, 0, 1, 1, 1, 1, 1])
    expect(cellColToCharIndex(line, '中文 test', 0)).toBe(0)
    expect(cellColToCharIndex(line, '中文 test', 1)).toBe(0) // “中”的第二格
    expect(cellColToCharIndex(line, '中文 test', 2)).toBe(1)
    expect(cellColToCharIndex(line, '中文 test', 3)).toBe(1) // “文”的第二格
    expect(cellColToCharIndex(line, '中文 test', 4)).toBe(2) // 空格
    expect(cellColToCharIndex(line, '中文 test', 5)).toBe(3)
    expect(cellColToCharIndex(line, '中文 test', 8)).toBe(6)
  })

  it('中文后面的词：第二词首字格换算到第二词首字符', () => {
    // '中文 中文'：中 文 各 2 格，空格 1 格，中 文 各 2 格。
    const line = fakeLine([2, 0, 2, 0, 1, 2, 0, 2, 0])
    expect(cellColToCharIndex(line, '中文 中文', 5)).toBe(3)
    expect(cellColToCharIndex(line, '中文 中文', 6)).toBe(3) // 第二个“中”的第二格
    expect(cellColToCharIndex(line, '中文 中文', 7)).toBe(4)
  })

  it('纯 ASCII：格子列就是字符下标', () => {
    const line = fakeLine([1, 1, 1, 1, 1, 1])
    expect(cellColToCharIndex(line, 'ls -la', 3)).toBe(3)
  })

  it('emoji：占位格点中也算点在该字符上，代理对不拆开', () => {
    // 'a😀b'：a 1 格，😀 2 格（次格 0），b 1 格。
    const line = fakeLine([1, 2, 0, 1])
    expect(cellColToCharIndex(line, 'a\uD83D\uDE00b', 1)).toBe(1)
    expect(cellColToCharIndex(line, 'a\uD83D\uDE00b', 2)).toBe(1)
    expect(cellColToCharIndex(line, 'a\uD83D\uDE00b', 3)).toBe(3)
  })

  it('点在行尾空白格：返回 text.length（findWordRange 越界 → 回退整行）', () => {
    const line = fakeLine([2, 0, 2, 0, 1, 1, 1, 1, 1])
    expect(cellColToCharIndex(line, '中文 test', 20)).toBe('中文 test'.length)
  })

  it('组合字符：点在组合格后的词首，换算到正确字符下标', () => {
    // 'e\u0301 test'：e+◌́ 叠进一格（宽 1、字符 2），空格 1 格，test 各 1 格。
    const line = fakeLine([1, 1, 1, 1, 1, 1], ['e\u0301', ' ', 't', 'e', 's', 't'])
    expect(cellColToCharIndex(line, 'e\u0301 test', 0)).toBe(0)
    expect(cellColToCharIndex(line, 'e\u0301 test', 2)).toBe(3) // t 在字符 3（不是 2）
    expect(cellColToCharIndex(line, 'e\u0301 test', 5)).toBe(6)
  })

  it('ZWJ Emoji：点在家庭 Emoji 后的词首，换算到正确字符下标', () => {
    // '👨‍👩‍👧 test'：👨+ZWJ、👩+ZWJ、👧 各占一首格（宽 2、次格 0），空格、test 各 1 格。
    const line = fakeLine(
      [2, 0, 2, 0, 2, 0, 1, 1, 1, 1, 1],
      ['\uD83D\uDC68\u200D', '', '\uD83D\uDC69\u200D', '', '\uD83D\uDC67', '', ' ', 't', 'e', 's', 't'],
    )
    const text = '\uD83D\uDC68\u200D\uD83D\uDC69\u200D\uD83D\uDC67 test'
    expect(cellColToCharIndex(line, text, 7)).toBe(9) // t 在字符 9（不是 6）
    expect(cellColToCharIndex(line, text, 0)).toBe(0)
    expect(cellColToCharIndex(line, text, 6)).toBe(8) // 空格
  })

  it('VS16：点在 ❤️ 后的词首，换算到正确字符下标', () => {
    // '❤️ test'：❤️（U+2764+U+FE0F）叠进一格（宽 1、字符 2），空格、test 各 1 格。
    const line = fakeLine([1, 1, 1, 1, 1, 1], ['\u2764\uFE0F', ' ', 't', 'e', 's', 't'])
    expect(cellColToCharIndex(line, '\u2764\uFE0F test', 2)).toBe(3)
  })

  it('多组合音标叠加：一格含三个码点', () => {
    // 'a\u0301\u0302b'：a+两个组合音标叠进一格（宽 1、字符 3），b 1 格。
    const line = fakeLine([1, 1], ['a\u0301\u0302', 'b'])
    expect(cellColToCharIndex(line, 'a\u0301\u0302b', 1)).toBe(3)
  })

  it('入参非法时原样返回格子列（退化为旧行为）', () => {
    const line = fakeLine([1, 1, 1])
    expect(cellColToCharIndex(null, 'abc', 2)).toBe(2)
    expect(cellColToCharIndex(line, '', 2)).toBe(2)
    expect(cellColToCharIndex(line, 'abc', -1)).toBe(-1)
  })
})

describe('长按选词完整链路：格子列 → 字符下标 → 词区 → 格子选区', () => {
  it('点“文”第二格选中“中文”（F-02 的主回归：旧版选中了 test）', () => {
    const line = fakeLine([2, 0, 2, 0, 1, 1, 1, 1, 1])
    const text = '中文 test'
    const charIdx = cellColToCharIndex(line, text, 3)
    const word = findWordRange(text, charIdx)
    expect(word).toEqual({ start: 0, length: 2 })
    expect(charRangeToCellRange(line, text, word!.start, word!.length)).toEqual({ col: 0, length: 4 })
  })

  it('点空格格返回 null（回退整行，不选隔壁词）', () => {
    const line = fakeLine([2, 0, 2, 0, 1, 1, 1, 1, 1])
    const text = '中文 test'
    expect(findWordRange(text, cellColToCharIndex(line, text, 4))).toBeNull()
  })

  it('点第二词首字选中第二词', () => {
    const line = fakeLine([2, 0, 2, 0, 1, 2, 0, 2, 0])
    const text = '中文 中文'
    const charIdx = cellColToCharIndex(line, text, 5)
    const word = findWordRange(text, charIdx)
    expect(word).toEqual({ start: 3, length: 2 })
    expect(charRangeToCellRange(line, text, word!.start, word!.length)).toEqual({ col: 5, length: 4 })
  })

  it('点中文后的 ASCII 词选中该词', () => {
    const line = fakeLine([2, 0, 2, 0, 1, 1, 1, 1, 1])
    const text = '中文 test'
    const charIdx = cellColToCharIndex(line, text, 5)
    const word = findWordRange(text, charIdx)
    expect(word).toEqual({ start: 3, length: 4 })
    expect(charRangeToCellRange(line, text, word!.start, word!.length)).toEqual({ col: 5, length: 4 })
  })

  it('点组合字符后的 ASCII 词选中该词（旧版因一格多码点错位、回退整行）', () => {
    // 'e\u0301 test'：点第 2 格（t）应选中 test，旧版算到字符 2（空格）回退整行。
    const line = fakeLine([1, 1, 1, 1, 1, 1], ['e\u0301', ' ', 't', 'e', 's', 't'])
    const text = 'e\u0301 test'
    const charIdx = cellColToCharIndex(line, text, 2)
    const word = findWordRange(text, charIdx)
    expect(word).toEqual({ start: 3, length: 4 })
    expect(charRangeToCellRange(line, text, word!.start, word!.length)).toEqual({ col: 2, length: 4 })
  })

  it('点 ZWJ Emoji 后的 ASCII 词选中该词（旧版错选 Emoji 族）', () => {
    // '👨‍👩‍👧 test'：点第 7 格（t）应选中 test，旧版算到字符 6（👧 代理对内）错选 Emoji。
    const line = fakeLine(
      [2, 0, 2, 0, 2, 0, 1, 1, 1, 1, 1],
      ['\uD83D\uDC68\u200D', '', '\uD83D\uDC69\u200D', '', '\uD83D\uDC67', '', ' ', 't', 'e', 's', 't'],
    )
    const text = '\uD83D\uDC68\u200D\uD83D\uDC69\u200D\uD83D\uDC67 test'
    const charIdx = cellColToCharIndex(line, text, 7)
    const word = findWordRange(text, charIdx)
    expect(word).toEqual({ start: 9, length: 4 })
    expect(charRangeToCellRange(line, text, word!.start, word!.length)).toEqual({ col: 7, length: 4 })
  })
})

describe('isWordDelimiter', () => {
  it('空格、引号、括号等是分隔符', () => {
    for (const ch of [' ', '\t', '"', "'", '`', ',', ';', '(', ')', '[', ']', '{', '}', '<', '>', '|', '\\']) {
      expect(isWordDelimiter(ch)).toBe(true)
    }
  })

  it('路径、URL 里的字符不是分隔符', () => {
    for (const ch of ['/', '.', '-', '_', '~', '@', '#', '$', '%', '=', '+', ':', 'a', '1']) {
      expect(isWordDelimiter(ch)).toBe(false)
    }
  })

  it('越界视作分隔符', () => {
    expect(isWordDelimiter(undefined)).toBe(true)
  })
})

describe('findWordRange', () => {
  it('路径整体算一个词', () => {
    expect(findWordRange('/home/sg/file.txt', 5)).toEqual({ start: 0, length: 17 })
  })

  it('命令与参数按空格断开', () => {
    expect(findWordRange('ls -la /tmp', 0)).toEqual({ start: 0, length: 2 })
    expect(findWordRange('ls -la /tmp', 4)).toEqual({ start: 3, length: 3 })
    expect(findWordRange('ls -la /tmp', 8)).toEqual({ start: 7, length: 4 })
  })

  it('IP 与 URL 不被切碎', () => {
    expect(findWordRange('from 10.0.0.2', 8)).toEqual({ start: 5, length: 8 })
    expect(findWordRange('https://example.com/a', 3)).toEqual({ start: 0, length: 21 })
  })

  it('点在空格或分隔符上返回 null（回退整行）', () => {
    expect(findWordRange('ls -la', 2)).toBeNull()
    expect(findWordRange('a"b', 1)).toBeNull()
    expect(findWordRange('', 0)).toBeNull()
  })

  it('越界返回 null', () => {
    expect(findWordRange('abc', -1)).toBeNull()
    expect(findWordRange('abc', 3)).toBeNull()
  })

  it('行尾词', () => {
    expect(findWordRange('cd /home/sg', 10)).toEqual({ start: 3, length: 8 })
  })
})

// 换算基准：rect 800x400，80 列 x 20 行 → 格宽 10px、格高 20px。
const RECT = { left: 0, top: 0, width: 800, height: 400 }

describe('pointToCell', () => {
  it('与 xterm 一致：列用 ceil((x + 半格) / 格宽) - 1，半格处是边界', () => {
    // x=4（格内前半）→ 第 0 列；x=6（过半格）→ 第 1 列。
    // 旧版 floor 在这里会把 x=6 也算成第 0 列，词边界处差一列。
    expect(pointToCell(4, 10, RECT, 80, 20)).toEqual({ col: 0, row: 0 })
    expect(pointToCell(6, 10, RECT, 80, 20)).toEqual({ col: 1, row: 0 })
  })

  it('行用 ceil(y / 格高) - 1，格子交界处归上一行', () => {
    expect(pointToCell(0, 19, RECT, 80, 20)).toEqual({ col: 0, row: 0 })
    expect(pointToCell(0, 20, RECT, 80, 20)).toEqual({ col: 0, row: 0 })
    expect(pointToCell(0, 21, RECT, 80, 20)).toEqual({ col: 0, row: 1 })
  })

  it('点在框外返回 null（长按初始点用）', () => {
    expect(pointToCell(-1, 10, RECT, 80, 20)).toBeNull()
    expect(pointToCell(800, 10, RECT, 80, 20)).toBeNull()
    expect(pointToCell(10, 400, RECT, 80, 20)).toBeNull()
  })

  it('clamp=true 时把点夹取到终端内（拖动扩选时用）', () => {
    expect(pointToCell(-50, 10, RECT, 80, 20, true)).toEqual({ col: 0, row: 0 })
    expect(pointToCell(900, 500, RECT, 80, 20, true)).toEqual({ col: 79, row: 19 })
  })

  it('无效矩形/行列数返回 null', () => {
    expect(pointToCell(10, 10, { left: 0, top: 0, width: 0, height: 400 }, 80, 20)).toBeNull()
    expect(pointToCell(10, 10, RECT, 0, 20)).toBeNull()
    expect(pointToCell(10, 10, RECT, 80, 0)).toBeNull()
  })

  it('带偏移的矩形按相对坐标换算', () => {
    const offset = { left: 100, top: 50, width: 800, height: 400 }
    expect(pointToCell(106, 60, offset, 80, 20)).toEqual({ col: 1, row: 0 })
  })

  it('带 padding：格宽按内容区算，padding 区域不算终端格子（F-05）', () => {
    // rect 820x440，padding 四边 10/20 → 内容区 800x400，格宽 10px、格高 20px。
    const padded = { left: 0, top: 0, width: 820, height: 440 }
    const padding = { left: 10, top: 20, right: 10, bottom: 20 }
    expect(pointToCell(15, 30, padded, 80, 20, false, padding)).toEqual({ col: 0, row: 0 })
    expect(pointToCell(16, 30, padded, 80, 20, false, padding)).toEqual({ col: 1, row: 0 })
    // 点在左 padding 里（x=5，内容区从 x=10 开始）→ 框外。
    expect(pointToCell(5, 30, padded, 80, 20, false, padding)).toBeNull()
    // 点在右 padding 里（内容区到 x=810 为止）→ 框外。
    expect(pointToCell(815, 30, padded, 80, 20, false, padding)).toBeNull()
    // 内容区最右一格。
    expect(pointToCell(804, 30, padded, 80, 20, false, padding)).toEqual({ col: 79, row: 0 })
  })

  it('padding 为 0 时与旧行为一致', () => {
    expect(pointToCell(4, 10, RECT, 80, 20, false, { left: 0, top: 0, right: 0, bottom: 0 }))
      .toEqual({ col: 0, row: 0 })
    expect(pointToCell(6, 10, RECT, 80, 20, false, { left: 0, top: 0, right: 0, bottom: 0 }))
      .toEqual({ col: 1, row: 0 })
  })

  it('padding 挤掉内容区时返回 null', () => {
    const rect = { left: 0, top: 0, width: 20, height: 400 }
    expect(pointToCell(10, 10, rect, 80, 20, false, { left: 15, top: 0, right: 15, bottom: 0 })).toBeNull()
  })
})

describe('compareCells', () => {
  it('先行后列：行号优先于列号', () => {
    expect(compareCells({ col: 9, row: 0 }, { col: 0, row: 1 })).toBeLessThan(0)
    expect(compareCells({ col: 2, row: 1 }, { col: 5, row: 1 })).toBeLessThan(0)
    expect(compareCells({ col: 5, row: 1 }, { col: 2, row: 1 })).toBeGreaterThan(0)
    expect(compareCells({ col: 3, row: 2 }, { col: 3, row: 2 })).toBe(0)
  })
})

describe('rangeBetween', () => {
  it('同行：长度含两端（“Nov” 三格）', () => {
    expect(rangeBetween(80, { col: 5, row: 3 }, { col: 7, row: 3 }))
      .toEqual({ col: 5, row: 3, length: 3 })
  })

  it('参数顺序反过来结果一样', () => {
    expect(rangeBetween(80, { col: 7, row: 3 }, { col: 5, row: 3 }))
      .toEqual({ col: 5, row: 3, length: 3 })
  })

  it('跨行：每行占 cols 格（第 2 行 70 列 → 第 4 行 5 列 = 96 格）', () => {
    expect(rangeBetween(80, { col: 70, row: 2 }, { col: 5, row: 4 }))
      .toEqual({ col: 70, row: 2, length: 96 })
  })

  it('同一格：长度为 1', () => {
    expect(rangeBetween(80, { col: 4, row: 1 }, { col: 4, row: 1 }))
      .toEqual({ col: 4, row: 1, length: 1 })
  })
})
