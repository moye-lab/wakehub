<template>
  <div class="page">
    <div class="page-head">
      <h1>{{ t('scan.title') }}</h1>
      <div class="page-actions">
        <button type="button" class="btn-secondary" :disabled="scan.recentLoading" @click="loadRecent">{{ scan.recentLoading ? t('scan.refreshing') : t('scan.viewRecent') }}</button>
      </div>
    </div>

    <section class="panel">
      <div class="panel-head"><h2>{{ t('scan.step1') }}</h2></div>
      <div class="panel-body stack">
        <form class="scan-form" @submit.prevent="startScan">
          <label class="field">
            <span>{{ t('scan.agentLabel') }}</span>
            <select v-model="form.agent_id" class="input" required @change="onAgentChange">
              <option value="" disabled>{{ t('scan.selectAgent') }}</option>
              <option v-for="a in agents.items" :key="a.id" :value="a.id">{{ a.name }}（{{ a.status === 'connected' ? t('common.online') : agentStatusLabel(a.status) }}）</option>
            </select>
          </label>
          <label class="field">
            <span>{{ t('scan.cidrLabel') }}</span>
            <input v-model="form.cidr" class="input mono" :placeholder="t('scan.cidrPlaceholder')" required />
            <span v-if="cidrHint" class="field-hint text-warn">{{ cidrHint }}</span>
          </label>
          <button type="submit" class="btn-primary" :disabled="scan.starting || !form.agent_id">{{ scan.starting ? t('scan.creating') : t('scan.startScan') }}</button>
        </form>
        <p class="subtle">{{ t('scan.hint') }}</p>
      </div>
    </section>

    <section v-if="scan.current" class="panel">
      <div class="panel-head">
        <div class="task-title">
          <h2>{{ t('scan.step2') }}</h2>
          <StatusBadge :tone="scan.current.status === 'completed' ? 'green' : scan.current.status === 'running' ? 'blue' : scan.current.status === 'failed' ? 'red' : 'gray'" :label="scanStatusLabel(scan.current.status)" />
        </div>
        <button v-if="scan.current.status === 'running'" type="button" class="btn-danger" @click="cancelScan">{{ t('scan.cancelScan') }}</button>
      </div>
      <div class="panel-body stack-sm">
        <div class="split subtle">
          <span>{{ t('scan.probed', { scanned: scan.current.progress.scanned, total: scan.current.progress.total }) }}</span>
          <span>{{ t('scan.foundFailed', { found: scan.current.progress.found, failed: scan.current.progress.failed }) }}</span>
        </div>
        <div class="progress" role="progressbar" :aria-valuenow="progressPct" aria-valuemin="0" aria-valuemax="100"><div :style="{ width: `${progressPct}%` }"></div></div>
        <p v-if="scan.current.error" class="alert alert-danger">{{ scan.current.error }}</p>
        <p class="subtle">
          {{ scan.current.agent_id }}　{{ scan.current.cidr }}　{{ t('scan.startedAt', { time: formatTime(scan.current.started_at) }) }}
          <span v-if="scan.current.finished_at">　{{ t('scan.finishedAt', { time: formatTime(scan.current.finished_at) }) }}　{{ t('scan.duration', { duration: formatDurationMs(scan.current.duration_ms) }) }}</span>
        </p>
      </div>

      <template v-if="scan.current.status === 'completed' || scan.current.status === 'cancelled'">
        <div class="panel-head border-t border-[var(--wh-border)]">
          <h2>{{ t('scan.step3Results', { count: scan.current.results.length }) }}</h2>
          <div class="btn-row">
            <button type="button" class="btn-ghost" @click="scan.selectAll(importable)">{{ t('scan.selectAllImportable') }}</button>
            <button type="button" class="btn-ghost" @click="scan.clearSelection">{{ t('scan.clearSelection') }}</button>
            <button type="button" class="btn-primary" :disabled="scan.selected.size === 0 || scan.importing" @click="doImport">{{ scan.importing ? t('scan.importing') : t('scan.importSelected', { count: scan.selected.size }) }}</button>
          </div>
        </div>
        <div v-if="scan.current.results.length === 0" class="empty">{{ t('scan.noDevices') }}</div>
        <ul v-else class="rows">
          <li v-for="d in scan.current.results" :key="d.mac" class="found-row">
            <input :checked="scan.selected.has(d.mac)" :disabled="d.exists" type="checkbox" class="f-check" :aria-label="t('scan.selectDevice', { ip: d.ip })" @change="scan.toggleSelect(d)" />
            <span class="f-ip mono">{{ d.ip }}</span>
            <span class="f-mac mono">{{ d.mac }}</span>
            <span class="f-vendor truncate-line" :title="formatTime(d.first_seen_at)">{{ d.vendor }}</span>
            <div class="f-name">
              <input v-if="!d.exists" v-model="customNames[d.mac]" class="input" maxlength="64" :aria-label="t('scan.deviceName')" :placeholder="defaultNameForIp(d.ip)" />
            </div>
            <div class="f-state">
              <StatusBadge v-if="d.exists" tone="gray" :label="t('scan.exists')" />
              <StatusBadge v-else tone="green" :label="t('scan.newFound')" />
            </div>
          </li>
        </ul>

        <div v-if="scan.lastImport" class="panel-foot">
          <div class="alert alert-ok">
            <div class="split">
              <span>{{ t('scan.importSummary', { imported: scan.lastImport.imported, skipped: scan.lastImport.skipped }) }}</span>
              <RouterLink to="/devices" class="font-semibold underline">{{ t('scan.goToDevices') }}</RouterLink>
            </div>
            <ul class="mt-1 list-disc pl-5 text-xs">
              <li v-for="r in scan.lastImport.results" :key="r.mac">{{ r.ip }}　{{ r.mac }}　{{ r.status === 'created' ? t('scan.created') : t('scan.skippedReason', { reason: r.reason }) }}</li>
            </ul>
          </div>
        </div>
      </template>
    </section>

    <section class="panel">
      <div class="panel-head"><h2>{{ t('scan.recentTitle') }}</h2></div>
      <ErrorState v-if="scan.error" :message="scan.error" @retry="loadRecent" />
      <div v-else-if="scan.recent.length === 0" class="empty">{{ t('scan.noRecent') }}<span v-if="scan.recentRefreshedAt">{{ t('scan.recentRefreshed', { time: formatTime(scan.recentRefreshedAt) }) }}</span></div>
      <ul v-else class="rows">
        <li v-for="item in scan.recent" :key="item.scan_id" class="recent-row">
          <div class="min-w-0">
            <div class="mono">{{ item.cidr }}</div>
            <div class="subtle">{{ item.agent_id }}　{{ t('scan.foundCount', { count: item.progress.found }) }}</div>
          </div>
          <div class="btn-row items-center">
            <StatusBadge :tone="item.status === 'completed' ? 'green' : item.status === 'running' ? 'blue' : item.status === 'failed' ? 'red' : 'gray'" :label="scanStatusLabel(item.status)" />
            <button type="button" class="btn-secondary" @click="openScan(item.scan_id)">{{ t('scan.view') }}</button>
          </div>
        </li>
      </ul>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive } from 'vue'
