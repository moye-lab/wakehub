<template>
  <div class="page">
    <div class="page-head">
      <h1>{{ t('devices.title') }}</h1>
      <div class="page-actions">
        <button type="button" class="icon-btn bordered" :disabled="devices.refreshingAll || devices.loading" :aria-label="devices.refreshingAll ? t('devices.refreshingStatus') : t('devices.refreshStatus')" :title="devices.refreshingAll ? t('devices.refreshingStatus') : t('devices.refreshStatus')" @click="manualRefresh">
          <AppIcon name="refresh" :size="16" :class="{ 'animate-spin': devices.refreshingAll }" />
        </button>
        <button type="button" class="btn-secondary" @click="openGroupModal">{{ t('devices.newGroup') }}</button>
        <button type="button" class="btn-primary" @click="showForm = true">{{ t('devices.add') }}</button>
      </div>
    </div>

    <div class="toolbar">
      <input v-model="devices.q" class="input" :placeholder="t('devices.searchPlaceholderShort')" :aria-label="t('devices.searchLabel')" @input="onSearchInput" @keyup.enter="search" />
      <button type="button" class="btn-secondary shrink-0" :aria-expanded="mobileFiltersOpen" @click="mobileFiltersOpen = !mobileFiltersOpen">
        <AppIcon name="filter" :size="15" />
        <span>{{ t('devices.filterToggle') }}</span>
        <span v-if="mobileFilterCount > 0" class="badge tone-blue">{{ mobileFilterCount }}</span>
      </button>
    </div>

    <div v-if="mobileFiltersOpen" class="panel panel-body">
      <div class="filter-grid">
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
          <span>{{ t('devices.groupFilterLabel') }}</span>
          <select v-model="devices.groupFilter" class="input" @change="search">
            <option value="">{{ t('common.all') }}</option>
            <option v-for="g in devices.groups" :key="g.id" :value="g.id">{{ g.name }}</option>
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
      </div>
      <div class="filter-foot">
        <label class="check-row">
          <input v-model="verifyWake" type="checkbox" @change="saveVerifyWake" />
          <span>{{ t('devices.verifyWakeShort') }}</span>
        </label>
        <button v-if="hasActiveFilters" type="button" class="btn-ghost" @click="resetMobileFilters">{{ t('devices.resetFilters') }}</button>
      </div>
    </div>

    <div v-if="selected.size > 0" class="batch-bar">
      <span>{{ t('devices.selectedCount', { count: selected.size }) }}</span>
      <div class="btn-row">
        <button type="button" class="btn-ghost" @click="clearSelection">{{ t('devices.clearSelection') }}</button>
        <button type="button" class="btn-primary" :disabled="batchBusy" @click="doBatchWake">{{ t('devices.batchWake', { count: selected.size }) }}</button>
      </div>
    </div>

    <ErrorState v-if="devices.error && devices.items.length > 0" :message="devices.error" compact @retry="retry" />
    <section class="stack">
      <div v-if="devices.loading" class="panel-body stack" aria-busy="true">
        <span class="sr-only">{{ t('common.loading') }}</span>
        <div v-for="i in 4" :key="i" class="skeleton h-16"></div>
      </div>
      <ErrorState v-else-if="devices.error && devices.items.length === 0" :message="devices.error" @retry="retry" />
      <EmptyState v-else-if="devices.items.length === 0" :title="t('devices.emptyTitle')" :hint="t('devices.emptyHint')">
        <div class="btn-row mt-4 justify-center">
          <button v-if="hasActiveFilters" type="button" class="btn-secondary" @click="resetFilters">{{ t('devices.resetFilters') }}</button>
          <button type="button" class="btn-primary" @click="showForm = true">{{ t('devices.add') }}</button>
        </div>
      </EmptyState>
      <template v-else>
        <label class="check-row">
          <input v-model="selectAll" type="checkbox" />
          <span class="label">{{ t('devices.selectAll') }}</span>
        </label>
        <ul class="tile-grid">
          <li v-for="d in devices.items" :key="d.id" class="tile" :class="[`is-${d.status}`, { 'is-selected': selected.has(d.id) }]">
            <div class="tile-top">
              <input :checked="selected.has(d.id)" type="checkbox" :aria-label="t('devices.selectDevice', { name: d.name })" @change="toggleSelect(d.id)" />
              <div class="tile-title">
                <div class="quick-name">
                  <span class="status-dot" :class="`is-${d.status}`"></span>
                  <strong>{{ d.name }}</strong>
                </div>
                <div class="tile-meta">
                  <span>{{ statusLabel(d.status) }}</span>
                  <span>{{ deviceTypeLabel(d.device_type) }}</span>
                  <span v-if="devices.groupById(d.group_id)?.name">{{ devices.groupById(d.group_id)?.name }}</span>
                  <span v-if="d.enabled === false" class="text-danger">{{ t('devices.disabled') }}</span>
                </div>
              <div class="tile-addr mono">
                <div>{{ d.ip || t('devices.notConfigured') }}</div>
                <div class="muted">{{ d.mac }}</div>
              </div>
              </div>
              <button type="button" class="orb" :class="{ 'is-quiet': d.status === 'online' }" :disabled="devices.busyIds.has(d.id) || d.enabled === false" @click="wake(d)">
                <span><AppIcon name="power" :size="22" /></span>
                <span>{{ devices.busyIds.has(d.id) ? t('dashboard.wakeSending') : t('devices.wake') }}</span>
              </button>
            </div>
            <div class="tile-meta m-hide" :title="formatTime(d.last_checked_at)">
              <span>{{ agentById(d.agent_id)?.name || t('devices.noAgent') }}</span>
              <span>{{ devices.networkById(d.network_id)?.name || t('devices.defaultNetwork') }}</span>
              <span>{{ formatRelativeTime(d.last_checked_at) }}</span>
              <span v-if="d.remark">{{ d.remark }}</span>
            </div>
            <div v-if="d.last_status_error" class="tile-error">{{ d.last_status_error }}</div>
            <div class="tile-actions">
              <button v-if="d.sleep_type === 'ssh' && d.ssh_password_set" type="button" class="btn-secondary tile-term" :aria-label="t('devices.terminal')" @click="openTerminal(d)"><AppIcon name="terminalBox" :size="17" class="m-only" /><span>{{ t('devices.terminal') }}</span></button>
              <button type="button" class="btn-secondary m-hide" :disabled="devices.busyIds.has(d.id) || devices.checkingIds.has(d.id)" @click="check(d)">{{ t('devices.check') }}</button>
              <button type="button" class="icon-btn bordered" :aria-label="t('devices.moreActions')" :title="t('devices.moreActions')" @click="openActionSheet(d)"><AppIcon name="more" :size="18" /></button>
            </div>
          </li>
        </ul>
      </template>
      <div v-if="devices.total > 0" class="panel panel-body">
        <Pagination :total="devices.total" :page="devices.page" :page-size="devices.pageSize" @change="changePage" @size-change="changeSize" />
      </div>
    </section>

    <DeviceForm v-if="showForm" :editing="editingDevice" @close="closeForm" @saved="onSaved" />

    <Teleport to="body">
      <div v-if="actionSheetDevice" class="modal-backdrop" @click.self="closeActionSheet">
        <div role="dialog" aria-modal="true" :aria-label="actionSheetDevice.name" class="modal">
          <div class="modal-head">
            <div class="min-w-0">
              <h2 class="truncate-line">{{ actionSheetDevice.name }}</h2>
              <div class="subtle mono">{{ actionSheetDevice.ip || actionSheetDevice.mac }}</div>
            </div>
            <button type="button" class="icon-btn" :aria-label="t('common.close')" @click="closeActionSheet">✕</button>
          </div>
          <div class="sheet-actions">
            <button type="button" class="sheet-row" :disabled="devices.busyIds.has(actionSheetDevice.id) || devices.checkingIds.has(actionSheetDevice.id)" @click="runSheetAction(check)">
              <AppIcon name="refresh" :size="16" /><span>{{ t('devices.checkStatus') }}</span>
            </button>
            <button v-if="actionSheetDevice.sleep_type === 'http_sol' || actionSheetDevice.sleep_type === 'ssh'" type="button" class="sheet-row" :disabled="devices.busyIds.has(actionSheetDevice.id)" @click="runSheetAction(sleep)">
              <AppIcon name="moon" :size="16" /><span>{{ t('devices.sleep') }}</span>
            </button>
            <button type="button" class="sheet-row" @click="runSheetAction(edit)">
              <AppIcon name="edit" :size="16" /><span>{{ t('common.edit') }}</span>
            </button>
            <button type="button" class="sheet-row is-danger" @click="runSheetAction(remove)">
              <AppIcon name="trash" :size="16" /><span>{{ t('common.delete') }}</span>
            </button>
          </div>
        </div>
      </div>
    </Teleport>

    <div v-if="showGroupModal" class="modal-backdrop" @click.self="showGroupModal = false">
      <div role="dialog" aria-modal="true" class="modal">
        <div class="modal-head">
          <h2>{{ t('devices.groupModalTitle') }}</h2>
          <button type="button" class="icon-btn" :aria-label="t('common.close')" @click="showGroupModal = false">✕</button>
        </div>
        <form class="modal-body" @submit.prevent="submitGroup">
          <label class="field">
            <span>{{ t('devices.groupNameLabel') }} *</span>
            <input v-model="groupForm.name" class="input" required maxlength="64" :placeholder="t('devices.groupNamePlaceholder')" />
          </label>
          <label class="field">
            <span>{{ t('devices.groupDescLabel') }}</span>
            <input v-model="groupForm.description" class="input" maxlength="200" :placeholder="t('common.optional')" />
          </label>
          <div class="modal-actions">
            <button type="button" class="btn-secondary" @click="showGroupModal = false">{{ t('common.cancel') }}</button>
            <button type="submit" class="btn-primary" :disabled="groupSubmitting || !groupForm.name.trim()">{{ t('common.create') }}</button>
          </div>
        </form>
      </div>
    </div>

    <div v-if="devices.lastBatch" class="modal-backdrop" @click.self="devices.lastBatch = null">
      <div role="dialog" aria-modal="true" class="modal is-wide">
        <div class="modal-head">
          <h2>{{ t('devices.batchResultTitle') }}</h2>
          <button type="button" class="icon-btn" :aria-label="t('common.close')" @click="devices.lastBatch = null">✕</button>
        </div>
        <div class="modal-body">
          <p class="muted">{{ t('devices.batchResultSummary', { total: devices.lastBatch.total, success: devices.lastBatch.success, failed: devices.lastBatch.failed, skipped: devices.lastBatch.skipped, duration: formatDurationMs(devices.lastBatch.duration_ms) }) }}</p>
          <ul class="rows panel">
            <li v-for="r in devices.lastBatch.results" :key="r.device_id" class="recent-row">
              <div class="min-w-0">
                <strong>{{ r.name }}</strong> <span class="subtle mono">{{ r.mac }}</span>
                <div v-if="r.reason" class="subtle">{{ r.reason }}</div>
              </div>
              <StatusBadge
                :tone="r.status === 'sent' ? 'green' : r.status === 'failed' ? 'red' : 'gray'"
                :label="r.status === 'sent' ? (r.boot_status === 'online' ? t('devices.batchSentOnline') : r.boot_status === 'timeout' ? t('devices.batchSentTimeout') : t('devices.batchSent')) : r.status === 'failed' ? t('devices.batchFailed') : t('devices.batchSkipped')"
              />
            </li>
          </ul>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, DEVICE_TYPES, formatNetworkLabel, type Device } from '../api/types'
