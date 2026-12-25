import { describe, expect, it } from 'vitest'
import { setLocale } from '../locales'
import { KNOWN_ACTIONS } from '../stores/logs'
import { formatAuditAction } from './auditActions'

describe('formatAuditAction', () => {
  it('所有 KNOWN_ACTIONS 在中英文下都有非空且非原始 key 的翻译', () => {
    for (const loc of ['zh-CN', 'en-US'] as const) {
      setLocale(loc)
      for (const action of KNOWN_ACTIONS) {
        const label = formatAuditAction(action)
        expect(label, `${loc}:${action}`).toBeTruthy()
        expect(label, `${loc}:${action}`).not.toContain('[logs.actions.')
        expect(label, `${loc}:${action}`).not.toBe(action)
      }
    }
    setLocale('zh-CN')
  })

  it('未知动作码原样回退，空字符串返回空', () => {
    expect(formatAuditAction('future_unknown_action')).toBe('future_unknown_action')
    expect(formatAuditAction('')).toBe('')
  })
})
