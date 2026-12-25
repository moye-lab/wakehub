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

// ---- 占位符对齐与 t() 静态调用检查 ----
// 防两类 bug：①中英模板占位符不一致（一种语言渲染出 {x} 原样）；
// ②调用方传错参数名，如模板是 {name}{state}{detail} 却传 {status}，
// 运行时 interpolate 只会把 {state}{detail} 原样透出，肉眼难发现。
// 扫描是简化版静态分析：只认 t('ns.key') / t('ns.key', { ...字面量... })，
// 参数为变量、展开（...x）或计算键时判为不可静态验证而跳过，不误报；
// 值里含正则字面量且带花括号的极端写法不在覆盖内（现有代码无此写法）。

function flattenMessages(obj: unknown, prefix = '', out = new Map<string, string>()): Map<string, string> {
  if (typeof obj === 'string') {
    out.set(prefix, obj)
    return out
  }
  if (obj !== null && typeof obj === 'object') {
    for (const [k, v] of Object.entries(obj as Record<string, unknown>)) {
      flattenMessages(v, prefix ? `${prefix}.${k}` : k, out)
    }
  }
  return out
}

function placeholders(template: string): Set<string> {
  return new Set([...template.matchAll(/\{(\w+)\}/g)].map((m) => m[1]))
}

function missingParams(template: string, params: string[]): string[] {
  const provided = new Set(params)
  return [...placeholders(template)].filter((p) => !provided.has(p)).sort()
}

function skipWsAndComments(src: string, i: number): number {
  for (;;) {
    while (i < src.length && /\s/.test(src[i])) i++
    if (src.startsWith('//', i)) {
      const nl = src.indexOf('\n', i)
      i = nl === -1 ? src.length : nl + 1
    } else if (src.startsWith('/*', i)) {
      const end = src.indexOf('*/', i + 2)
      i = end === -1 ? src.length : end + 2
    } else {
      return i
    }
  }
}

function skipQuoted(src: string, i: number): number {
  const quote = src[i]
  i++
  while (i < src.length) {
    if (src[i] === '\\') i += 2
    else if (src[i] === quote) return i + 1
    else i++
  }
  return i
}

function skipTemplate(src: string, i: number): number {
  i++ // 开头反引号
  while (i < src.length) {
    if (src[i] === '\\') {
      i += 2
    } else if (src[i] === '`') {
      return i + 1
    } else if (src.startsWith('${', i)) {
      // 插值表达式：花括号配平，内部字符串/模板整体跳过。
      let depth = 1
      i += 2
      while (i < src.length && depth > 0) {
        const c = src[i]
        if (c === "'" || c === '"') i = skipQuoted(src, i)
        else if (c === '`') i = skipTemplate(src, i)
        else if (src.startsWith('//', i) || src.startsWith('/*', i)) i = skipWsAndComments(src, i)
        else {
          if (c === '{') depth++
          else if (c === '}') depth--
          i++
        }
      }
    } else {
      i++
    }
  }
  return i
}

/** 从值表达式起点扫到顶层 ',' 或对象收尾 '}'（不消费分隔符）。 */
function skipValue(src: string, i: number): number {
  let depth = 0
  while (i < src.length) {
    const c = src[i]
    if (c === "'" || c === '"') {
      i = skipQuoted(src, i)
    } else if (c === '`') {
      i = skipTemplate(src, i)
    } else if (src.startsWith('//', i) || src.startsWith('/*', i)) {
      i = skipWsAndComments(src, i)
    } else if (c === '(' || c === '[' || c === '{') {
      depth++
      i++
    } else if (c === ')' || c === ']') {
      if (depth === 0) return i
      depth--
      i++
    } else if (c === '}') {
      if (depth === 0) return i
      depth--
      i++
    } else if (c === ',' && depth === 0) {
      return i
    } else {
      i++
    }
  }
  return i
}

/** 解析对象字面量顶层键名；展开/计算键返回 null（不可静态验证）。 */
function parseObjectKeys(src: string, i: number): string[] | null {
  const keys: string[] = []
  let unverifiable = false
  i++ // '{'
  for (;;) {
    i = skipWsAndComments(src, i)
    if (i >= src.length) return null
    if (src[i] === '}') return unverifiable ? null : keys
    if (src.startsWith('...', i)) {
      unverifiable = true
      i = skipValue(src, i + 3)
    } else if (src[i] === '[') {
      unverifiable = true
      i = skipValue(src, i)
      i = skipWsAndComments(src, i)
      if (src[i] === ':') i = skipValue(src, i + 1)
    } else if (src[i] === "'" || src[i] === '"') {
      const end = skipQuoted(src, i)
      keys.push(src.slice(i + 1, end - 1))
      i = skipWsAndComments(src, end)
      if (src[i] === ':') i = skipValue(src, i + 1)
    } else {
      const m = /^[A-Za-z_$][\w$]*/.exec(src.slice(i))
      if (!m) return null
      keys.push(m[0])
      i = skipWsAndComments(src, i + m[0].length)
      // ':' 后是值；',' / '}' 是简写 { name }，键名已记下。
      if (src[i] === ':') i = skipValue(src, i + 1)
    }
    i = skipWsAndComments(src, i)
    if (src[i] === ',') {
      i++
    } else if (src[i] === '}') {
      return unverifiable ? null : keys
    } else {
      return null
    }
  }
}

