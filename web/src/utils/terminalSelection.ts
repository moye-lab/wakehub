// 终端长按选词与选区换算：纯函数，便于 Vitest 覆盖。
// xterm 的 select(col, row, len) 用 buffer 坐标；行文本取自
// buffer.getLine(y).translateToString(true)（去尾部空白），列号须
// 经 charRangeToCellRange 按格宽换算——路径/命令/IP 等 ASCII 内容
// 字符下标与格子列相同；含宽字符（中文占两格）的行直接拿字符下标
// 当列号会偏左、少选，之前就是这么差一两列的。

const WORD_DELIMITERS = new Set([
  ' ', '\t',
  '"', "'", '`',
  ',', ';',
  '(', ')', '[', ']', '{', '}', '<', '>',
  '|', '\\',
])

export function isWordDelimiter(ch: string | undefined): boolean {
  if (ch === undefined) return true
  return WORD_DELIMITERS.has(ch)
}

export interface WordRange {
  /** 词在行内的起始列（0-based） */
  start: number
  /** 词长（字符数） */
  length: number
}

/**
 * 找出 line 中 col 所在位置的“词”范围。词 = 不含分隔符的最长连续
 * 串（路径、命令、IP、URL 都算一个词；空格与引号、括号等断开）。
 * 点在分隔符/空白上、或越界时返回 null，调用方回退到整行选择。
 */
export function findWordRange(line: string, col: number): WordRange | null {
  if (!line || col < 0 || col >= line.length) return null
  if (isWordDelimiter(line[col])) return null
  let start = col
  while (start > 0 && !isWordDelimiter(line[start - 1])) start--
  let end = col
  while (end < line.length && !isWordDelimiter(line[end])) end++
  return { start, length: end - start }
}

/** 读格子宽度用的行（IBufferLine 的子集，便于单测用假行）。 */
export interface CellWidthLine {
  /** 行内格子数。 */
  length: number
  /**
   * 取第 x 格。getWidth() 是格宽（宽字符首格为 2、占位格为 0，普通格
   * 为 1）；getChars() 是该格的全部字符（组合字符/ZWJ Emoji/VS16
   * 会把多个码点叠进同一格，xterm 6.0.0 的 IBufferCell 本身就提供
   * getChars()，此处为可选是为兼容只给宽度的旧假行）。
   */
  getCell(x: number): { getWidth(): number, getChars?(): string } | undefined
}

/**
 * 一格对应的字符长度（UTF-16 码元数）：优先用 getChars() 的实际长度
 * （组合格含多个码点，如 e+◌́ 为 2、ZWJ 家庭 Emoji 首格为 3）；
 * 无 getChars 时沿用代理对启发式（astral 字符 2、其余 1）。
 * 空单元格 getChars() 为 ''，但 translateToString 计一个空格，故兜底 1。
 */
function cellCharsLength(
  cell: { getChars?(): string } | undefined,
  text: string,
  charIdx: number,
): number {
  const chars = cell?.getChars?.()
  if (chars !== undefined) return chars.length || 1
  const code = text.charCodeAt(charIdx)
  return code >= 0xD800 && code <= 0xDBFF && charIdx + 1 < text.length ? 2 : 1
}

/**
 * 把字符下标的词区换算成格子列的选区：term.select(col, row, len)
 * 要的是 buffer 格子列，findWordRange 给的却是 JS 字符串下标。
 * 纯 ASCII 时两者相同；含宽字符（中文占两格、emoji 占两格）时字符
 * 下标比格子列小——差的正是前面宽字符多占的格子数，直接拿字符
 * 下标当列号，选区会偏左、少选。
 * 换算按行的实际格宽走：逐格累加，宽字符首格记它占的格数、占位格
 * （宽度 0）不对应任何字符；每格消耗的字符下标按该格的实际字符数
 * （cellCharsLength：组合字符/ZWJ Emoji/VS16 的一格含多个码点，
 * astral 平面字符占两个 UTF-16 码元、一个格子宽）。入参非法或换算
 * 不上时原样返回（退化为旧行为，不比以前差）。
 */
export function charRangeToCellRange(
  line: CellWidthLine | null | undefined,
  text: string,
  start: number,
  length: number,
): { col: number, length: number } {
  const fallback = { col: start, length }
  if (!line || !text || start < 0 || length <= 0 || start + length > text.length) return fallback
  const endChar = start + length - 1
  let cell = 0
  let charIdx = 0
  let startCell = -1
  let endCell = -1
  while (cell < line.length && charIdx <= endChar) {
    const cellObj = line.getCell(cell)
    const w = cellObj?.getWidth() ?? 1
    if (w <= 0) {
      cell++
      continue
    }
    const charStart = charIdx
    charIdx += cellCharsLength(cellObj, text, charIdx)
    if (charStart === start) startCell = cell
    if (charStart <= endChar && charIdx > endChar) endCell = cell + w - 1
    cell += w
  }
  if (startCell < 0 || endCell < 0) return fallback
  return { col: startCell, length: endCell - startCell + 1 }
}

/** buffer 坐标里的一个格子（0-based 列/行）。 */
export interface Cell {
  col: number
  row: number
}

/** 点换算用的矩形（getBoundingClientRect 的子集）。 */
export interface CellRect {
  left: number
  top: number
  width: number
  height: number
}

