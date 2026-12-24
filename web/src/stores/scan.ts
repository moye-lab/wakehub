// 扫描 store：异步任务（202 + scan_id）→ 1s 轮询进度 → 取消 →
// 导入（逐条 best-effort，契约 §7.3）。进行中不返回部分结果，
// 轮询到 404 即视为任务已失效（服务端重启后内存任务丢失）。
import { defineStore } from 'pinia'
import { reactive, ref } from 'vue'
import { api } from '../api'
import { ApiError, type DiscoveredDevice, type ScanImportResult, type ScanTask } from '../api/types'
import { t } from '../locales'

export const useScanStore = defineStore('scan', () => {
  const current = ref<ScanTask | null>(null)
  const recent = ref<ScanTask[]>([])
  const error = ref('')
  const recentLoading = ref(false)
  const recentRefreshedAt = ref<string | null>(null)
  const starting = ref(false)
  const importing = ref(false)
  const selected = reactive(new Set<string>())
  const lastImport = ref<ScanImportResult | null>(null)
  let pollTimer: number | null = null
  // 轮询在途守卫：上一轮 getScan 未回来时 interval 触发的 pollOnce 直接
  // 跳过，避免并发请求乱序返回、旧响应盖掉新状态。
  let pollInFlight = false

  function stopPolling() {
    if (pollTimer !== null) {
      window.clearInterval(pollTimer)
      pollTimer = null
    }
  }

  async function pollOnce() {
    if (!current.value || pollInFlight) return
    // 身份快照：响应回来时 current 可能已被 open/start/cancel 换掉或
    // 推进到终态，旧响应一律不得覆盖（更不得把 completed 回退成 running）。
    const scanId = current.value.scan_id
    const wasRunning = current.value.status === 'running'
    pollInFlight = true
    try {
      const task = await api.getScan(scanId)
      if (current.value?.scan_id !== scanId || task.scan_id !== scanId) return
      if (wasRunning && current.value.status !== 'running') return
      if (current.value.status !== 'running' && task.status === 'running') return
      current.value = task
      if (task.status !== 'running') stopPolling()
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) {
        // 同样只认同一任务：旧任务的 404 不得清掉已切换到的新 current，
        // 已到终态的 current 也不因在途轮询的 404 被清掉。
        if (current.value?.scan_id !== scanId) return
        if (wasRunning && current.value.status !== 'running') return
        stopPolling()
        current.value = null
      }
    } finally {
      pollInFlight = false
    }
  }

  function startPolling() {
    stopPolling()
    pollTimer = window.setInterval(() => void pollOnce(), 1000)
  }

  /** 重新进入扫描页时自动恢复进行中的扫描轮询：优先恢复 current，
   *  若 current 为空但最近列表里存在 running 任务则自动打开并恢复轮询。 */
  async function resumePollingIfRunning() {
    if (current.value?.status === 'running') {
      await pollOnce()
      if (current.value?.status === 'running') startPolling()
      return
    }
    if (!current.value) {
      const running = recent.value.find((item) => item.status === 'running')
      if (running) {
        try {
          await open(running.scan_id)
        } catch {
          /* ignore */
        }
      }
    }
  }

  async function start(agent_id: string, cidr: string) {
    starting.value = true
    try {
      const created = await api.createScan(agent_id, cidr)
      current.value = await api.getScan(created.scan_id)
      selected.clear()
      lastImport.value = null
      startPolling()
      return current.value
    } finally {
      starting.value = false
    }
  }

  async function cancel() {
    if (!current.value || current.value.status !== 'running') return
    current.value = await api.cancelScan(current.value.scan_id)
    stopPolling()
  }

  async function loadRecent() {
    if (recentLoading.value) return
    recentLoading.value = true
    error.value = ''
    try {
      const data = await api.listScans(1, 20)
      recent.value = data.items
      recentRefreshedAt.value = new Date().toISOString()
    } catch (e) {
      error.value = e instanceof ApiError ? e.message : t('scan.loadRecentFailed')
    } finally {
      recentLoading.value = false
    }
  }

  async function open(scan_id: string) {
    current.value = await api.getScan(scan_id)
    selected.clear()
    lastImport.value = null
    if (current.value.status === 'running') startPolling()
    else stopPolling()
  }

  function toggleSelect(d: DiscoveredDevice) {
    const key = d.mac
    if (selected.has(key)) selected.delete(key)
    else selected.add(key)
  }

  function selectAll(importable: DiscoveredDevice[]) {
    for (const d of importable) selected.add(d.mac)
  }

  function clearSelection() {
    selected.clear()
  }

  async function importSelected(customNames: Record<string, string> = {}) {
    if (!current.value) return null
    const devices = current.value.results
      .filter((d) => selected.has(d.mac))
      .map((d) => {
        const trimmed = (customNames[d.mac] ?? '').trim()
        return trimmed ? { ip: d.ip, mac: d.mac, name: trimmed } : { ip: d.ip, mac: d.mac }
      })
    if (devices.length === 0) return null
    importing.value = true
    try {
      const res = await api.importScan(current.value.scan_id, devices)
      lastImport.value = res
      selected.clear()
      return res
    } finally {
      importing.value = false
    }
  }

  return {
    current, recent, error, starting, importing, selected, lastImport,
    recentLoading, recentRefreshedAt,
    start, cancel, loadRecent, open, pollOnce, startPolling, stopPolling, resumePollingIfRunning,
    toggleSelect, selectAll, clearSelection, importSelected,
  }
})
