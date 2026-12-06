// 终端触摸拖动边界守卫：纯函数，便于 Vitest 覆盖。
//
// 背景：键盘弹起时可视区（约 560px）比布局区（852px）小；终端回滚到
// 顶/到底后手指再往外拖，iOS 会把手势交给可视区平移（offsetTop），
// 页面跟着晃、右缘出现页面指示条、顶栏滑出去。CSS 的
// overscroll-behavior: none 拦不住这一次平移——它是浏览器层的手势，
// 不是 CSS 滚动串联（c62bf9f 已验证无效）。守卫只在边界处拦：终端
// 还能滚时完全不动手，原生滚动不受影响；滚到头了再往外拖才
// preventDefault，页面不动。
//
// 边界用 xterm 的 buffer 状态判定，不读 DOM：.xterm-viewport 只是
// 外层容器（CSS 里虽写了 overflow-y: scroll，但装的内容不溢出、
// 本身不滚——89d0e4a 已证实直接改它的 scrollTop 是静默空操作，
// scrollHeight 恒等于 clientHeight）；真正滚动的是它里面的
// .xterm-scrollable-element（VS Code SmoothScrollableElement，滚动
// 位置存在 buffer 的 ydisp 里）。读 buffer 的 viewportY/length/
// rows 是纯内存取值，不触发布局，比读 scrollTop 更便宜。
// 内容短到不用滚时（totalLines <= visibleRows）顶和底同时命中，
// 任何方向都拦——正好：没内容可滚，拖动本来就只会带出页面平移。

/**
 * 手指纵向拖动是否该在终端回滚边界处拦住手势。
 * @param dy 本次 touchmove 的纵向位移（正 = 手指向下拖，负 = 手指向上拖）
 * @param viewportY buffer.active.viewportY（ydisp）：0 = 底部（最新输出），越大越靠上
 * @param totalLines buffer.active.length（回滚区总行数）
 * @param visibleRows term.rows（终端可见行数）
 */
export function shouldBlockEdgeDrag(
  dy: number,
  viewportY: number,
  totalLines: number,
  visibleRows: number,
): boolean {
  if (dy === 0) return false
  const maxY = Math.max(totalLines - visibleRows, 0)
  const atTop = viewportY >= maxY
  const atBottom = viewportY <= 0
  // 手指向下拖（dy > 0）是往回滚到顶；手指向上拖（dy < 0）是往下滚到底。
  if (dy > 0) return atTop
  return atBottom
}
