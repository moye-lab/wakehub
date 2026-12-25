// 扫描 store 的 loadRecent 反馈：loading 态 + 最近刷新时间。
// 零记录时点“查看最近扫描”没有任何可见变化，分不清是没点上还是真没有。
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { api } from '../api'
import { useScanStore } from './scan'
import { ApiError, type ScanTask } from '../api/types'

vi.mock('../api', () => ({
  api: {
    listScans: vi.fn(),
    getScan: vi.fn(),
    importScan: vi.fn(),
  },
}))

const mockedApi = api as unknown as {
  listScans: ReturnType<typeof vi.fn>
  getScan: ReturnType<typeof vi.fn>
  importScan: ReturnType<typeof vi.fn>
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

describe('resumePollingIfRunning 与自定义名称导入', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('重新进入页面时自动恢复进行中任务的轮询', async () => {
    const store = useScanStore()
    store.recent = [task({ scan_id: 's-run', status: 'running' })]
    mockedApi.getScan.mockResolvedValue(task({ scan_id: 's-run', status: 'completed' }))
    await store.resumePollingIfRunning()
    expect(mockedApi.getScan).toHaveBeenCalledWith('s-run')
    expect(store.current?.scan_id).toBe('s-run')
    expect(store.current?.status).toBe('completed')
    store.stopPolling()
  })

  it('importSelected 透传自定义名称，留空则省略 name', async () => {
    const store = useScanStore()
    store.current = task({
      scan_id: 's-done',
      status: 'completed',
      results: [
        { ip: '192.168.1.10', mac: 'AA:BB:CC:00:00:10', vendor: '', exists: false, existing_device_id: null, agent_id: 'a1', subnet: '192.168.1.0/24', first_seen_at: '2026-12-06T02:00:00Z' },
        { ip: '192.168.1.11', mac: 'AA:BB:CC:00:00:11', vendor: '', exists: false, existing_device_id: null, agent_id: 'a1', subnet: '192.168.1.0/24', first_seen_at: '2026-12-06T02:00:00Z' },
      ],
    })
    store.selectAll(store.current.results)
    mockedApi.importScan.mockResolvedValue({ imported: 2, skipped: 0, results: [] })
    await store.importSelected({ 'AA:BB:CC:00:00:10': '  My NAS  ', 'AA:BB:CC:00:00:11': '   ' })
    expect(mockedApi.importScan).toHaveBeenCalledWith('s-done', [
      { ip: '192.168.1.10', mac: 'AA:BB:CC:00:00:10', name: 'My NAS' },
      { ip: '192.168.1.11', mac: 'AA:BB:CC:00:00:11' },
    ])
  })
})

describe('pollOnce 竞态守卫', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  function deferred<T>() {
    let resolve!: (v: T) => void
    let reject!: (e: unknown) => void
    const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
    return { promise, resolve, reject }
  }

  it('在途时并发 pollOnce 只发一次请求，完成后可再轮询', async () => {
    const store = useScanStore()
    store.current = task({ scan_id: 's1', status: 'running' })
    const d = deferred<ScanTask>()
    mockedApi.getScan.mockReturnValueOnce(d.promise)
    const p1 = store.pollOnce()
    const p2 = store.pollOnce()
    expect(mockedApi.getScan).toHaveBeenCalledTimes(1)
    d.resolve(task({ scan_id: 's1', status: 'running' }))
    await Promise.all([p1, p2])
    mockedApi.getScan.mockResolvedValue(task({ scan_id: 's1', status: 'completed' }))
    await store.pollOnce()
    expect(mockedApi.getScan).toHaveBeenCalledTimes(2)
    expect(store.current?.status).toBe('completed')
  })

  it('旧任务响应不得覆盖已切换的 current', async () => {
    const store = useScanStore()
    store.current = task({ scan_id: 's-old', status: 'running' })
    const d = deferred<ScanTask>()
    mockedApi.getScan.mockReturnValueOnce(d.promise)
    const p = store.pollOnce()
    store.current = task({ scan_id: 's-new', status: 'running' })
    d.resolve(task({ scan_id: 's-old', status: 'completed' }))
    await p
    expect(store.current?.scan_id).toBe('s-new')
    expect(store.current?.status).toBe('running')
  })

  it('响应 scan_id 与请求不一致时丢弃', async () => {
    const store = useScanStore()
    store.current = task({ scan_id: 's1', status: 'running' })
    mockedApi.getScan.mockResolvedValue(task({ scan_id: 's-other', status: 'completed' }))
    await store.pollOnce()
    expect(store.current?.scan_id).toBe('s1')
    expect(store.current?.status).toBe('running')
  })

  it('completed 后在途的 running 响应不得回退状态', async () => {
    const store = useScanStore()
    store.current = task({ scan_id: 's1', status: 'running' })
    const d = deferred<ScanTask>()
    mockedApi.getScan.mockReturnValueOnce(d.promise)
    const p = store.pollOnce()
    // 轮询在途期间取消/完成先落定。
    store.current = task({ scan_id: 's1', status: 'completed' })
    d.resolve(task({ scan_id: 's1', status: 'running' }))
    await p
    expect(store.current?.status).toBe('completed')
  })

  it('已 completed 时 pollOnce 拿到 running 也不回退', async () => {
    const store = useScanStore()
    store.current = task({ scan_id: 's1', status: 'completed' })
    mockedApi.getScan.mockResolvedValue(task({ scan_id: 's1', status: 'running' }))
    await store.pollOnce()
    expect(store.current?.status).toBe('completed')
  })

  it('旧任务的 404 不得清掉已切换的 current', async () => {
    const store = useScanStore()
    store.current = task({ scan_id: 's-old', status: 'running' })
    const d = deferred<ScanTask>()
    mockedApi.getScan.mockReturnValueOnce(d.promise)
    const p = store.pollOnce()
    store.current = task({ scan_id: 's-new', status: 'running' })
    d.reject(new ApiError('not found', 404, 404))
    await p
    expect(store.current?.scan_id).toBe('s-new')
  })

  it('同一 running 任务 404 仍清掉 current（任务已失效）', async () => {
    const store = useScanStore()
    store.current = task({ scan_id: 's1', status: 'running' })
    mockedApi.getScan.mockRejectedValue(new ApiError('not found', 404, 404))
    await store.pollOnce()
    expect(store.current).toBeNull()
  })
})
