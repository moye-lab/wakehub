import type { Device } from '../api/types'

const STORAGE_KEY = 'wakehub_pinned_devices'

function defaultStorage(): Pick<Storage, 'getItem' | 'setItem'> | null {
  try {
    if (typeof globalThis !== 'undefined' && 'localStorage' in globalThis && globalThis.localStorage) {
      return globalThis.localStorage
    }
  } catch {
    /* ignore */
  }
  return null
}

export function loadPinnedDeviceIds(storage: Pick<Storage, 'getItem'> | null = defaultStorage()): string[] {
  if (!storage) return []
  try {
    const raw = storage.getItem(STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter((id): id is string => typeof id === 'string' && id.length > 0)
  } catch {
    return []
  }
}

export function savePinnedDeviceIds(ids: string[], storage: Pick<Storage, 'setItem'> | null = defaultStorage()): void {
  if (!storage) return
  try {
    storage.setItem(STORAGE_KEY, JSON.stringify([...new Set(ids)]))
  } catch {
    // 隐私模式或存储受限时静默忽略
  }
}

export function togglePinnedDeviceId(current: string[], id: string): string[] {
  if (current.includes(id)) return current.filter((x) => x !== id)
  return [...current, id]
}

/** 快捷唤醒排序：已置顶设备按置顶顺序排最前，其余保持服务端顺序。 */
export function sortQuickWakeDevices(devices: Device[], pinnedIds: string[]): Device[] {
  if (pinnedIds.length === 0) return devices
  const order = new Map<string, number>()
  pinnedIds.forEach((id, idx) => order.set(id, idx))
  return [...devices].sort((a, b) => {
    const ia = order.get(a.id)
    const ib = order.get(b.id)
    if (ia !== undefined && ib !== undefined) return ia - ib
    if (ia !== undefined) return -1
    if (ib !== undefined) return 1
    return 0
  })
}
