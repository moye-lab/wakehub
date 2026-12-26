<template>
  <div class="page">
    <div class="page-head">
      <h1>{{ t('nav.dashboard') }}</h1>
      <div class="page-actions dashboard-actions">
        <label class="btn-secondary" :title="t('dashboard.verifyWake')">
          <input v-model="verifyWake" type="checkbox" @change="saveVerifyWake" />
          <span>{{ t('dashboard.verifyWake') }}</span>
        </label>
        <RouterLink to="/scan" class="btn-secondary">
          <AppIcon name="scan" :size="15" />
          <span>{{ t('dashboard.scanNetwork') }}</span>
        </RouterLink>
        <button type="button" class="icon-btn bordered" :disabled="loading || devices.refreshingAll" :aria-label="t('dashboard.refreshNow')" :title="t('dashboard.refreshNow')" @click="refresh(true)">
          <AppIcon name="refresh" :size="16" :class="{ 'animate-spin': devices.refreshingAll }" />
        </button>
      </div>
    </div>

    <div v-if="loading && !stats" class="page" aria-busy="true">
      <span class="sr-only">{{ t('common.loading') }}</span>
      <div class="skeleton h-28"></div>
      <div class="skeleton h-64"></div>
    </div>
    <ErrorState v-else-if="error && !stats" :message="error" @retry="() => refresh(true)" />
    <ErrorState v-else-if="error" :message="error" compact @retry="() => refresh(true)" />

    <section v-if="stats" class="hero" :aria-label="t('dashboard.statsLabel')">
      <svg class="orbit" viewBox="0 0 210 154" aria-hidden="true">
        <defs>
          <linearGradient id="wh-arc" x1="0" y1="1" x2="1" y2="0">
            <stop offset="0" stop-color="#1668ff" />
            <stop offset="1" stop-color="#8ae8ff" />
          </linearGradient>
        </defs>
        <circle class="track" cx="105" cy="75" r="56" />
        <circle v-if="stats.online_devices > 0" class="arc" cx="105" cy="75" r="56" transform="rotate(-90 105 75)" :style="{ strokeDasharray: `${(stats.online_devices / Math.max(stats.total_devices, 1)) * 351.9} 351.9` }" />
        <path class="glyph" d="M90 56a24 24 0 1 0 30 0M105 45v27" />
        <path class="ring" d="M48 66C14 80-2 97 7 108c14 16 70 9 125-15s86-52 72-66c-7-7-23-8-42-4" />
        <circle class="sat" cx="188" cy="55" r="7" />
      </svg>
      <div class="hero-info">
        <div class="hero-count"><strong>{{ stats.online_devices }} / {{ stats.total_devices }}</strong>{{ t('dashboard.statsOnline') }}</div>
        <div class="legend">
          <RouterLink to="/devices"><span class="status-dot is-online"></span>{{ t('common.online') }}<b>{{ stats.online_devices }}</b></RouterLink>
          <RouterLink to="/devices"><span class="status-dot is-offline"></span>{{ t('common.offline') }}<b>{{ stats.offline_devices }}</b></RouterLink>
          <RouterLink to="/devices"><span class="status-dot is-unknown"></span>{{ t('common.unknown') }}<b>{{ stats.unknown_devices }}</b></RouterLink>
          <RouterLink to="/agents">{{ t('dashboard.statsAgentsOnline') }}<b>{{ stats.online_agents }} / {{ stats.total_agents }}</b></RouterLink>
        </div>
      </div>
    </section>

    <section class="stack">
      <div class="section-head">
        <h2>{{ t('dashboard.commonDevices') }}</h2>
        <RouterLink to="/devices" class="panel-link">{{ devices.allItems.length > 8 ? t('dashboard.viewAllDevices', { count: devices.allItems.length }) : t('dashboard.viewAllShort') }}</RouterLink>
      </div>

      <div v-if="quickDevices.length === 0" class="panel empty stack">
        <p>{{ t('dashboard.noDevices') }}</p>
        <RouterLink to="/devices" class="btn-primary self-center">{{ t('dashboard.goAddDevice') }}</RouterLink>
      </div>

      <ul v-else class="tile-grid">
        <li v-for="d in quickDevices" :key="d.id" class="tile" :class="`is-${d.status}`">
          <div class="tile-top">
            <div class="tile-title">
              <div class="quick-name">
                <span class="status-dot" :class="`is-${d.status}`"></span>
                <strong>{{ d.name }}</strong>
              </div>
              <div class="tile-meta" :title="formatTime(d.last_checked_at)">
                <span>{{ deviceStatusLabel(d.status) }}</span>
                <span>{{ formatRelativeTime(d.last_checked_at) }}</span>
              </div>
              <div class="tile-addr mono mt-1">{{ d.ip || d.mac }}</div>
            </div>
            <button type="button" class="orb" :class="{ 'is-quiet': d.status === 'online' }" :disabled="devices.busyIds.has(d.id) || d.enabled === false" @click="wake(d)">
              <span><AppIcon name="power" :size="22" /></span>
              <span>{{ devices.busyIds.has(d.id) ? t('dashboard.wakeSending') : devices.checkingIds.has(d.id) ? t('dashboard.wakeChecking') : t('dashboard.wakeShort') }}</span>
            </button>
          </div>
          <div v-if="d.sleep_type === 'ssh' && d.ssh_password_set" class="tile-actions">
            <button v-if="d.sleep_type === 'ssh' && d.ssh_password_set" type="button" class="btn-ghost tile-term" :aria-label="t('dashboard.terminalShort')" @click="openTerminal(d)">
              <AppIcon name="terminalBox" :size="15" />
              <span>{{ t('dashboard.terminalShort') }}</span>
            </button>
          </div>
        </li>
      </ul>
    </section>

    <div class="dash-grid">
        <section class="panel">
          <div class="panel-head"><h2>{{ t('dashboard.upcomingTasks') }}</h2><RouterLink to="/tasks" class="panel-link">{{ t('dashboard.allTasks') }}</RouterLink></div>
          <div v-if="!stats?.upcoming_tasks?.length" class="empty">{{ t('dashboard.noUpcomingTasks') }}</div>
          <ul v-else class="rows feed">
            <li v-for="task in stats.upcoming_tasks" :key="task.schedule_id">
              <div><strong>{{ task.name }}</strong><small>{{ task.target_name ?? t('dashboard.targetDeleted') }}</small></div>
              <time :title="formatTime(task.next_run_at)">{{ formatTime(task.next_run_at) }}</time>
            </li>
          </ul>
        </section>
        <section class="panel">
          <div class="panel-head"><h2>{{ t('dashboard.recentActivity') }}</h2><RouterLink to="/logs" class="panel-link">{{ t('dashboard.viewLogs') }}</RouterLink></div>
          <div v-if="logs.items.length === 0" class="empty">{{ t('dashboard.noLogs') }}</div>
          <ul v-else class="rows feed">
            <li v-for="l in logs.items.slice(0, 5)" :key="l.id">
              <div><strong :title="l.action">{{ formatAuditAction(l.action) }}</strong><small>{{ l.detail }}</small></div>
              <time :title="formatTime(l.created_at)">{{ formatRelativeTime(l.created_at) }}</time>
            </li>
          </ul>
        </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError, type DashboardStats, type Device } from '../api/types'
