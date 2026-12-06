import { describe, expect, it } from 'vitest'
import { shouldBlockEdgeDrag } from './terminalEdgeGuard'

// viewportY（ydisp）：0 = 底部（最新输出），越大越靠上；
// 顶 = totalLines - visibleRows。totalLines = 100、visibleRows = 20 时顶为 80。
describe('shouldBlockEdgeDrag', () => {
  it('手指向下拖、已到顶 → 拦', () => {
    expect(shouldBlockEdgeDrag(20, 80, 100, 20)).toBe(true)
  })

  it('手指向下拖、中间还能滚 → 不拦', () => {
    expect(shouldBlockEdgeDrag(20, 40, 100, 20)).toBe(false)
  })

  it('手指向上拖、已到底 → 拦', () => {
    expect(shouldBlockEdgeDrag(-20, 0, 100, 20)).toBe(true)
  })

  it('手指向上拖、中间还能滚 → 不拦', () => {
    expect(shouldBlockEdgeDrag(-20, 40, 100, 20)).toBe(false)
  })

  it('无纵向位移 → 不拦', () => {
    expect(shouldBlockEdgeDrag(0, 80, 100, 20)).toBe(false)
  })

  it('内容短到不用滚（总行数 <= 可见行数）→ 两个方向都拦', () => {
    expect(shouldBlockEdgeDrag(20, 0, 15, 20)).toBe(true)
    expect(shouldBlockEdgeDrag(-20, 0, 15, 20)).toBe(true)
  })

  it('方向与边界不匹配时不拦（向下拖到底部、向上拖到顶部）', () => {
    expect(shouldBlockEdgeDrag(20, 0, 100, 20)).toBe(false)
    expect(shouldBlockEdgeDrag(-20, 80, 100, 20)).toBe(false)
  })
})