import { ApiError } from '../api/types'
import ErrorState from '../components/ErrorState.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { getLocaleTag, t } from '../locales'
import { useAgentsStore } from '../stores/agents'
import { useScanStore } from '../stores/scan'
import { useUiStore } from '../stores/ui'
import { formatDurationMs, formatTime } from '../utils/format'
import { cidrWithinAllowed, isValidScanCIDR } from '../utils/validate'

const agents = useAgentsStore()
const scan = useScanStore()
const ui = useUiStore()

const form = reactive({ agent_id: '', cidr: '192.168.1.0/24' })
const customNames = reactive<Record<string, string>>({})

function defaultNameForIp(ip: string): string {
  const parts = ip.split('.')
  return parts.length === 4 ? `LAN-${parts[3]}` : t('scan.deviceNamePlaceholder')
}

function scanStatusLabel(s: string): string {
  switch (s) {
    case 'running': return t('scan.statusRunning')
    case 'completed': return t('scan.statusCompleted')
    case 'cancelled': return t('scan.statusCancelled')
    case 'failed': return t('scan.statusFailed')
    default: return s
  }
}

function agentStatusLabel(s: string): string {
  switch (s) {
    case 'connected': return t('common.online')
    case 'pending': return t('agents.statusPending')
    case 'approved': return t('agents.statusApproved')
    case 'disabled': return t('agents.statusDisabled')
    default: return t('common.offline')
  }
}