/**
 * 把格子列换算成 JS 字符串下标：handleLongPress 拿到的是 pointToCell
 * 给的格子列，findWordRange 要的却是字符串下标。纯 ASCII 时两者相同；
 * 含宽字符时格子列比字符下标大——差的正是前面宽字符多占的格子数，
 * 直接拿格子列当下标会选到隔壁词（2e7e4e6 只修了输出方向的
 * charRangeToCellRange，输入方向漏了这里）。
 * 换算按行的实际格宽反向走：宽字符首格对应它的字符下标，占位格
 * （宽度 0）点中也算点在该字符上；每格消耗的字符下标按该格的实际
 * 字符数（cellCharsLength：组合字符/ZWJ Emoji/VS16 的一格含多个码点，
 * astral 平面字符占两个 UTF-16 码元、一个格子宽）。入参非法或换算不上
 * 时原样返回格子列（退化为旧行为，不比以前差）；点在行尾空白格
 * 时返回 text.length，调用方 findWordRange 越界返回 null → 回退整行。
 */
export function cellColToCharIndex(
  line: CellWidthLine | null | undefined,
  text: string,
  cellCol: number,
): number {
  if (!line || !text || cellCol < 0) return cellCol
  let cell = 0
  let charIdx = 0
  let lastCharIdx = 0
  while (cell < line.length && charIdx < text.length) {
    const cellObj = line.getCell(cell)
    const w = cellObj?.getWidth() ?? 1
    if (w <= 0) {
      // 占位格属于上一个字符：点在宽字符的第二格也算点在该字符上。
      if (cell === cellCol) return lastCharIdx
      cell++
      continue
    }
    if (cellCol >= cell && cellCol < cell + w) return charIdx
    lastCharIdx = charIdx
    charIdx += cellCharsLength(cellObj, text, charIdx)
    cell += w
  }
  return text.length
}

/** pointToCell 用的内边距（xterm 自身换算会减掉 padding-left/top）。 */
export interface CellPadding {
  left: number
  top: number
  right: number
  bottom: number
}

export const NO_CELL_PADDING: CellPadding = { left: 0, top: 0, right: 0, bottom: 0 }

/**
 * 触点/鼠标点换算成终端格子（0-based 列/行），与 xterm.js 6.0.0 自身
 * 的选区坐标换算保持一致：SelectionService._getMouseBufferCoords →
 * MouseService.getCoords → Xo：列用 ceil((x + 半格) / 格宽)，行用
 * ceil(y / 格高)，再减 1 回 0-based。
 *
 * 旧版用 floor（格宽 = rect.width / cols），在词边界处会差一列，
 * 手指落在词尾边缘时误选相邻的单字词（实测：长按 “Nov 8” 一带只
 * 框住 “8” 一个字符）。
 *
 * 2026-12-06 修 F-05：xterm 换算会减掉 padding，格宽/格高按内容区
 * 算——旧版直接用原始 rect，元素带 padding 时最右列/最下列会差
 * 一格。padding 默认 0，与旧行为一致。
 *
 * clamp=false 时点在框外返回 null（长按初始点用）；clamp=true 时
 * 把点夹取到终端内（长按后拖动扩选时用，手指拖出框也继续扩选）。
 */
export function pointToCell(
  clientX: number,
  clientY: number,
  rect: CellRect,
  cols: number,
  rows: number,
  clamp = false,
  padding: CellPadding = NO_CELL_PADDING,
): Cell | null {
  if (!rect || rect.width <= 0 || rect.height <= 0 || cols <= 0 || rows <= 0) return null
  const contentW = rect.width - padding.left - padding.right
  const contentH = rect.height - padding.top - padding.bottom
  if (contentW <= 0 || contentH <= 0) return null
  const cellW = contentW / cols
  const cellH = contentH / rows
  const dx = clientX - rect.left - padding.left
  const dy = clientY - rect.top - padding.top
  if (!clamp && (dx < 0 || dy < 0 || dx >= contentW || dy >= contentH)) return null
  const col = Math.min(Math.max(Math.ceil((dx + cellW / 2) / cellW) - 1, 0), cols - 1)
  const row = Math.min(Math.max(Math.ceil(dy / cellH) - 1, 0), rows - 1)
  return { col, row }
}

/** 比较两个 buffer 格子（先行后列）：a 在 b 之前返回负数，相同返回 0。 */
export function compareCells(a: Cell, b: Cell): number {
  if (a.row !== b.row) return a.row - b.row
  return a.col - b.col
}

export interface SelectionRange {
  /** 选区起始列（0-based，buffer 坐标） */
  col: number
  /** 选区起始行（0-based，buffer 坐标） */
  row: number
  /** 选区格数，供 term.select(col, row, length) 用 */
  length: number
}

/**
 * 两个格子之间的选区：长度按 xterm 的选区模型算——每行占 cols 格，
 * length = cols * (endRow - startRow) + (endCol - startCol) + 1，
 * 与 SelectionModel 的 finalSelectionEnd 换算一致（起止含端点）。
 * 方向不限：拖到锚点另一侧时自动调换起止，a、b 谁前谁后都行。
 */
export function rangeBetween(cols: number, a: Cell, b: Cell): SelectionRange {
  const lo = compareCells(a, b) <= 0 ? a : b
  const hi = compareCells(a, b) <= 0 ? b : a
  return {
    col: lo.col,
    row: lo.row,
    length: cols * (hi.row - lo.row) + (hi.col - lo.col) + 1,
  }
}