import AppIcon from '../components/AppIcon.vue'
import ErrorState from '../components/ErrorState.vue'
import { t } from '../locales'
import { useAgentsStore } from '../stores/agents'
import { useDevicesStore } from '../stores/devices'
import { useLogsStore } from '../stores/logs'
import { useUiStore } from '../stores/ui'
import { formatAuditAction } from '../utils/auditActions'
import { formatRelativeTime, formatTime } from '../utils/format'

const devices = useDevicesStore()
const agents = useAgentsStore()
const logs = useLogsStore()
const ui = useUiStore()
const router = useRouter()

const stats = ref<DashboardStats | null>(null)
const error = ref('')
const loading = ref(false)
const verifyWake = ref(localStorage.getItem('wakehub_verify_wake') === '1')
function saveVerifyWake() { localStorage.setItem('wakehub_verify_wake', verifyWake.value ? '1' : '0') }

const quickDevices = computed(() =>
  devices.allItems.slice(0, 8),
)

let pollTimer: number | null = null

function inferDeviceIcon(d: Device): string {
  const n = (d.name || '').toLowerCase()
  if (n.includes('nas') || n.includes('storage') || n.includes('synology') || n.includes('qnap') || n.includes('unraid')) {
    return 'nas'
  }
  if (n.includes('proxmox') || n.includes('pve') || n.includes('server') || n.includes('node') || n.includes('esxi') || n.includes('vm') || n.includes('docker')) {
    return 'server'
  }
  return 'workstation'
}

function openTerminal(d: Device) {
  if (!(d.sleep_type === 'ssh' && d.ssh_password_set)) return
  void router.push({ name: 'terminal', params: { id: d.id } })
}


function deviceStatusLabel(s: string): string {
  switch (s) {
    case 'online': return t('common.online')
    case 'offline': return t('common.offline')
    case 'unknown': return t('common.unknown')
    case 'checking': return t('dashboard.statusChecking')
    default: return s
  }
}

async function refreshStatsOnly() {
  try {
    stats.value = await api.dashboard()
  } catch {
    /* 保留旧统计 */
  }
}

async function refresh(force = false) {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    const [st] = await Promise.allSettled([
      api.dashboard(),
      devices.loadAll(),
      agents.load(),
      logs.load(),
    ])
    if (st.status === 'fulfilled') stats.value = st.value
    else throw st.reason
    void devices.refreshAll({ force, target: 'all', minIntervalMs: 15_000 }).then((n) => {
      if (n > 0) void refreshStatsOnly()
    })
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : t('dashboard.loadFailed')
  } finally {
    loading.value = false
  }
}

async function wake(d: Device) {
  try {
    const res = await devices.wake(d.id, verifyWake.value)
    if (verifyWake.value && res.boot_status === 'online') {
      ui.toast(t('dashboard.wakeOnlineDevice', { name: d.name }), 'success')
      void refreshStatsOnly()
    } else if (verifyWake.value && res.boot_status === 'timeout') {
      ui.toast(t('dashboard.wakeTimeoutDevice', { name: d.name }), 'info')
    } else {
      ui.toast(t('dashboard.wakeSentDevice', { name: d.name }), 'success')
      devices.trackWakeStatus(d.id, () => {
        void refreshStatsOnly()
      })
    }
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('dashboard.wakeFailed'), 'error')
  }
}

function onVisibilityChange() {
  if (document.visibilityState === 'visible') {
    void refresh(false)
  }
}

onMounted(() => {
  void refresh(false)
  document.addEventListener('visibilitychange', onVisibilityChange)
  pollTimer = window.setInterval(() => {
    if (document.visibilityState === 'visible') void refresh(false)
  }, 60_000)
})

onUnmounted(() => {
  document.removeEventListener('visibilitychange', onVisibilityChange)
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
  devices.cancelWakeTracking()
})
</script>
