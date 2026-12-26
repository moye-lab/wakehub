// 设备 store：列表（分页+搜索+筛选）、创建/更新/删除、
// 唤醒（sent ≠ booted，契约 §5.1）、批量唤醒、检测、睡眠。
import { defineStore } from 'pinia'
import { reactive, ref } from 'vue'
import { api } from '../api'
import { ApiError, type BatchWakeResult, type CheckResult, type Device, type Group, type Network, type WakeResult } from '../api/types'
import { t } from '../locales'

export interface RefreshAllOptions {
  /** 跳过短时间节流，强制执行检测（如手动点击“刷新状态”）。 */
  force?: boolean
  /** 刷新目标：page 仅检测当前页 items；all 检测全量 allItems（用于仪表盘）。 */
  target?: 'page' | 'all'
  /** 节流窗口毫秒数，默认 15s，避免频繁切页重复打爆探测。 */
  minIntervalMs?: number
}

export const useDevicesStore = defineStore('devices', () => {
  const items = ref<Device[]>([])
  const total = ref(0)
  const page = ref(1)
  const pageSize = ref(50)
  const loading = ref(false)
  const error = ref('')
  const q = ref('')
  const statusFilter = ref('')
  const agentFilter = ref('')
  const networkFilter = ref('')
  const groupFilter = ref('')
  const groups = ref<Group[]>([])
  const networks = ref<Network[]>([])
  /** 选择器与仪表盘快捷唤醒用全量设备：与分页列表 items 分离，DevicesView 的
   *  当前页/筛选不受影响。 */
  const allItems = ref<Device[]>([])
  const allLoading = ref(false)
  let loadAllPromise: Promise<void> | null = null
  /** 批量唤醒最近一次结果（供结果弹窗渲染 per-device 明细）。 */
  const lastBatch = ref<BatchWakeResult | null>(null)
  /** 正在执行动作（唤醒/睡眠）的设备：按钮显示“发送中…”。 */
  const busyIds = reactive(new Set<string>())
  /** 正在刷新状态（手动/自动检测）的设备：按钮显示“刷新中…”。 */
  const checkingIds = reactive(new Set<string>())
  /** 上次完成自动/手动全页刷新的时间戳，用于切页短时间节流。 */
  const lastRefreshedAt = ref<number>(0)

  async function load() {
    loading.value = true
    error.value = ''
    try {
      const data = await api.listDevices({
        q: q.value || undefined,
        status: statusFilter.value || undefined,
        agent_id: agentFilter.value || undefined,
        network_id: networkFilter.value || undefined,
        group_id: groupFilter.value || undefined,
        page: page.value,
        page_size: pageSize.value,
      })
      items.value = data.items
      total.value = data.total
      page.value = data.page
    } catch (e) {
      error.value = e instanceof ApiError ? e.message : t('devices.loadFailed')
    } finally {
      loading.value = false
    }
  }

  /** 分页拉取全部设备进 allItems。不带任何筛选，不碰 items/page/pageSize；
   *  并发调用合并为一次；失败只记警告、保留旧数据。 */
  async function loadAll(): Promise<void> {
    if (loadAllPromise) return loadAllPromise
    loadAllPromise = (async () => {
      allLoading.value = true
      try {
        const pageSizeAll = 50
        const collected: Device[] = []
        let pageNo = 1
        let totalCount = Number.POSITIVE_INFINITY
        while (collected.length < totalCount && pageNo <= 200) {
          const data = await api.listDevices({ page: pageNo, page_size: pageSizeAll })
          collected.push(...data.items)
          totalCount = data.total
          if (data.items.length < pageSizeAll) break
          pageNo += 1
        }
        allItems.value = collected
      } catch (e) {
        console.warn('加载全部设备失败：', e instanceof ApiError ? e.message : e)
      } finally {
        allLoading.value = false
      }
    })()
    try {
      await loadAllPromise
    } finally {
      loadAllPromise = null
    }
  }

  const loadForSelector = loadAll

  async function loadGroups() {
    try {
      groups.value = await api.listGroups()
    } catch (e) {
      console.warn('加载分组失败：', e instanceof ApiError ? e.message : e)
    }
  }

  async function createGroup(name: string, description = ''): Promise<Group> {
    const created = await api.createGroup(name, description)
    groups.value = [...groups.value, created]
    return created
  }

  async function loadNetworks() {
    try {
      networks.value = await api.listNetworks()
    } catch (e) {
      console.warn('加载网络失败：', e instanceof ApiError ? e.message : e)
    }
  }

  function networkById(id: string) {
    return networks.value.find((n) => n.id === id)
  }

  function groupById(id: string) {
    return groups.value.find((g) => g.id === id)
  }

  function patchDeviceInList(list: Device[], id: string, patch: Partial<Device>) {
    const idx = list.findIndex((d) => d.id === id)
    if (idx >= 0) {
      list[idx] = { ...list[idx], ...patch }
    }
  }

  async function create(body: Record<string, unknown>): Promise<{ warnings: string[] }> {
    const { data, warnings } = await api.createDevice(body)
    items.value.unshift(data)
    allItems.value.unshift(data)
    total.value += 1
    return { warnings: warnings.map((w) => w.message) }
  }

  async function update(id: string, body: Record<string, unknown>): Promise<{ warnings: string[] }> {
    const { data, warnings } = await api.updateDevice(id, body)
    patchDeviceInList(items.value, id, data)
    patchDeviceInList(allItems.value, id, data)
    return { warnings: warnings.map((w) => w.message) }
  }

  async function remove(id: string) {
    await api.deleteDevice(id)
    items.value = items.value.filter((d) => d.id !== id)
    allItems.value = allItems.value.filter((d) => d.id !== id)
    total.value = Math.max(0, total.value - 1)
  }

  async function wake(id: string, verify: boolean): Promise<WakeResult> {
    busyIds.add(id)
    try {
      const res = await api.wakeDevice(id, verify)
      if (verify && res.boot_status === 'online') {
        const patch: Partial<Device> = { status: 'online', last_checked_at: new Date().toISOString(), last_status_error: '' }
        patchDeviceInList(items.value, id, patch)
        patchDeviceInList(allItems.value, id, patch)
      }
      return res
    } finally {
      busyIds.delete(id)
    }
  }

  async function batchWake(ids: string[], verify: boolean): Promise<BatchWakeResult> {
    const res = await api.batchWake(ids, verify)
    lastBatch.value = res
    if (verify) {
      const now = new Date().toISOString()
      for (const r of res.results) {
        if (r.boot_status === 'online') {
          const patch: Partial<Device> = { status: 'online', last_checked_at: now, last_status_error: '' }
          patchDeviceInList(items.value, r.device_id, patch)
          patchDeviceInList(allItems.value, r.device_id, patch)
        }
      }
    }
    return res
  }

  async function check(id: string, auto = false): Promise<CheckResult> {
    checkingIds.add(id)
    try {
      const res = await api.checkDevice(id, auto)
      if (res.state !== 'checking') {
        const patch: Partial<Device> = {
          status: res.state,
          last_checked_at: res.checked_at,
          last_status_error: res.error_reason,
        }
        patchDeviceInList(items.value, id, patch)
        patchDeviceInList(allItems.value, id, patch)
      }
      return res
    } finally {
      checkingIds.delete(id)
    }
  }

  /** 页面刷新即最新（V-N2）：自动检测已启用设备，逐行更新状态，带短时间节流避免切页高频探测。 */
  const refreshingAll = ref(false)
  async function refreshAll(options: RefreshAllOptions = {}): Promise<number> {
    if (refreshingAll.value) return 0
    const minInterval = options.minIntervalMs ?? 0
    if (!options.force && minInterval > 0 && Date.now() - lastRefreshedAt.value < minInterval) {
      return 0
    }
    refreshingAll.value = true
    try {
      const source = options.target === 'all' ? allItems.value : items.value
      const queue = source.filter((d) => d.enabled !== false)
      let n = 0
      const workers = Array.from({ length: Math.min(5, queue.length) }, async () => {
        while (queue.length > 0) {
          const d = queue.shift()!
          n += 1
          try {
            await check(d.id, true)
          } catch {
            /* ignore */
          }
        }
      })
      await Promise.all(workers)
      if (n > 0) lastRefreshedAt.value = Date.now()
      return n
    } finally {
      refreshingAll.value = false
    }
  }

  /** 单台唤醒后短时间自动跟踪上线（不阻塞按钮）：按 4s / 10s / 20s 轮询，上线即停。
   *  返回取消函数，供组件卸载时清理定时器。 */
  const wakeTrackTimers = new Map<string, ReturnType<typeof setTimeout>[]>()
  function cancelWakeTracking(id?: string) {
    if (id) {
      const timers = wakeTrackTimers.get(id)
      if (timers) {
        timers.forEach((tId) => globalThis.clearTimeout(tId))
        wakeTrackTimers.delete(id)
      }
      return
    }
    for (const timers of wakeTrackTimers.values()) {
      timers.forEach((tId) => globalThis.clearTimeout(tId))
    }
    wakeTrackTimers.clear()
  }

  function trackWakeStatus(id: string, onOnline?: () => void): () => void {
    cancelWakeTracking(id)
    let stopped = false
    const delays = [4000, 10000, 20000]
    const timers: ReturnType<typeof setTimeout>[] = []
    for (const delay of delays) {
      const timerId = globalThis.setTimeout(async () => {
        if (stopped) return
        try {
          const res = await check(id, true)
          if (res.state === 'online' && !stopped) {
            stopped = true
            cancelWakeTracking(id)
            onOnline?.()
          }
        } catch {
          /* ignore */
        }
      }, delay)
      timers.push(timerId)
    }
    wakeTrackTimers.set(id, timers)
    return () => {
      stopped = true
      cancelWakeTracking(id)
    }
  }

  async function sleep(id: string, action: 'shutdown' | 'sleep' | 'hibernate') {
    busyIds.add(id)
    try {
      await api.sleepDevice(id, action)
    } finally {
      busyIds.delete(id)
    }
  }

  function fieldError(err: unknown, field: string): string | undefined {
    if (err instanceof ApiError) return err.fieldError(field)
    return undefined
  }

  return {
    items, total, page, pageSize, loading, error, q, statusFilter, agentFilter, networkFilter, groupFilter,
    groups, networks, allItems, allLoading, lastBatch, busyIds, checkingIds, refreshingAll, lastRefreshedAt,
    load, loadAll, loadForSelector, loadGroups, createGroup, loadNetworks, networkById, groupById,
    create, update, remove, wake, batchWake, check, refreshAll, trackWakeStatus, cancelWakeTracking, sleep, fieldError,
  }
})
