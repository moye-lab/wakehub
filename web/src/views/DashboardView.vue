<template>
  <div class="dashboard-page space-y-5">
    <div v-if="loading && !stats" class="space-y-4" aria-busy="true">
      <span class="sr-only">{{ t('common.loading') }}</span>
      <div class="skeleton h-14"></div>
      <div class="grid grid-cols-1 gap-3.5 sm:grid-cols-2 xl:grid-cols-4">
        <div class="skeleton h-56"></div>
        <div class="skeleton h-56"></div>
        <div class="skeleton h-56"></div>
        <div class="skeleton h-56"></div>
      </div>
    </div>
    <ErrorState v-else-if="error && !stats" :message="error" @retry="() => refresh(true)" />
    <ErrorState v-else-if="error" :message="error" compact @retry="() => refresh(true)" />

    <!-- Desktop Hero Header (matches Style A mockup) -->
    <header class="hidden items-start justify-between gap-4 md:flex">
      <div>
        <h1 class="text-[26px] font-semibold leading-tight tracking-tight text-zinc-900 dark:text-zinc-100">
          {{ t('nav.dashboard') }}
        </h1>
        <p class="mt-1 text-sm text-zinc-500 dark:text-zinc-400">
          {{ t('dashboard.heroSubtitle') }}
        </p>
      </div>
      <div class="flex items-center gap-2 pt-0.5">
        <label
          class="dash-toolbar-btn cursor-pointer select-none gap-1.5"
          :title="t('dashboard.verifyWake')"
        >
          <input v-model="verifyWake" type="checkbox" class="h-3.5 w-3.5 rounded accent-indigo-500" />
          <span>{{ t('dashboard.verifyWake') }}</span>
        </label>
        <RouterLink to="/scan" class="dash-toolbar-btn gap-2">
          <AppIcon name="scan" :size="15" class="text-zinc-400" />
          <span>{{ t('dashboard.scanNetwork') }}</span>
        </RouterLink>
        <button
          type="button"
          class="dash-toolbar-icon-btn"
          :disabled="loading || devices.refreshingAll"
          :aria-label="t('dashboard.refreshNow')"
          :title="t('dashboard.refreshNow')"
          @click="refresh(true)"
        >
          <AppIcon name="refresh" :size="16" :class="{ 'animate-spin': devices.refreshingAll }" />
        </button>
      </div>
    </header>

    <!-- Overview Stats: capsule pills at the very top -->
    <section v-if="stats" class="dashboard-stats" :aria-label="t('dashboard.statsLabel')">
      <RouterLink to="/devices" class="dashboard-stat"><span class="stat-dot"></span><small>{{ t('dashboard.statsDevices') }}</small><strong>{{ stats?.total_devices ?? '—' }}</strong></RouterLink>
      <RouterLink to="/devices" class="dashboard-stat"><span class="stat-dot is-online"></span><small>{{ t('dashboard.statsOnline') }}</small><strong>{{ stats?.online_devices ?? '—' }}</strong></RouterLink>
      <RouterLink to="/devices" class="dashboard-stat"><span class="stat-dot is-offline"></span><small>{{ t('dashboard.statsOffline') }}</small><strong>{{ stats?.offline_devices ?? '—' }}</strong></RouterLink>
      <RouterLink to="/devices" class="dashboard-stat"><span class="stat-dot is-unknown"></span><small>{{ t('dashboard.statsUnknown') }}</small><strong>{{ stats?.unknown_devices ?? '—' }}</strong></RouterLink>
      <RouterLink to="/agents" class="dashboard-stat"><span class="stat-dot is-agent"></span><small>{{ t('dashboard.statsAgents') }}</small><strong>{{ stats?.total_agents ?? '—' }}</strong></RouterLink>
      <RouterLink to="/agents" class="dashboard-stat"><span class="stat-dot is-online"></span><small>{{ t('dashboard.statsAgentsOnline') }}</small><strong>{{ stats?.online_agents ?? '—' }}</strong></RouterLink>
    </section>

    <!-- Pinned / Quick Devices Hero Section (ABOVE THE FOLD) -->
    <section class="space-y-3">
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <h2 class="text-[15px] font-medium text-zinc-900 dark:text-zinc-100">
            {{ t('dashboard.pinnedDevices') }}
          </h2>
          <span class="pinned-count-badge">{{ quickDevices.length }}</span>
        </div>
        <div class="flex items-center gap-2">
          <button
            type="button"
            class="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-zinc-200 bg-white text-zinc-500 transition hover:text-zinc-900 dark:border-[#222633] dark:bg-[#11131a] dark:text-zinc-400 dark:hover:text-zinc-100 md:hidden"
            :disabled="loading || devices.refreshingAll"
            :aria-label="t('dashboard.refreshNow')"
            @click="refresh(true)"
          >
            <AppIcon name="refresh" :size="15" :class="{ 'animate-spin': devices.refreshingAll }" />
          </button>
          <RouterLink to="/devices" class="hidden items-center gap-1 text-xs font-medium text-zinc-500 transition hover:text-zinc-900 dark:text-zinc-400 dark:hover:text-zinc-100 md:inline-flex">
            <span>{{ t('dashboard.viewAllShort') }}</span>
            <span aria-hidden="true">→</span>
          </RouterLink>
        </div>
      </div>

      <div v-if="quickDevices.length === 0" class="card flex flex-col items-center gap-3 py-8 text-center text-sm text-zinc-500 dark:text-zinc-400">
        <p>{{ t('dashboard.noDevices') }}</p>
        <RouterLink to="/devices" class="btn-primary min-h-[38px]">{{ t('dashboard.goAddDevice') }}</RouterLink>
      </div>

      <template v-else>
        <!-- Desktop 4-column vertical cards (matches Style A Desktop Mockup) -->
        <div class="hidden gap-3.5 md:grid md:grid-cols-2 xl:grid-cols-4">
          <article
            v-for="d in quickDevices"
            :key="d.id"
            class="style-a-card"
            :class="{ 'is-offline': d.status === 'offline' }"
          >
            <div class="flex items-center justify-between gap-2">
              <div class="flex items-center gap-2 text-xs font-medium" :class="d.status === 'online' ? 'text-zinc-200' : 'text-zinc-500'">
                <span class="status-dot" :class="`is-${d.status}`"></span>
                <span>{{ deviceStatusLabel(d.status) }}</span>
              </div>
              <button
                type="button"
                class="pin-icon-btn"
                :class="pinnedSet.has(d.id) ? 'is-pinned' : ''"
                :aria-label="pinnedSet.has(d.id) ? t('dashboard.unpinDevice') : t('dashboard.pinDevice')"
                :title="pinnedSet.has(d.id) ? t('dashboard.unpinDevice') : t('dashboard.pinDevice')"
                @click="togglePin(d.id)"
              >
                <AppIcon name="pin" :size="15" />
              </button>
            </div>

            <div class="mt-2 flex items-center gap-2.5">
              <span class="device-kind-icon" :class="d.status === 'offline' ? 'text-zinc-500' : 'text-zinc-200'">
                <AppIcon :name="inferDeviceIcon(d)" :size="20" />
              </span>
              <strong
                class="truncate text-[15px] font-semibold tracking-tight"
                :class="d.status === 'offline' ? 'text-zinc-500 dark:text-zinc-400' : 'text-zinc-900 dark:text-zinc-100'"
              >{{ d.name }}</strong>
            </div>

            <div class="mt-1 space-y-1.5">
              <div class="inset-mono-pill">{{ d.ip || '—' }}</div>
              <div class="inset-mono-pill">{{ d.mac }}</div>
            </div>

            <div class="mt-1 text-xs text-zinc-500 dark:text-zinc-400" :title="formatTime(d.last_checked_at)">
              {{ t('dashboard.lastSeen') }}: {{ formatRelativeTime(d.last_checked_at) }}
            </div>

            <div class="mt-auto grid grid-cols-2 gap-2 pt-2">
              <button
                type="button"
                class="style-a-action-btn"
                :disabled="devices.busyIds.has(d.id) || d.enabled === false"
                @click="wake(d)"
              >
                <AppIcon name="wake" :size="14" class="text-indigo-500 dark:text-indigo-400" />
                <span class="truncate">{{ devices.busyIds.has(d.id) ? t('dashboard.wakeSending') : devices.checkingIds.has(d.id) ? t('dashboard.wakeChecking') : t('dashboard.wakeShort') }}</span>
              </button>
              <button
                type="button"
                class="style-a-action-btn"
                :disabled="!(d.sleep_type === 'ssh' && d.ssh_password_set)"
                :title="d.sleep_type === 'ssh' && d.ssh_password_set ? t('devices.terminal') : t('devices.terminal')"
                @click="openTerminal(d)"
              >
                <AppIcon name="terminalBox" :size="14" class="text-indigo-500/85 dark:text-indigo-400/85" />
                <span class="truncate">{{ t('dashboard.terminalShort') }}</span>
              </button>
            </div>
          </article>
        </div>

        <!-- Mobile 2-column compact device cards -->
        <div class="grid grid-cols-2 gap-2.5 md:hidden">
          <article
            v-for="d in quickDevices"
            :key="`m-${d.id}`"
            class="style-a-mobile-card"
            :class="{ 'is-offline': d.status === 'offline' }"
          >
            <div class="flex items-center justify-between gap-1">
              <div class="flex min-w-0 items-center gap-1.5">
                <span class="status-dot" :class="`is-${d.status}`"></span>
                <strong
                  class="truncate text-[13px] font-semibold leading-tight"
                  :class="d.status === 'offline' ? 'text-zinc-500 dark:text-zinc-400' : 'text-zinc-900 dark:text-zinc-100'"
                >{{ d.name }}</strong>
              </div>
              <button
                type="button"
                class="pin-icon-btn -mr-1 h-6 w-6 shrink-0"
                :class="pinnedSet.has(d.id) ? 'is-pinned' : ''"
                :aria-label="pinnedSet.has(d.id) ? t('dashboard.unpinDevice') : t('dashboard.pinDevice')"
                @click="togglePin(d.id)"
              >
                <AppIcon name="pin" :size="13" />
              </button>
            </div>

            <div class="mt-1.5 space-y-0.5">
              <div class="truncate font-mono text-[11px] leading-tight text-zinc-600 dark:text-zinc-300">
                {{ d.ip || d.mac }}
              </div>
              <div class="truncate text-[10.5px] leading-tight text-zinc-400 dark:text-zinc-500" :title="formatTime(d.last_checked_at)">
                {{ formatRelativeTime(d.last_checked_at) }}
              </div>
            </div>

            <div class="mt-auto flex items-center gap-1.5 pt-2.5">
              <button
                type="button"
                class="style-a-mobile-btn flex-1"
                :disabled="devices.busyIds.has(d.id) || d.enabled === false"
                @click="wake(d)"
              >
                <AppIcon name="wake" :size="12" class="shrink-0 text-indigo-500 dark:text-indigo-400" />
                <span class="truncate">{{ devices.busyIds.has(d.id) ? t('dashboard.wakeSending') : t('dashboard.wakeShort') }}</span>
              </button>
              <button
                v-if="d.sleep_type === 'ssh' && d.ssh_password_set"
                type="button"
                class="style-a-mobile-btn flex-1"
                @click="openTerminal(d)"
              >
                <AppIcon name="terminalBox" :size="12" class="shrink-0 text-indigo-500/85 dark:text-indigo-400/85" />
                <span class="truncate">{{ t('dashboard.terminalShort') }}</span>
              </button>
            </div>
          </article>
        </div>

        <div v-if="devices.allItems.length > 8" class="text-right">
          <RouterLink to="/devices" class="section-link text-xs">
            {{ t('dashboard.viewAllDevices', { count: devices.allItems.length }) }} →
          </RouterLink>
        </div>
      </template>
    </section>


    <!-- Lower 2-column Activity & Tasks -->
    <div class="dashboard-lower-grid">
      <section class="card dashboard-section p-4">
        <div class="section-heading"><div><h2>{{ t('dashboard.upcomingTasks') }}</h2><p>{{ t('dashboard.upcomingTasksHint') }}</p></div><RouterLink to="/tasks" class="section-link">{{ t('dashboard.allTasks') }} →</RouterLink></div>
        <div v-if="!stats?.upcoming_tasks?.length" class="empty-inline">{{ t('dashboard.noUpcomingTasks') }}</div>
        <ul v-else class="dashboard-list"><li v-for="task in stats.upcoming_tasks" :key="task.schedule_id"><span class="list-leading task-leading"><AppIcon name="clock" :size="13" /></span><span class="list-main"><strong>{{ task.name }}</strong><small>{{ task.target_name ?? t('dashboard.targetDeleted') }}</small></span><time :title="formatTime(task.next_run_at)">{{ formatTime(task.next_run_at) }}</time></li></ul>
      </section>
      <section class="card dashboard-section p-4">
        <div class="section-heading"><div><h2>{{ t('dashboard.recentActivity') }}</h2><p>{{ t('dashboard.recentActivityHint') }}</p></div><RouterLink to="/logs" class="section-link">{{ t('dashboard.viewLogs') }} →</RouterLink></div>
        <div v-if="logs.items.length === 0" class="empty-inline">{{ t('dashboard.noLogs') }}</div>
        <ul v-else class="dashboard-list">
          <li v-for="l in logs.items.slice(0, 6)" :key="l.id">
            <span class="list-leading log-leading"><AppIcon name="activity" :size="13" /></span>
            <span class="list-main">
              <strong :title="l.action">{{ formatAuditAction(l.action) }}</strong>
              <small>{{ l.detail }}</small>
            </span>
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
import {
  loadPinnedDeviceIds,
  savePinnedDeviceIds,
  sortQuickWakeDevices,
  togglePinnedDeviceId,
} from '../utils/pinnedDevices'

const devices = useDevicesStore()
const agents = useAgentsStore()
const logs = useLogsStore()
const ui = useUiStore()
const router = useRouter()

const stats = ref<DashboardStats | null>(null)
const error = ref('')
const loading = ref(false)
const verifyWake = ref(false)
const pinnedIds = ref<string[]>(loadPinnedDeviceIds())
const pinnedSet = computed(() => new Set(pinnedIds.value))

const quickDevices = computed(() =>
  sortQuickWakeDevices(devices.allItems, pinnedIds.value).slice(0, 8),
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

function togglePin(id: string) {
  pinnedIds.value = togglePinnedDeviceId(pinnedIds.value, id)
  savePinnedDeviceIds(pinnedIds.value)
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
