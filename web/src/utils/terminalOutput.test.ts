import { describe, expect, it } from 'vitest'
import { utf8ToB64 } from './terminalInput'
import { b64ToBytes, writeOutputChunk } from './terminalOutput'

describe('b64ToBytes', () => {
  it('往返一致：ASCII、中文、emoji', () => {
    const s = 'hello 中文 😀\n'
    expect(b64ToBytes(utf8ToB64(s))).toEqual(new TextEncoder().encode(s))
  })

  it('空串解出空数组', () => {
    expect(b64ToBytes('').length).toBe(0)
  })
})

describe('writeOutputChunk', () => {
  it('正常写入：返回 ok，字节正确', () => {
    const written: Uint8Array[] = []
    const result = writeOutputChunk((data) => { written.push(data) }, utf8ToB64('ls\n'))
    expect(result).toBe('ok')
    expect(written).toHaveLength(1)
    expect(new TextDecoder().decode(written[0])).toBe('ls\n')
  })

  it('term.write 抛错（输出洪泛、写缓冲满）时返回 write-error，不抛到外层', () => {
    const result = writeOutputChunk(() => { throw new Error('write buffer full') }, utf8ToB64('x'))
    expect(result).toBe('write-error')
  })

  it('非法 base64 返回 decode-error，不抛到外层', () => {
    const result = writeOutputChunk(() => { throw new Error('must not be called') }, '!!!not-base64!!!')
    expect(result).toBe('decode-error')
  })
})