const selectedAgent = computed(() => agents.items.find((a) => a.id === form.agent_id))
const cidrHint = computed(() => {
  if (!form.cidr) return ''
  if (!isValidScanCIDR(form.cidr)) return t('scan.cidrInvalid')
  const allowed = selectedAgent.value?.allowed_subnets ?? []
  if (allowed.length > 0 && !cidrWithinAllowed(form.cidr, allowed)) {
    const sep = getLocaleTag().startsWith('zh') ? '、' : ', '
    return t('scan.cidrNotAllowed', { name: selectedAgent.value?.name ?? '', list: allowed.join(sep) })
  }
  return ''
})

const progressPct = computed(() => {
  if (!scan.current || scan.current.progress.total === 0) return 0
  return Math.min(100, Math.round((scan.current.progress.scanned / scan.current.progress.total) * 100))
})

const importable = computed(() => (scan.current?.results ?? []).filter((d) => !d.exists))

function onAgentChange() {
  const a = selectedAgent.value
  if (a?.subnet && (!form.cidr || form.cidr === '192.168.1.0/24')) {
    form.cidr = a.subnet
  }
}

async function startScan() {
  if (!isValidScanCIDR(form.cidr)) {
    ui.toast(t('scan.cidrInvalidToast'), 'error')
    return
  }
  try {
    await scan.start(form.agent_id, form.cidr)
    ui.toast(t('scan.createdPolling'), 'info')
  } catch (e) {
    if (e instanceof ApiError && e.status === 409) {
      ui.toast(t('scan.alreadyRunning'), 'error')
    } else {
      ui.toast(e instanceof ApiError ? e.message : t('scan.createFailed'), 'error')
    }
  }
}

async function cancelScan() {
  const ok = await ui.confirm({
    title: t('scan.cancelTitle'),
    message: t('scan.cancelMessage'),
    confirmLabel: t('scan.cancelConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await scan.cancel()
    ui.toast(t('scan.cancelledToast'), 'info')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('scan.cancelFailed'), 'error')
  }
}

async function doImport() {
  try {
    const res = await scan.importSelected(customNames)
    if (!res) return
    ui.toast(t('scan.importDoneToast', { imported: res.imported, skipped: res.skipped }), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('scan.importFailed'), 'error')
  }
}

async function openScan(scanId: string) {
  try {
    await scan.open(scanId)
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('scan.openFailed'), 'error')
  }
}

async function loadRecent() {
  await scan.loadRecent()
}

onMounted(() => {
  void Promise.all([
    agents.load(),
    scan.loadRecent(),
  ]).then(() => {
    const first = agents.items.find((a) => a.status === 'connected') ?? agents.items[0]
    if (first) {
      form.agent_id = first.id
      if (first.subnet) form.cidr = first.subnet
    }
    // 离开扫描页再回来时自动恢复进行中的轮询，避免进度卡住。
    void scan.resumePollingIfRunning()
  })
})

onUnmounted(() => {
  scan.stopPolling()
})
</script>
