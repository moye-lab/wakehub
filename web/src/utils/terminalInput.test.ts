import { describe, expect, it } from 'vitest'
import { chunkInput, INPUT_CHUNK_BYTES, sendInputChunks, utf8ToB64 } from './terminalInput'
import { b64ToBytes } from './terminalOutput'

const utf8Bytes = (s: string): number => new TextEncoder().encode(s).length
const b64ToUtf8 = (b64: string): string => new TextDecoder().decode(b64ToBytes(b64))

/** 断言分片里没有被拆开的代理对（孤立代理项编不进 UTF-8，TextEncoder 会换成 U+FFFD）。 */
function assertNoLoneSurrogate(chunk: string): void {
  for (const ch of chunk) {
    const cp = ch.codePointAt(0) ?? 0
    expect(cp < 0xD800 || cp > 0xDFFF).toBe(true)
  }
}

describe('utf8ToB64', () => {
  it('已知值：ASCII 与中文', () => {
    expect(utf8ToB64('A')).toBe('QQ==')
    expect(utf8ToB64('中文')).toBe('5Lit5paH')
  })

  it('100KB 文本往返一致（旧版逐字节拼串在这里会很慢）', () => {
    const s = '中文 test 😀\n'.repeat(8000)
    expect(b64ToUtf8(utf8ToB64(s))).toBe(s)
  })
})

describe('chunkInput', () => {
  it('小输入不分片', () => {
    expect(chunkInput('hello')).toEqual(['hello'])
    expect(chunkInput('')).toEqual([])
  })

  it('100KB ASCII 粘贴：每片不超过 32KB，拼接等于原文', () => {
    const s = 'a'.repeat(100 * 1024)
    const chunks = chunkInput(s)
    expect(chunks.length).toBeGreaterThan(1)
    for (const c of chunks) expect(utf8Bytes(c)).toBeLessThanOrEqual(INPUT_CHUNK_BYTES)
    expect(chunks.join('')).toBe(s)
  })

  it('中文粘贴：按码点切，不拆字符，拼接等于原文', () => {
    const s = '中文 test\n'.repeat(8000)
    const chunks = chunkInput(s)
    expect(chunks.length).toBeGreaterThan(1)
    for (const c of chunks) {
      expect(utf8Bytes(c)).toBeLessThanOrEqual(INPUT_CHUNK_BYTES)
      assertNoLoneSurrogate(c)
    }
    expect(chunks.join('')).toBe(s)
  })

  it('emoji 粘贴：代理对整体进同一片', () => {
    const s = '😀'.repeat(20000)
    const chunks = chunkInput(s)
    expect(chunks.length).toBeGreaterThan(1)
    for (const c of chunks) {
      expect(utf8Bytes(c)).toBeLessThanOrEqual(INPUT_CHUNK_BYTES)
      assertNoLoneSurrogate(c)
      expect(c.length % 2).toBe(0)
    }
    expect(chunks.join('')).toBe(s)
  })

  it('每片包成 WS input 帧后仍小于后端 64KB 读上限', () => {
    const s = '中😀a'.repeat(30000)
    for (const c of chunkInput(s)) {
      const frame = JSON.stringify({ type: 'input', data: utf8ToB64(c) })
      expect(frame.length).toBeLessThan(65536)
    }
  })
})

describe('sendInputChunks', () => {
  it('100KB 文本走 mock WebSocket：多条发送、解码拼接等于原文', () => {
    const s = 'config line\n'.repeat(9000)
    const frames: string[] = []
    sendInputChunks((chunk) => frames.push(utf8ToB64(chunk)), s)
    expect(frames.length).toBeGreaterThan(1)
    expect(frames.map((f) => b64ToUtf8(f)).join('')).toBe(s)
  })

  it('小输入只发一条', () => {
    const sent: string[] = []
    sendInputChunks((chunk) => sent.push(chunk), 'ls\n')
    expect(sent).toEqual(['ls\n'])
  })
})
