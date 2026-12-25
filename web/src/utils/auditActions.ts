import { t } from '../locales'

/** 将后端审计动作码（如 device_wake）转为当前语言的易读文案；未知动作码原样回退。 */
export function formatAuditAction(action: string): string {
  if (!action) return ''
  const key = `logs.actions.${action}`
  const translated = t(key)
  return translated === `[${key}]` ? action : translated
}
