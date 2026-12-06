import { beforeEach, describe, expect, it, vi } from 'vitest'
import { terminalWsUrl } from './client'

describe('terminalWsUrl', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('http 页面用 ws://，带上 cols/rows', () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', host: '10.0.0.6:8080' } })
    expect(terminalWsUrl('dev-1', 120, 40)).toBe(
      'ws://10.0.0.6:8080/api/v1/devices/dev-1/terminal?cols=120&rows=40',
    )
  })

  it('https 页面用 wss://，无尺寸时不带查询串', () => {
    vi.stubGlobal('window', { location: { protocol: 'https:', host: 'wakehub.example.com' } })
    expect(terminalWsUrl('dev-1')).toBe(
      'wss://wakehub.example.com/api/v1/devices/dev-1/terminal',
    )
  })

  it('设备 ID 做 URL 编码', () => {
    vi.stubGlobal('window', { location: { protocol: 'http:', host: 'localhost:8080' } })
    expect(terminalWsUrl('a/b c')).toBe(
      'ws://localhost:8080/api/v1/devices/a%2Fb%20c/terminal',
    )
  })
})
