import { beforeEach, describe, expect, it } from 'vitest'
import { setLocale } from '../locales'
import { formatViewportDebug, hasViewportDebug, parseTouchExperiment } from './touchExperiment'

describe('parseTouchExperiment', () => {
  it('?touch=a 解析为 A 方案', () => {
    expect(parseTouchExperiment('?touch=a')).toBe('a')
  })

  it('?touch=b 解析为 B 方案', () => {
    expect(parseTouchExperiment('?touch=b')).toBe('b')
  })

  it('无参数时为默认（null）', () => {
    expect(parseTouchExperiment('')).toBe(null)
    expect(parseTouchExperiment('?vv=1')).toBe(null)
  })

  it('非法值按无参数处理', () => {
    expect(parseTouchExperiment('?touch=c')).toBe(null)
    expect(parseTouchExperiment('?touch=none')).toBe(null)
  })

  it('与其他参数共存时仍能解析', () => {
    expect(parseTouchExperiment('?touch=b&vv=1')).toBe('b')
  })
})

describe('hasViewportDebug', () => {
  it('?vv=1 显示调试条', () => {
    expect(hasViewportDebug('?vv=1')).toBe(true)
  })

  it('?vv（无值）也显示', () => {
    expect(hasViewportDebug('?vv')).toBe(true)
  })

  it('无 vv 参数时不显示', () => {
    expect(hasViewportDebug('')).toBe(false)
    expect(hasViewportDebug('?touch=a')).toBe(false)
  })
})

describe('formatViewportDebug', () => {
  // 调试条文案走 t()：断言前固定回 zh-CN，不依赖环境默认语言。
  beforeEach(() => { setLocale('zh-CN') })

  it('键盘弹起 + A 方案', () => {
    expect(formatViewportDebug(12, 560, 852, true, 'a')).toBe('top=12 h=560 in=852 kb=开 touch=A')
  })

  it('键盘收起 + 默认方案', () => {
    expect(formatViewportDebug(0, 852, 852, false, null)).toBe('top=0 h=852 in=852 kb=关 touch=—')
  })

  it('B 方案 + offsetTop 取整', () => {
    expect(formatViewportDebug(12.6, 560.2, 852, true, 'b')).toBe('top=13 h=560 in=852 kb=开 touch=B')
  })
})