interface StaticTCall {
  key: string
  /** 字面量参数键名；null = 参数非字面量对象，不可静态验证。 */
  params: string[] | null
  line: number
}

function findStaticTCalls(src: string): StaticTCall[] {
  const calls: StaticTCall[] = []
  const re = /\bt\(\s*(['"])([\w]+(?:\.[\w]+)+)\1/g
  let m: RegExpExecArray | null
  while ((m = re.exec(src)) !== null) {
    if (m.index > 0 && src[m.index - 1] === '.') continue // obj.t(...) 不是 i18n 的 t
    const line = src.slice(0, m.index).split('\n').length
    let i = skipWsAndComments(src, m.index + m[0].length)
    let params: string[] | null = null
    if (src[i] === ')') {
      params = []
    } else if (src[i] === ',') {
      i = skipWsAndComments(src, i + 1)
      params = src[i] === '{' ? parseObjectKeys(src, i) : null
    }
    calls.push({ key: m[2], params, line })
  }
  return calls
}

const sourceFiles = import.meta.glob('../**/*.{ts,vue}', {
  query: '?raw',
  import: 'default',
  eager: true,
}) as Record<string, string>

describe('t() 静态扫描器自检（checkResult 类 bug 必须被抓）', () => {
  it('传 {status} 而模板要 {name}{state}{detail} 时判定缺参', () => {
    const calls = findStaticTCalls("ui.toast(t('devices.checkResult', { status: res.state }))")
    expect(calls).toHaveLength(1)
    expect(calls[0].params).toEqual(['status'])
    expect(missingParams('{name} 检测结果：{state}（{detail}）', calls[0].params!)).toEqual([
      'detail',
      'name',
      'state',
    ])
  })

  it('简写、多行、嵌套调用与模板字符串值都能解析出键名', () => {
    const src = [
      "t('devices.checkResult', {",
      '  name,',
      '  state: statusLabel(res.state),',
      '  detail: res.error_reason || `${res.latency_ms}ms`,',
      '})',
    ].join('\n')
    const calls = findStaticTCalls(src)
    expect(calls[0].params).toEqual(['name', 'state', 'detail'])
    expect(missingParams('{name} {state} {detail}', calls[0].params!)).toEqual([])
  })

  it('无参调用 params 为空；展开/变量参数不可验证（null，不误报）', () => {
    expect(findStaticTCalls("t('common.save')")[0].params).toEqual([])
    expect(findStaticTCalls("t('common.agentsOnline', { ...counts })")[0].params).toBeNull()
    expect(findStaticTCalls("t('common.agentsOnline', counts)")[0].params).toBeNull()
  })
})

describe.skipIf(!merged)('占位符对齐与 t() 调用传参', () => {
  it('中英每键占位符集合一致', () => {
    const zh = flattenMessages(merged!.zh)
    const en = flattenMessages(merged!.en)
    const mismatches: string[] = []
    for (const [key, template] of zh) {
      const enTemplate = en.get(key)
      if (enTemplate === undefined) continue // key 树一致由上面的用例负责
      const a = [...placeholders(template)].sort()
      const b = [...placeholders(enTemplate)].sort()
      if (a.join(',') !== b.join(',')) {
        mismatches.push(`${key}: zh {${a.join('}{')}} vs en {${b.join('}{')}}`)
      }
    }
    expect(mismatches).toEqual([])
  })

  it('源码中 t() 静态调用的键存在且传参覆盖全部占位符', () => {
    const zh = flattenMessages(merged!.zh)
    const problems: string[] = []
    let checked = 0
    for (const [path, src] of Object.entries(sourceFiles)) {
      if (/\.test\.ts$/.test(path)) continue
      for (const call of findStaticTCalls(src)) {
        const template = zh.get(call.key)
        if (template === undefined) {
          problems.push(`${path}:${call.line} t('${call.key}') 字典无此键`)
          continue
        }
        if (call.params === null) continue
        checked++
        const missing = missingParams(template, call.params)
        if (missing.length > 0) {
          problems.push(
            `${path}:${call.line} t('${call.key}', { ${call.params.join(', ')} }) 缺占位符参数 {${missing.join('}{')}}`,
          )
        }
      }
    }
    // 扫描确实覆盖了源码（防 glob 失效时空跑假绿）。
    expect(checked).toBeGreaterThan(100)
    expect(problems).toEqual([])
  })
})
