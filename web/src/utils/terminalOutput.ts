// 终端输出的 WS 接收：base64 解码 + 安全写（纯函数，便于 Vitest 覆盖）。
//
// xterm 的 WriteBuffer 超约 50MB 待处理会 throw（未捕获异常会打断
// onmessage 循环）；atob 收到非法 base64 也会 throw。后端保证数据
// 合法，但前端仍要包住——输出洪泛时丢分块只影响显示，不能把会话
// 也拖垮。

/** base64 解码成字节（非法输入时 atob 抛错，调用方用 writeOutputChunk 包住）。 */
export function b64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64)
  const bytes = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
  return bytes
}

export type WriteOutputResult = 'ok' | 'decode-error' | 'write-error'

/**
 * 解码一帧输出并写进终端：解码失败静默丢弃（后端不会发非法数据，
 * 收到也只是脏帧）；写失败（xterm 写缓冲满了）返回 'write-error'，
 * 调用方提示用户“输出过多，已丢弃部分内容”。两种失败都不抛到外层。
 */
export function writeOutputChunk(
  write: (data: Uint8Array) => void,
  b64: string,
): WriteOutputResult {
  let bytes: Uint8Array
  try {
    bytes = b64ToBytes(b64)
  } catch {
    return 'decode-error'
  }
  try {
    write(bytes)
    return 'ok'
  } catch {
    return 'write-error'
  }
}
