// 扫描 store 的 loadRecent 反馈：loading 态 + 最近刷新时间。
// 零记录时点“查看最近扫描”没有任何可见变化，分不清是没点上还是真没有。
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { api } from '../api'
import { useScanStore } from './scan'
import type { ScanTask } from '../api/types'

vi.mock('../api', () => ({
  api: {
    listScans: vi.fn(),
  },
}))

const mockedApi = api as unknown as {
  listScans: ReturnType<typeof vi.fn>
}

function task(over: Partial<ScanTask> & { scan_id: string }): ScanTask {
  return {
    agent_id: 'a1',
    cidr: '192.168.1.0/24',
    status: 'completed',
    progress: { scanned: 10, total: 10, found: 1, failed: 0 },
    results: [],
    started_at: '2026-12-06T02:00:00Z',
    finished_at: '2026-12-06T02:01:00Z',
    duration_ms: 1000,
    error: '',
    ...over,
  }
}

describe('loadRecent 反馈', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('成功时 recent 更新、loading 回落、记下刷新时间', async () => {
    const store = useScanStore()
    mockedApi.listScans.mockResolvedValue({ items: [task({ scan_id: 's1' })], total: 1, page: 1, page_size: 20 })
    const before = new Date().toISOString()
    await store.loadRecent()
    expect(mockedApi.listScans).toHaveBeenCalledWith(1, 20)
    expect(store.recent).toHaveLength(1)
    expect(store.recent[0].scan_id).toBe('s1')
    expect(store.recentLoading).toBe(false)
    expect(store.error).toBe('')
    // 刷新时间是本次调用内产生的 ISO 时间串。
    expect(store.recentRefreshedAt).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}/)
    expect(store.recentRefreshedAt as string >= before).toBe(true)
  })

  it('请求进行中 recentLoading 为 true，结束后回落', async () => {
    const store = useScanStore()
    let release!: (v: unknown) => void
    mockedApi.listScans.mockImplementation(() => new Promise((resolve) => { release = resolve }))
    const p = store.loadRecent()
    expect(store.recentLoading).toBe(true)
    release({ items: [], total: 0, page: 1, page_size: 20 })
    await p
    expect(store.recentLoading).toBe(false)
    expect(store.recent).toHaveLength(0)
    expect(store.recentRefreshedAt).not.toBeNull()
  })

  it('并发调用只发一次请求', async () => {
    const store = useScanStore()
    mockedApi.listScans.mockImplementation(
      async () => new Promise((resolve) => {
        setTimeout(() => resolve({ items: [], total: 0, page: 1, page_size: 20 }), 20)
      }),
    )
    await Promise.all([store.loadRecent(), store.loadRecent()])
    expect(mockedApi.listScans).toHaveBeenCalledTimes(1)
    expect(store.recentLoading).toBe(false)
  })

  it('失败时 error 被设置、旧 recent 与刷新时间保留、loading 回落', async () => {
    const store = useScanStore()
    mockedApi.listScans.mockResolvedValue({ items: [task({ scan_id: 's1' })], total: 1, page: 1, page_size: 20 })
    await store.loadRecent()
    const refreshedAt = store.recentRefreshedAt
    expect(refreshedAt).not.toBeNull()

    mockedApi.listScans.mockRejectedValue(new Error('boom'))
    await expect(store.loadRecent()).resolves.toBeUndefined()
    expect(store.error).toBe('加载最近扫描失败')
    expect(store.recent).toHaveLength(1)
    expect(store.recentRefreshedAt).toBe(refreshedAt)
    expect(store.recentLoading).toBe(false)
  })
})
