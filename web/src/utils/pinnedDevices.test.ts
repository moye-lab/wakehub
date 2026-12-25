import { describe, expect, it } from 'vitest'
import type { Device } from '../api/types'
import {
  loadPinnedDeviceIds,
  savePinnedDeviceIds,
  sortQuickWakeDevices,
  togglePinnedDeviceId,
} from './pinnedDevices'

function makeMemoryStorage() {
  const map = new Map<string, string>()
  return {
    getItem: (k: string) => map.get(k) ?? null,
    setItem: (k: string, v: string) => { map.set(k, v) },
  }
}

function makeDevice(id: string): Device {
  return {
    id,
    name: `Dev-${id}`,
    mac: 'AA:BB:CC:00:00:01',
    ip: '192.168.1.10',
    agent_id: 'a1',
    network_id: 'default',
    broadcast_address: '255.255.255.255',
    wol_port: 9,
    device_type: 'pc',
    status_method: 'ping',
    status_port: 9,
    status: 'offline',
    last_checked_at: null,
    last_status_error: '',
    group_id: 'default',
    enabled: true,
    sleep_type: 'none',
    sleep_endpoint: '',
    ssh_user: '',
    ssh_port: 22,
    ssh_password_set: false,
    ssh_host_key_sha256: '',
    ssh_os: 'linux',
    ssh_use_sudo: false,
    remark: '',
    created_at: '',
    updated_at: '',
  }
}

describe('pinnedDevices', () => {
  it('读写 storage 去重并过滤非法值', () => {
    const store = makeMemoryStorage()
    savePinnedDeviceIds(['d2', 'd1', 'd2'], store)
    expect(loadPinnedDeviceIds(store)).toEqual(['d2', 'd1'])
    store.setItem('wakehub_pinned_devices', 'not-json')
    expect(loadPinnedDeviceIds(store)).toEqual([])
  })

  it('togglePinnedDeviceId 切换置顶状态', () => {
    expect(togglePinnedDeviceId([], 'd1')).toEqual(['d1'])
    expect(togglePinnedDeviceId(['d1', 'd2'], 'd1')).toEqual(['d2'])
  })

  it('sortQuickWakeDevices 将置顶设备按置顶顺序排最前', () => {
    const list = [makeDevice('a'), makeDevice('b'), makeDevice('c'), makeDevice('d')]
    const sorted = sortQuickWakeDevices(list, ['c', 'a'])
    expect(sorted.map((d) => d.id)).toEqual(['c', 'a', 'b', 'd'])
  })
})
