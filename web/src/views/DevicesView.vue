<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h1 class="text-xl font-bold">{{ t('devices.title') }}</h1>
      <button class="btn-primary min-h-[44px]" @click="showForm = true">{{ t('devices.add') }}</button>
    </div>

    <!-- 搜索与筛选 -->
    <div class="card flex flex-wrap items-end gap-3 p-4">
      <label class="field min-w-52 flex-1">
        <span>{{ t('devices.searchLabel') }}</span>
        <input
          v-model="devices.q"
          class="input"
          :placeholder="t('devices.searchPlaceholder')"
          @keyup.enter="search"
        />
      </label>
      <label class="field">
        <span>{{ t('devices.statusFilterLabel') }}</span>
        <select v-model="devices.statusFilter" class="input" @change="search">
          <option value="">{{ t('common.all') }}</option>
          <option value="online">{{ t('common.online') }}</option>
          <option value="offline">{{ t('common.offline') }}</option>
          <option value="unknown">{{ t('common.unknown') }}</option>
          <option value="checking">{{ t('devices.statusChecking') }}</option>
        </select>
      </label>
      <label class="field">
        <span>{{ t('devices.agentFilterLabel') }}</span>
        <select v-model="devices.agentFilter" class="input" @change="search">
          <option value="">{{ t('common.all') }}</option>
          <option v-for="a in agents.items" :key="a.id" :value="a.id">{{ a.name }}</option>
        </select>
      </label>
      <label class="field">
        <span>{{ t('devices.networkFilterLabel') }}</span>
        <select v-model="devices.networkFilter" class="input" @change="search">
          <option value="">{{ t('common.all') }}</option>
          <option v-for="n in devices.networks" :key="n.id" :value="n.id">{{ formatNetworkLabel(n) }}</option>
        </select>
      </label>
      <button class="btn-secondary min-h-[44px]" @click="search">{{ t('common.search') }}</button>
      <button
        class="btn-primary min-h-[44px]"
        :disabled="selected.size === 0 || batchBusy"
        @click="doBatchWake"
      >
        {{ t('devices.batchWake', { count: selected.size }) }}
      </button>
    </div>

    <!-- 列表 -->
    <ErrorState v-if="devices.error && devices.items.length > 0" :message="devices.error" compact @retry="retry" />
    <div class="card overflow-hidden">
      <div v-if="devices.loading" class="p-8 text-center text-sm text-slate-500">{{ t('common.loading') }}</div>
      <ErrorState v-else-if="devices.error && devices.items.length === 0" :message="devices.error" @retry="retry" />
      <EmptyState
        v-else-if="devices.items.length === 0"
        :title="t('devices.emptyTitle')"
        :hint="t('devices.emptyHint')"
        icon="🖥️"
      />
      <div v-else class="device-table-wrap overflow-x-auto">
        <table class="w-full min-w-[960px] text-left text-sm">
          <thead class="border-b border-slate-200 bg-slate-50 dark:border-slate-800 dark:bg-slate-800/60">
            <tr>
              <th class="px-3 py-3"><input v-model="selectAll" type="checkbox" class="h-5 w-5 accent-blue-600" :aria-label="t('devices.selectAll')" /></th>
              <th class="px-3 py-3">{{ t('devices.colDevice') }}</th>
              <th class="px-3 py-3">{{ t('devices.colMacIp') }}</th>
              <th class="px-3 py-3">{{ t('devices.colAgent') }}</th>
              <th class="px-3 py-3">{{ t('devices.colNetwork') }}</th>
              <th class="px-3 py-3">{{ t('devices.colStatus') }}</th>
              <th class="px-3 py-3">{{ t('devices.colLastChecked') }}</th>
              <th class="px-3 py-3 text-right">{{ t('devices.colActions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in devices.items" :key="d.id" class="border-b border-slate-100 last:border-0 dark:border-slate-800">
              <td class="px-3 py-3"><input :checked="selected.has(d.id)" type="checkbox" class="h-5 w-5 accent-blue-600" :aria-label="t('devices.selectDevice', { name: d.name })" @change="toggleSelect(d.id)" /></td>
              <td class="px-3 py-3">
                <div class="font-medium">{{ d.name }}</div>
                <div class="text-xs text-slate-500 dark:text-slate-400">
                  {{ deviceTypeLabel(d.device_type) }} · {{ d.enabled === false ? t('devices.disabled') : t('devices.enabled') }}
                  <span v-if="d.remark">· {{ d.remark }}</span>
                </div>
              </td>
              <td class="px-3 py-3 font-mono text-xs">
                <div class="break-all">{{ d.mac }}</div>
                <div class="text-slate-500 dark:text-slate-400">{{ d.ip || t('devices.notConfigured') }}{{ t('devices.port', { port: d.wol_port }) }}</div>
              </td>
              <td class="px-3 py-3 text-xs">
                <span v-if="agentById(d.agent_id)">{{ agentById(d.agent_id)?.name }}</span>
                <span v-else class="text-amber-600 dark:text-amber-400">{{ t('devices.noAgent') }}</span>
              </td>
              <td class="px-3 py-3 text-xs">
                <div>{{ devices.networkById(d.network_id)?.name || t('devices.defaultNetwork') }}</div>
                <div v-if="devices.networkById(d.network_id)?.cidr && devices.networkById(d.network_id)?.cidr !== devices.networkById(d.network_id)?.name" class="font-mono text-slate-500 dark:text-slate-400">{{ devices.networkById(d.network_id)?.cidr }}</div>
              </td>
              <td class="px-3 py-3">
                <StatusBadge :tone="statusTone(d.status)" :label="statusLabel(d.status)" />
                <div v-if="d.last_status_error" class="mt-1 max-w-44 break-words text-xs text-amber-600 dark:text-amber-400">
                  {{ d.last_status_error }}
                </div>
              </td>
              <td class="px-3 py-3 text-xs text-slate-500 dark:text-slate-400">
                {{ formatTimeShort(d.last_checked_at) }}
                <div>{{ d.status_method }}</div>
              </td>
              <td class="px-3 py-3">
                <div class="flex flex-wrap justify-end gap-1.5">
                  <button class="btn-primary min-h-[44px] px-3" :disabled="devices.busyIds.has(d.id) || d.enabled === false" @click="wake(d)">{{ t('devices.wake') }}</button>
                  <button class="btn-secondary min-h-[44px] px-3" :disabled="devices.busyIds.has(d.id) || devices.checkingIds.has(d.id)" @click="check(d)">{{ t('devices.check') }}</button>
                  <button
                    v-if="d.sleep_type === 'http_sol' || d.sleep_type === 'ssh'"
                    class="btn-secondary min-h-[44px] px-3"
                    :disabled="devices.busyIds.has(d.id)"
                    @click="sleep(d)"
                  >
                    {{ t('devices.sleep') }}
                  </button>
                  <button
                    v-if="d.sleep_type === 'ssh' && d.ssh_password_set"
                    class="btn-secondary min-h-[44px] px-3"
                    @click="openTerminal(d)"
                  >
                    {{ t('devices.terminal') }}
                  </button>
                  <button class="btn-secondary min-h-[44px] px-3" @click="edit(d)">{{ t('common.edit') }}</button>
                  <button class="btn-danger min-h-[44px] px-3" @click="remove(d)">{{ t('common.delete') }}</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="!devices.loading && devices.items.length > 0" class="device-mobile-list">
        <article v-for="d in devices.items" :key="`mobile-${d.id}`" class="device-mobile-card">
          <div class="device-mobile-head">
            <input :checked="selected.has(d.id)" type="checkbox" class="h-5 w-5 accent-blue-600" :aria-label="t('devices.selectDevice', { name: d.name })" @change="toggleSelect(d.id)" />
            <div class="device-mobile-identity"><strong>{{ d.name }}</strong><small>{{ deviceTypeLabel(d.device_type) }} · {{ d.enabled === false ? t('devices.disabled') : t('devices.enabled') }}</small></div>
            <StatusBadge :tone="statusTone(d.status)" :label="statusLabel(d.status)" />
          </div>
          <div class="device-mobile-meta"><span>IP <strong>{{ d.ip || t('devices.notConfigured') }}</strong></span><span>MAC <strong>{{ d.mac }}</strong></span></div>
          <div class="device-mobile-meta"><span>Agent <strong>{{ agentById(d.agent_id)?.name || t('devices.unassigned') }}</strong></span><span>{{ t('devices.checkedLabel') }} <strong>{{ formatTimeShort(d.last_checked_at) }}</strong></span></div>
          <div class="device-mobile-meta"><span>{{ t('devices.colNetwork') }} <strong>{{ devices.networkById(d.network_id)?.name || t('devices.defaultNetwork') }}</strong></span><span v-if="devices.networkById(d.network_id)?.cidr && devices.networkById(d.network_id)?.cidr !== devices.networkById(d.network_id)?.name">{{ t('devices.networkSegment') }} <strong>{{ devices.networkById(d.network_id)?.cidr }}</strong></span></div>
          <div v-if="d.last_status_error" class="device-mobile-error">{{ d.last_status_error }}</div>
          <div class="device-mobile-actions">
            <button class="btn-primary" :disabled="devices.busyIds.has(d.id) || d.enabled === false" @click="wake(d)">{{ t('devices.wakeDevice') }}</button>
            <details class="device-more-actions"><summary :aria-label="t('devices.moreActions')">•••</summary><div class="device-more-menu"><button @click="check(d)">{{ t('devices.checkStatus') }}</button><button v-if="d.sleep_type === 'http_sol' || d.sleep_type === 'ssh'" @click="sleep(d)">{{ t('devices.sleep') }}</button><button v-if="d.sleep_type === 'ssh' && d.ssh_password_set" @click="openTerminal(d)">{{ t('devices.terminal') }}</button><button @click="edit(d)">{{ t('common.edit') }}</button><button class="danger-text" @click="remove(d)">{{ t('common.delete') }}</button></div></details>
          </div>
        </article>
      </div>
      <div class="border-t border-slate-200 p-4 dark:border-slate-800">
        <Pagination
          :total="devices.total"
          :page="devices.page"
          :page-size="devices.pageSize"
          @change="changePage"
          @size-change="changeSize"
        />
      </div>
    </div>

    <!-- 唤醒回检选项 -->
    <label class="flex items-center gap-2 text-sm text-slate-600 dark:text-slate-300">
      <input v-model="verifyWake" type="checkbox" class="h-5 w-5 accent-blue-600" />
      {{ t('devices.verifyWake') }}
    </label>

    <DeviceForm v-if="showForm" :editing="editingDevice" @close="closeForm" @saved="onSaved" />

    <!-- 批量唤醒结果 -->
    <div v-if="devices.lastBatch" class="fixed inset-0 z-[80] flex items-end justify-center bg-black/60 sm:items-center sm:p-4" @click.self="devices.lastBatch = null">
      <div role="dialog" aria-modal="true" class="card max-h-[92vh] w-full max-w-xl overflow-y-auto p-5">
        <div class="flex items-center justify-between">
          <h2 class="text-lg font-semibold">{{ t('devices.batchResultTitle') }}</h2>
          <button class="btn-ghost min-h-[44px] min-w-[44px]" @click="devices.lastBatch = null" :aria-label="t('common.close')">✕</button>
        </div>
        <p class="mt-2 text-sm text-slate-600 dark:text-slate-300">
          {{ t('devices.batchResultSummary', { total: devices.lastBatch.total, success: devices.lastBatch.success, failed: devices.lastBatch.failed, skipped: devices.lastBatch.skipped, duration: formatDurationMs(devices.lastBatch.duration_ms) }) }}
        </p>
        <ul class="mt-4 space-y-2 text-sm">
          <li
            v-for="r in devices.lastBatch.results"
            :key="r.device_id"
            class="flex items-start justify-between gap-2 rounded-lg bg-slate-50 px-3 py-2 dark:bg-slate-800"
          >
            <span class="min-w-0">
              <span class="font-medium">{{ r.name }}</span>
              <span class="text-xs text-slate-500"> {{ r.mac }}</span>
              <span v-if="r.reason" class="block text-xs text-slate-500 dark:text-slate-400">{{ r.reason }}</span>
            </span>
            <StatusBadge
              :tone="r.status === 'sent' ? 'green' : r.status === 'failed' ? 'red' : 'gray'"
              :label="r.status === 'sent' ? (r.boot_status === 'online' ? t('devices.batchSentOnline') : r.boot_status === 'timeout' ? t('devices.batchSentTimeout') : t('devices.batchSent')) : r.status === 'failed' ? t('devices.batchFailed') : t('devices.batchSkipped')"
            />
          </li>
        </ul>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, DEVICE_TYPES, formatNetworkLabel, type Device } from '../api/types'
import DeviceForm from '../components/DeviceForm.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import Pagination from '../components/Pagination.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { t } from '../locales'
import { useAgentsStore } from '../stores/agents'
import { useDevicesStore } from '../stores/devices'
import { useUiStore } from '../stores/ui'
import { formatDurationMs, formatTimeShort } from '../utils/format'

const devices = useDevicesStore()
const agents = useAgentsStore()
const ui = useUiStore()
const router = useRouter()

const showForm = ref(false)
const editingDevice = ref<Device | null>(null)
const selected = ref<Set<string>>(new Set())
const verifyWake = ref(false)
const batchBusy = ref(false)

const selectAll = computed({
  get: () => devices.items.length > 0 && devices.items.every((d) => selected.value.has(d.id)),
  set: (v: boolean) => {
    selected.value = v ? new Set(devices.items.map((d) => d.id)) : new Set()
  },
})

function deviceTypeLabel(type: string): string {
  const found = DEVICE_TYPES.find((x) => x.value === type)
  return found ? t(found.labelKey) : t('devices.typeOther')
}

const STATUS_TONE: Record<string, 'green' | 'red' | 'amber' | 'gray'> = {
  online: 'green',
  offline: 'red',
  unknown: 'gray',
  checking: 'amber',
}
function statusTone(s: string) {
  return STATUS_TONE[s] ?? 'gray'
}
function statusLabel(s: string) {
  switch (s) {
    case 'online': return t('common.online')
    case 'offline': return t('common.offline')
    case 'unknown': return t('common.unknown')
    case 'checking': return t('devices.statusChecking')
    default: return s
  }
}
function agentById(id: string) {
  return agents.items.find((a) => a.id === id)
}

function toggleSelect(id: string) {
  if (selected.value.has(id)) selected.value.delete(id)
  else selected.value.add(id)
}

function search() {
  devices.page = 1
  void devices.load()
}

// 加载失败后重试（保留当前筛选与页码）。
function retry() {
  void devices.load()
}

function changePage(p: number) {
  devices.page = p
  void devices.load()
}

function changeSize(size: number) {
  devices.pageSize = size
  devices.page = 1
  void devices.load()
}

function edit(d: Device) {
  editingDevice.value = d
  showForm.value = true
}

// v0.3.3 问题 1 同款取消泄漏：取消也要清空编辑目标，否则下一个新建会覆盖旧设备。
function closeForm() {
  showForm.value = false
  editingDevice.value = null
}

function onSaved() {
  editingDevice.value = null
}

async function wake(d: Device) {
  try {
    const res = await devices.wake(d.id, verifyWake.value)
    if (verifyWake.value) {
      if (res.boot_status === 'online') ui.toast(t('devices.wakeSentOnline', { name: d.name }), 'success')
      else if (res.boot_status === 'timeout') ui.toast(t('devices.wakeSentTimeout', { name: d.name }), 'info')
      else ui.toast(t('devices.wakeSent', { name: d.name }), 'success')
    } else {
      ui.toast(t('devices.wakeSentNoVerify', { name: d.name }), 'success')
    }
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.wakeFailed'), 'error')
  }
}

async function check(d: Device) {
  try {
    const res = await devices.check(d.id)
    ui.toast(t('devices.checkResult', { name: d.name, state: statusLabel(res.state), detail: res.error_reason ? res.error_reason : `${res.latency_ms}ms` }), res.state === 'online' ? 'success' : 'info')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.checkFailed'), 'error')
  }
}

async function sleep(d: Device) {
  const ok = await ui.confirm({
    title: t('devices.sleepTitle'),
    message: t('devices.sleepMessage', { name: d.name, address: d.ip || d.mac }),
    confirmLabel: t('devices.sleepConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await devices.sleep(d.id, 'shutdown')
    ui.toast(t('devices.sleepSent', { name: d.name }), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.sleepFailed'), 'error')
  }
}

function openTerminal(d: Device) {
  router.push({ name: 'terminal', params: { id: d.id } })
}

async function remove(d: Device) {
  const ok = await ui.confirm({
    title: t('devices.deleteTitle'),
    message: t('devices.deleteMessage', { name: d.name, mac: d.mac }),
    confirmLabel: t('common.confirmDelete'),
    danger: true,
  })
  if (!ok) return
  try {
    await devices.remove(d.id)
    ui.toast(t('devices.deleted'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.deleteFailed'), 'error')
  }
}

async function doBatchWake() {
  if (selected.value.size === 0 || batchBusy.value) return
  batchBusy.value = true
  try {
    const res = await devices.batchWake([...selected.value], verifyWake.value)
    ui.toast(t('devices.batchDone', { success: res.success, failed: res.failed, skipped: res.skipped }), 'success')
    selected.value = new Set()
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.batchWakeFailed'), 'error')
  } finally {
    batchBusy.value = false
  }
}

onMounted(() => {
  void Promise.all([devices.load(), devices.loadGroups(), devices.loadNetworks(), agents.load()]).then(() => {
    // 刷新即最新（V-N2）：列表加载完自动检测当前页已启用设备，逐行更新状态。
    void devices.refreshAll()
  })
})
</script>
