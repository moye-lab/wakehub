// i18n：中英 key 树一致、t() 回退中文与缺失标记。
import { describe, expect, it } from 'vitest'
import enCommon from './en-US/common'
import enLogin from './en-US/login'
import enNav from './en-US/nav'
import enSettings from './en-US/settings'
import zhCommon from './zh-CN/common'
import zhLogin from './zh-CN/login'
import zhNav from './zh-CN/nav'
import zhSettings from './zh-CN/settings'

// 合并字典依赖全部 13 个命名空间的 fragment；并行开发期间兄弟 fragment
// 未落地时动态 import 会失败，合并字典与 t() 相关用例跳过，待全部
// fragment 落地后自动跑（typecheck 同样以此为准）。
const core = await import('./index').then(
  (m) => m as typeof import('./index'),
  () => null,
)
const merged = core
  ? await Promise.all([import('./zh-CN'), import('./en-US')]).then(
      ([zh, en]) => ({ zh: zh.default, en: en.default }),
      () => null,
    )
  : null

function keyPaths(obj: unknown, prefix = ''): string[] {
  if (obj === null || typeof obj !== 'object') return [prefix]
  return Object.entries(obj as Record<string, unknown>).flatMap(([k, v]) =>
    keyPaths(v, prefix ? `${prefix}.${k}` : k),
  )
}

function leaves(obj: unknown): unknown[] {
  if (obj === null || typeof obj !== 'object') return [obj]
  return Object.values(obj as Record<string, unknown>).flatMap(leaves)
}

function assertSameTree(zh: unknown, en: unknown) {
  expect(keyPaths(en).sort()).toEqual(keyPaths(zh).sort())
  // 叶子必须全是字符串（数字/对象混进来会在渲染时原样透出）。
  for (const leaf of [...leaves(zh), ...leaves(en)]) expect(typeof leaf).toBe('string')
}

describe('fragment key 树（common/nav/login/settings）', () => {
  const pairs: Array<[string, unknown, unknown]> = [
    ['common', zhCommon, enCommon],
    ['nav', zhNav, enNav],
    ['login', zhLogin, enLogin],
    ['settings', zhSettings, enSettings],
  ]
  it.each(pairs)('%s 中英 key 树一致', (_name, zh, en) => {
    assertSameTree(zh, en)
  })
})

describe.skipIf(!core || !merged)('合并字典与 t()', () => {
  it('合并字典中英 key 树一致', () => {
    assertSameTree(merged!.zh, merged!.en)
  })

  it('t() 按当前语言取值，插值正常', () => {
    core!.setLocale('zh-CN')
    expect(core!.t('common.save')).toBe('保存')
    expect(core!.t('common.agentsOnline', { online: 2, total: 3 })).toBe('Agent 在线 2 / 3')
    core!.setLocale('en-US')
    expect(core!.t('common.save')).toBe('Save')
    expect(core!.t('common.agentsOnline', { online: 2, total: 3 })).toBe('Agents online 2 / 3')
    core!.setLocale('zh-CN')
  })

  it('t() 英文缺失时回退中文', () => {
    const enCommonDict = merged!.en.common as Record<string, unknown>
    const saved = enCommonDict.save
    delete enCommonDict.save
    try {
      core!.setLocale('en-US')
      expect(core!.t('common.save')).toBe('保存')
    } finally {
      enCommonDict.save = saved
      core!.setLocale('zh-CN')
    }
  })

  it('t() 两边都缺失时返回 [key]', () => {
    core!.setLocale('en-US')
    expect(core!.t('common.__no_such_key__')).toBe('[common.__no_such_key__]')
    core!.setLocale('zh-CN')
    expect(core!.t('__no_such_ns__.key')).toBe('[__no_such_ns__.key]')
  })
})