import AppIcon from '../components/AppIcon.vue'
import DeviceForm from '../components/DeviceForm.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import Pagination from '../components/Pagination.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { t } from '../locales'
import { useAgentsStore } from '../stores/agents'
import { useDevicesStore } from '../stores/devices'
import { useUiStore } from '../stores/ui'
import { formatDurationMs, formatRelativeTime, formatTime } from '../utils/format'

const devices = useDevicesStore()
const agents = useAgentsStore()
const ui = useUiStore()
const router = useRouter()

const showForm = ref(false)
const editingDevice = ref<Device | null>(null)
const selected = ref<Set<string>>(new Set())
const verifyWake = ref(localStorage.getItem('wakehub_verify_wake') === '1')
function saveVerifyWake() { localStorage.setItem('wakehub_verify_wake', verifyWake.value ? '1' : '0') }
const batchBusy = ref(false)
const showGroupModal = ref(false)
const groupSubmitting = ref(false)
const groupForm = reactive({ name: '', description: '' })
const mobileFiltersOpen = ref(false)
const actionSheetDevice = ref<Device | null>(null)
let searchDebounceTimer: number | null = null

const hasActiveFilters = computed(() =>
  Boolean(devices.q || devices.statusFilter || devices.agentFilter || devices.networkFilter || devices.groupFilter),
)

