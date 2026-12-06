// 终端输入的 WS 发送：分片 + base64 编解码（纯函数，便于 Vitest 覆盖）。
//
// 后端读上限 maxWSMessageBytes=64KB（internal/terminal/terminal.go）：
// 单条 input 消息超限后 ReadMessage 报错、会话直接结束。粘贴大段
// 脚本/配置/日志时必须分片——32KB UTF-8 一片，base64 后约 43.7KB，
// 加 JSON 外壳仍远小于 64KB。分片按码点切，绝不拆开代理对（surrogate
// pair）；每片独立 base64，服务端逐条解码后顺序写 stdin，拼接结果
// 与原文一致。

/** 单片输入的 UTF-8 字节上限：32KB（base64 后约 43.7KB < 64KB 读上限）。 */
export const INPUT_CHUNK_BYTES = 32768

/**
 * UTF-8 编码后转 base64。旧版逐字节 `bin += String.fromCharCode(b)`
 * 拼串：100KB 文本要拼 10 万次，慢；这里按 0x8000 字节一段拼
 * （String.fromCharCode 展开参数有栈上限，整段一次展开会爆栈）。
 */
export function utf8ToB64(s: string): string {
  const bytes = new TextEncoder().encode(s)
  let bin = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  }
  return btoa(bin)
}

function utf8ByteLengthOfCodePoint(cp: number): number {
  if (cp < 0x80) return 1
  if (cp < 0x800) return 2
  if (cp < 0x10000) return 3
  return 4
}

/**
 * 把输入按 UTF-8 字节数切成每片不超过 maxBytes 的子串：按码点走，
 * 代理对（astral 字符，如 emoji）整体进同一片；单码点最大 4 字节，
 * 不可能一码点就超限。空串返回 []（不发空帧，服务端本来就跳过空数据）。
 */
export function chunkInput(seq: string, maxBytes: number = INPUT_CHUNK_BYTES): string[] {
  if (!seq) return []
  const chunks: string[] = []
  let start = 0
  let bytes = 0
  let i = 0
  while (i < seq.length) {
    const cp = seq.codePointAt(i) ?? 0
    const size = utf8ByteLengthOfCodePoint(cp)
    const width = cp > 0xffff ? 2 : 1
    if (bytes + size > maxBytes && i > start) {
      chunks.push(seq.slice(start, i))
      start = i
      bytes = 0
    }
    bytes += size
    i += width
  }
  if (start < seq.length) chunks.push(seq.slice(start))
  return chunks
}

/**
 * 分片发送：send 是单条发送（组件里是往 WS 发 input 帧）。小输入
 * 只发一条，与旧行为一致；大输入逐片发，顺序不变。
 */
export function sendInputChunks(
  send: (chunk: string) => void,
  seq: string,
  maxBytes: number = INPUT_CHUNK_BYTES,
): void {
  for (const chunk of chunkInput(seq, maxBytes)) send(chunk)
}
