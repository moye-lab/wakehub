// iOS Safari 键盘处理：纯函数，便于 Vitest 覆盖。
//
// 背景：iOS Safari 弹键盘时不改 layout viewport（window.innerHeight
// 不变、100dvh 不变），只缩小 visualViewport；键盘盖住页面底部，
// 终端的输入行与按键栏会被遮住。因此用 visualViewport 监听键盘，
// 键盘弹起时把终端容器高度改成“可视高度 - 容器顶”，输入焦点始
// 终可见；收起时恢复 CSS 高度。

/** 判定键盘是否弹起：可视高度比布局高度小超过阈值（URL 栏伸缩约 50px，键盘约 290px）。 */
export function isKeyboardOpen(
  visualViewportHeight: number,
  innerHeight: number,
  threshold = 120,
  baselineHeight = 0,
): boolean {
  // 新版 iOS Safari 弹键盘时 innerHeight 也会跟着缩小，只比两者会漏判：
  // 页面不缩高、手指拖动就变成整页平移。baseline 是无键盘时见过的最大
  // 可视高度，与它比同样超过阈值也算键盘弹起。
  const reference = Math.max(innerHeight, baselineHeight)
  return reference - visualViewportHeight > threshold
}

/**
 * 键盘弹起时终端容器的高度 = 可视高度 - 容器顶（可视坐标）。
 * 容器顶为负（页面被顶上去）时按 0 算，避免容器过高把按键栏
 * 顶出可视区；保底 minHeight，避免极端情况下终端被压扁。
 * 注意：调用前须先 resetPageScroll 把页面滚回顶部，否则容器顶
 * 里含 iOS 聚焦自动滚掉的距离，算出的高度比可视区多出那段，
 * 文档仍可滚、屏幕右缘仍出现页面滚动指示条。
 */
export function keyboardOpenHeight(
  visualViewportHeight: number,
  containerTop: number,
  minHeight = 240,
): number {
  return Math.max(visualViewportHeight - Math.max(containerTop, 0), minHeight)
}

/**
 * 弹键盘时把页面滚回顶部。iOS 聚焦输入框（xterm 的隐藏 textarea）
 * 时会自动滚页面（把输入框顶到键盘上方），滚过的距离会污染
 * getBoundingClientRect 量到的容器顶，按它算出的容器高度比可视区
 * 多出已滚的距离，文档仍可滚、屏幕右缘仍出现页面滚动指示条
 * （白色细条）。先滚回顶部再量，高度才正好贴合可视区。
 * 两个都置 0：标准模式下滚动元素是 documentElement，怪异模式是 body。
 */
export function resetPageScroll(doc: {
  documentElement: { scrollTop: number }
  body: { scrollTop: number }
}): void {
  doc.documentElement.scrollTop = 0
  doc.body.scrollTop = 0
}
