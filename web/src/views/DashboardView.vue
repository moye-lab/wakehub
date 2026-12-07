<template>
  <div class="dashboard-page space-y-4">
    <div v-if="loading && !stats" class="py-8 text-center text-sm text-slate-500">{{ t('common.loading') }}</div>
    <ErrorState v-else-if="error && !stats" :message="error" @retry="refresh" />
    <ErrorState v-else-if="error" :message="error" compact @retry="refresh" />

    <section v-if="stats" class="dashboard-stats" :aria-label="t('dashboard.statsLabel')">
      <RouterLink to="/devices" class="dashboard-stat"><span class="stat-dot dot-blue"></span><small>{{ t('dashboard.statsDevices') }}</small><strong>{{ stats?.total_devices ?? '—' }}</strong></RouterLink>
      <RouterLink to="/devices" class="dashboard-stat"><span class="stat-dot dot-green pulse"></span><small>{{ t('dashboard.statsOnline') }}</small><strong>{{ stats?.online_devices ?? '—' }}</strong></RouterLink>
      <RouterLink to="/devices" class="dashboard-stat"><span class="stat-dot dot-red"></span><small>{{ t('dashboard.statsOffline') }}</small><strong>{{ stats?.offline_devices ?? '—' }}</strong></RouterLink>
      <RouterLink to="/devices" class="dashboard-stat"><span class="stat-dot dot-amber"></span><small>{{ t('dashboard.statsUnknown') }}</small><strong>{{ stats?.unknown_devices ?? '—' }}</strong></RouterLink>
      <RouterLink to="/agents" class="dashboard-stat"><span class="stat-dot dot-violet"></span><small>{{ t('dashboard.statsAgents') }}</small><strong>{{ stats?.total_agents ?? '—' }}</strong></RouterLink>
      <RouterLink to="/agents" class="dashboard-stat"><span class="stat-dot dot-green pulse"></span><small>{{ t('dashboard.statsAgentsOnline') }}</small><strong>{{ stats?.online_agents ?? '—' }}</strong></RouterLink>
    </section>

    <section class="card dashboard-section p-4">
      <div class="section-heading"><div><h2>{{ t('dashboard.quickWake') }}</h2><p>{{ t('dashboard.quickWakeHint') }}</p></div><RouterLink to="/devices" class="section-link">{{ t('dashboard.manageDevices') }} <span>→</span></RouterLink></div>
      <div v-if="devices.items.length === 0" class="py-5 text-center text-sm text-slate-500 dark:text-slate-400">{{ t('dashboard.noDevices') }}</div>
      <div v-else class="quick-device-grid">
        <article v-for="d in devices.items.slice(0, 6)" :key="d.id" class="quick-device-card">
          <div class="quick-device-top"><span class="device-symbol">▣</span><span class="status-chip" :class="`status-${d.status}`"><i></i>{{ deviceStatusLabel(d.status) }}</span></div>
          <strong class="quick-device-name">{{ d.name }}</strong><small class="quick-device-address">{{ d.ip || d.mac }}</small>
          <button class="btn-primary mt-3 min-h-[36px] w-full" :disabled="devices.busyIds.has(d.id) || !d.enabled" @click="wake(d.id)">{{ devices.busyIds.has(d.id) ? t('dashboard.wakeSending') : devices.checkingIds.has(d.id) ? t('dashboard.wakeChecking') : t('dashboard.wake') }}</button>
        </article>
      </div>
    </section>

    <div class="dashboard-lower-grid">
      <section class="card dashboard-section p-4">
        <div class="section-heading"><div><h2>{{ t('dashboard.upcomingTasks') }}</h2><p>{{ t('dashboard.upcomingTasksHint') }}</p></div><RouterLink to="/tasks" class="section-link">{{ t('dashboard.allTasks') }} →</RouterLink></div>
        <div v-if="!stats?.upcoming_tasks?.length" class="empty-inline">{{ t('dashboard.noUpcomingTasks') }}</div>
        <ul v-else class="dashboard-list"><li v-for="task in stats.upcoming_tasks" :key="task.schedule_id"><span class="list-leading task-leading">◷</span><span class="list-main"><strong>{{ task.name }}</strong><small>{{ task.target_name ?? t('dashboard.targetDeleted') }}</small></span><time>{{ formatTime(task.next_run_at) }}</time></li></ul>
      </section>
      <section class="card dashboard-section p-4">
        <div class="section-heading"><div><h2>{{ t('dashboard.recentActivity') }}</h2><p>{{ t('dashboard.recentActivityHint') }}</p></div><RouterLink to="/logs" class="section-link">{{ t('dashboard.viewLogs') }} →</RouterLink></div>
        <div v-if="logs.items.length === 0" class="empty-inline">{{ t('dashboard.noLogs') }}</div>
        <ul v-else class="dashboard-list"><li v-for="l in logs.items.slice(0, 6)" :key="l.id"><span class="list-leading log-leading">↗</span><span class="list-main"><strong>{{ l.action }}</strong><small>{{ l.detail }}</small></span><time>{{ formatTime(l.created_at) }}</time></li></ul>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api } from '../api'
import { ApiError, type DashboardStats } from '../api/types'
import ErrorState from '../components/ErrorState.vue'
import { t } from '../locales'
import { useAgentsStore } from '../stores/agents'
import { useDevicesStore } from '../stores/devices'
import { useLogsStore } from '../stores/logs'
import { useUiStore } from '../stores/ui'
import { formatTime } from '../utils/format'

const devices = useDevicesStore()
const agents = useAgentsStore()
const logs = useLogsStore()
const ui = useUiStore()

const stats = ref<DashboardStats | null>(null)
const error = ref('')
const loading = ref(false)

function deviceStatusLabel(s: string): string {
  switch (s) {
    case 'online': return t('common.online')
    case 'offline': return t('common.offline')
    case 'unknown': return t('common.unknown')
    case 'checking': return t('dashboard.statusChecking')
    default: return s
  }
}

async function refresh() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    const [st] = await Promise.allSettled([
      api.dashboard(),
      devices.load(),
      agents.load(),
      logs.load(),
    ])
    if (st.status === 'fulfilled') stats.value = st.value
    else throw st.reason
    // 刷新即最新（V-N2）：后台自动检测当前页设备，完成后重取统计，
    // 让在线/离线计数与最新状态一致；不阻塞页面渲染。
    void devices.refreshAll().then(async () => {
      try {
        stats.value = await api.dashboard()
      } catch {
        /* 保留旧统计 */
      }
    })
  } catch (e) {
    // allSettled：部分失败不丢全部结果（审计 §六：Promise.all 全有或全无问题）。
    error.value = e instanceof ApiError ? e.message : t('dashboard.loadFailed')
  } finally {
    loading.value = false
  }
}

async function wake(id: string) {
  try {
    const res = await devices.wake(id, false)
    ui.toast(t('dashboard.wakeSent', { mac: res.mac }), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('dashboard.wakeFailed'), 'error')
  }
}

onMounted(() => {
  void refresh()
})
</script>
