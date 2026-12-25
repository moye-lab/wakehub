import { describe, expect, it } from 'vitest'
import { isKeyboardOpen, keyboardOpenHeight, resetPageScroll } from './visualViewport'

describe('isKeyboardOpen', () => {
  it('可视高度与布局高度一致时键盘未弹起', () => {
    expect(isKeyboardOpen(852, 852)).toBe(false)
  })

  it('URL 栏伸缩（约 50px）不误判为键盘', () => {
    expect(isKeyboardOpen(800, 852)).toBe(false)
  })

  it('可视高度少约 290px（iPhone 键盘）判定为弹起', () => {
    expect(isKeyboardOpen(562, 852)).toBe(true)
  })

  it('innerHeight 跟着键盘一起缩小时靠基线判定', () => {
    // 实测录屏：键盘已弹起但主栏/更多面板还在、页面整页平移，
    // 说明 innerHeight 与 visualViewport 一起缩小、差值不够阈值。
    expect(isKeyboardOpen(562, 562)).toBe(false)
    expect(isKeyboardOpen(562, 562, 120, 852)).toBe(true)
    expect(isKeyboardOpen(800, 800, 120, 852)).toBe(false)
  })
})

describe('resetPageScroll', () => {
  it('把 documentElement 与 body 的 scrollTop 都置 0', () => {
    const doc = { documentElement: { scrollTop: 76 }, body: { scrollTop: 76 } }
    resetPageScroll(doc)
    expect(doc.documentElement.scrollTop).toBe(0)
    expect(doc.body.scrollTop).toBe(0)
  })

  it('本来就是 0 时不动', () => {
    const doc = { documentElement: { scrollTop: 0 }, body: { scrollTop: 0 } }
    resetPageScroll(doc)
    expect(doc.documentElement.scrollTop).toBe(0)
    expect(doc.body.scrollTop).toBe(0)
  })
})
describe('keyboardOpenHeight', () => {
  it('可视高度减容器顶', () => {
    // iPhone 14 Pro：可视 562，容器顶 73（顶栏 58 + 内容上边距 15）
    expect(keyboardOpenHeight(562, 73)).toBe(489)
  })

  it('容器顶为负时按 0 算，避免按键栏被顶出可视区', () => {
    expect(keyboardOpenHeight(562, -40)).toBe(562)
  })

  it('保底高度，避免极端情况下终端被压扁', () => {
    expect(keyboardOpenHeight(300, 200)).toBe(240)
    expect(keyboardOpenHeight(300, 200, 200)).toBe(200)
  })
})