const mobileFilterCount = computed(() => {
  let count = 0
  if (devices.statusFilter) count++
  if (devices.groupFilter) count++
  if (devices.agentFilter) count++
  if (devices.networkFilter) count++
  return count
})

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
  unknown: 'amber',
  checking: 'gray',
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
  const next = new Set(selected.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selected.value = next
}

function clearSelection() {
  selected.value = new Set()
}

function resetMobileFilters() {
  resetFilters()
}

function openActionSheet(d: Device) {
  actionSheetDevice.value = d
}

function closeActionSheet() {
  actionSheetDevice.value = null
}

function runSheetAction(fn: (d: Device) => void) {
  const target = actionSheetDevice.value
  actionSheetDevice.value = null
  if (target) fn(target)
}

function onSearchInput() {
  if (searchDebounceTimer !== null) window.clearTimeout(searchDebounceTimer)
  searchDebounceTimer = window.setTimeout(() => {
    searchDebounceTimer = null
    search()
  }, 300)
}

function search() {
  if (searchDebounceTimer !== null) {
    window.clearTimeout(searchDebounceTimer)
    searchDebounceTimer = null
  }
  selected.value = new Set()
  devices.page = 1
  void devices.load()
}

function resetFilters() {
  devices.q = ''
  devices.statusFilter = ''
  devices.agentFilter = ''
  devices.networkFilter = ''
  devices.groupFilter = ''
  search()
}

function retry() {
  void devices.load()
}

function manualRefresh() {
  void devices.refreshAll({ force: true })
}

function changePage(p: number) {
  selected.value = new Set()
  devices.page = p
  void devices.load()
}

function changeSize(size: number) {
  selected.value = new Set()
  devices.pageSize = size
  devices.page = 1
  void devices.load()
}

function edit(d: Device) {
  editingDevice.value = d
  showForm.value = true
}

function closeForm() {
  showForm.value = false
  editingDevice.value = null
}

function onSaved() {
  closeForm()
  void devices.load()
}

function openGroupModal() {
  groupForm.name = ''
  groupForm.description = ''
  showGroupModal.value = true
}

async function submitGroup() {
  const name = groupForm.name.trim()
  if (!name || groupSubmitting.value) return
  groupSubmitting.value = true
  try {
    await devices.createGroup(name, groupForm.description.trim())
    ui.toast(t('devices.groupCreated', { name }), 'success')
    showGroupModal.value = false
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.groupCreateFailed'), 'error')
  } finally {
    groupSubmitting.value = false
  }
}

async function wake(d: Device) {
  try {
    const res = await devices.wake(d.id, verifyWake.value)
    if (verifyWake.value && res.boot_status === 'online') {
      ui.toast(t('devices.wakeOnlineNamed', { name: d.name }), 'success')
    } else if (verifyWake.value && res.boot_status === 'timeout') {
      ui.toast(t('devices.wakeTimeoutNamed', { name: d.name }), 'info')
    } else {
      ui.toast(t('devices.wakeSentNamed', { name: d.name }), 'success')
      devices.trackWakeStatus(d.id)
    }
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.wakeFailed'), 'error')
  }
}

async function check(d: Device) {
  try {
    const res = await devices.check(d.id)
    ui.toast(t('devices.checkResult', { name: d.name, state: statusLabel(res.state), detail: res.error_reason || (res.latency_ms > 0 ? `${res.latency_ms}ms` : res.method) }), 'info')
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

function onKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape') return
  if (actionSheetDevice.value) actionSheetDevice.value = null
  else if (showGroupModal.value) showGroupModal.value = false
  else if (devices.lastBatch) devices.lastBatch = null
}

function onVisibilityChange() {
  if (document.visibilityState === 'visible') {
    void devices.refreshAll({ minIntervalMs: 15_000 })
  }
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
  document.addEventListener('visibilitychange', onVisibilityChange)
  void Promise.all([devices.load(), devices.loadGroups(), devices.loadNetworks(), agents.load()]).then(() => {
    void devices.refreshAll({ minIntervalMs: 15_000 })
  })
})

onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
  document.removeEventListener('visibilitychange', onVisibilityChange)
  if (searchDebounceTimer !== null) window.clearTimeout(searchDebounceTimer)
  devices.cancelWakeTracking()
})
</script>
