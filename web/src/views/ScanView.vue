<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h1 class="text-xl font-bold">{{ t('scan.title') }}</h1>
      <button class="btn-secondary min-h-[44px]" :disabled="scan.recentLoading" @click="loadRecent">{{ scan.recentLoading ? t('scan.refreshing') : t('scan.viewRecent') }}</button>
    </div>

    <!-- 步骤 1：发起扫描 -->
    <div class="card p-4">
      <h2 class="text-sm font-semibold">{{ t('scan.step1') }}</h2>
      <form class="mt-3 flex flex-wrap items-end gap-3" @submit.prevent="startScan">
        <label class="field min-w-52 flex-1">
          <span>{{ t('scan.agentLabel') }}</span>
          <select v-model="form.agent_id" class="input" required @change="onAgentChange">
            <option value="" disabled>{{ t('scan.selectAgent') }}</option>
            <option v-for="a in agents.items" :key="a.id" :value="a.id">
              {{ a.name }}（{{ a.status === 'connected' ? t('common.online') : agentStatusLabel(a.status) }}）
            </option>
          </select>
        </label>
        <label class="field min-w-52 flex-1">
          <span>{{ t('scan.cidrLabel') }}</span>
          <input v-model="form.cidr" class="input font-mono" :placeholder="t('scan.cidrPlaceholder')" required />
          <span v-if="cidrHint" class="field-hint">{{ cidrHint }}</span>
        </label>
        <button type="submit" class="btn-primary min-h-[44px]" :disabled="scan.starting || !form.agent_id">
          {{ scan.starting ? t('scan.creating') : t('scan.startScan') }}
        </button>
      </form>
      <p class="mt-2 text-xs text-zinc-500 dark:text-zinc-400">
        {{ t('scan.hint') }}
      </p>
    </div>

    <!-- 步骤 2：进度 -->
    <div v-if="scan.current" class="card p-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h2 class="text-sm font-semibold">
          {{ t('scan.step2') }}
          <StatusBadge
            :tone="scan.current.status === 'completed' ? 'green' : scan.current.status === 'running' ? 'blue' : scan.current.status === 'failed' ? 'red' : 'gray'"
            :label="scanStatusLabel(scan.current.status)"
          />
        </h2>
        <button
          v-if="scan.current.status === 'running'"
          class="btn-danger min-h-[44px]"
          @click="cancelScan"
        >
          {{ t('scan.cancelScan') }}
        </button>
      </div>
      <div class="mt-3">
        <div class="flex justify-between text-xs text-zinc-500 dark:text-zinc-400">
          <span>{{ t('scan.probed', { scanned: scan.current.progress.scanned, total: scan.current.progress.total }) }}</span>
          <span>{{ t('scan.foundFailed', { found: scan.current.progress.found, failed: scan.current.progress.failed }) }}</span>
        </div>
        <div class="mt-1 h-2 overflow-hidden rounded-full bg-zinc-200 dark:bg-[#1e222e]" role="progressbar" :aria-valuenow="progressPct" aria-valuemin="0" aria-valuemax="100">
          <div class="h-full bg-indigo-500 transition-all" :style="{ width: `${progressPct}%` }" />
        </div>
        <p v-if="scan.current.error" class="mt-2 text-sm text-rose-600 dark:text-rose-400">{{ scan.current.error }}</p>
        <p class="mt-2 text-xs text-zinc-500 dark:text-zinc-400">
          {{ scan.current.agent_id }} · {{ scan.current.cidr }} · {{ t('scan.startedAt', { time: formatTime(scan.current.started_at) }) }}
          <span v-if="scan.current.finished_at">· {{ t('scan.finishedAt', { time: formatTime(scan.current.finished_at) }) }} · {{ t('scan.duration', { duration: formatDurationMs(scan.current.duration_ms) }) }}</span>
        </p>
      </div>

      <!-- 步骤 3：结果与导入 -->
      <div v-if="scan.current.status === 'completed' || scan.current.status === 'cancelled'" class="mt-5">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h3 class="text-sm font-semibold">{{ t('scan.step3Results', { count: scan.current.results.length }) }}</h3>
          <div class="flex flex-wrap gap-2">
            <button class="btn-secondary min-h-[44px]" @click="scan.selectAll(importable)">{{ t('scan.selectAllImportable') }}</button>
            <button class="btn-secondary min-h-[44px]" @click="scan.clearSelection">{{ t('scan.clearSelection') }}</button>
            <button class="btn-primary min-h-[44px]" :disabled="scan.selected.size === 0 || scan.importing" @click="doImport">
              {{ scan.importing ? t('scan.importing') : t('scan.importSelected', { count: scan.selected.size }) }}
            </button>
          </div>
        </div>
        <div v-if="scan.current.results.length === 0" class="py-4 text-xs text-zinc-500 dark:text-zinc-400">
          {{ t('scan.noDevices') }}
        </div>
        <template v-else>
          <!-- 桌面端表格 -->
          <div class="mt-3 hidden overflow-x-auto sm:block">
            <table class="w-full min-w-[680px] text-left text-sm">
              <thead class="border-b border-zinc-200 dark:border-[#222633]">
                <tr>
                  <th class="py-2 pr-2"><span class="sr-only">{{ t('scan.select') }}</span></th>
                  <th class="py-2 pr-2">{{ t('scan.deviceName') }}</th>
                  <th class="py-2 pr-2">IP</th>
                  <th class="py-2 pr-2">MAC</th>
                  <th class="py-2 pr-2">{{ t('scan.vendor') }}</th>
                  <th class="py-2 pr-2">{{ t('scan.status') }}</th>
                  <th class="py-2">{{ t('scan.discoveredAt') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="d in scan.current.results" :key="d.mac" class="border-b border-zinc-100 last:border-0 dark:border-[#222633]">
                  <td class="py-2 pr-2">
                    <input
                      :checked="scan.selected.has(d.mac)"
                      :disabled="d.exists"
                      type="checkbox"
                      class="h-5 w-5 accent-indigo-500"
                      :aria-label="t('scan.selectDevice', { ip: d.ip })"
                      @change="scan.toggleSelect(d)"
                    />
                  </td>
                  <td class="py-2 pr-2">
                    <input
                      v-if="!d.exists"
                      v-model="customNames[d.mac]"
                      class="input h-9 min-w-[140px] max-w-[180px] text-xs"
                      maxlength="64"
                      :placeholder="defaultNameForIp(d.ip)"
                    />
                    <span v-else class="text-xs text-slate-400">—</span>
                  </td>
                  <td class="py-2 pr-2 font-mono text-xs">{{ d.ip }}</td>
                  <td class="py-2 pr-2 font-mono text-xs">{{ d.mac }}</td>
                  <td class="py-2 pr-2 text-xs">{{ d.vendor }}</td>
                  <td class="py-2 pr-2">
                    <StatusBadge v-if="d.exists" tone="gray" :label="t('scan.exists')" />
                    <StatusBadge v-else tone="green" :label="t('scan.newFound')" />
                  </td>
                  <td class="py-2 text-xs text-zinc-500 dark:text-zinc-400">{{ formatTime(d.first_seen_at) }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <!-- 移动端卡片列表（避免横向滑表格） -->
          <div class="mt-3 space-y-2.5 sm:hidden">
            <article
              v-for="d in scan.current.results"
              :key="`m-${d.mac}`"
              class="rounded-xl border border-zinc-200 p-3 dark:border-[#222633]"
            >
              <div class="flex items-center justify-between gap-2">
                <label class="flex items-center gap-2 font-mono text-sm font-semibold">
                  <input
                    :checked="scan.selected.has(d.mac)"
                    :disabled="d.exists"
                    type="checkbox"
                    class="h-5 w-5 accent-indigo-500"
                    :aria-label="t('scan.selectDevice', { ip: d.ip })"
                    @change="scan.toggleSelect(d)"
                  />
                  {{ d.ip }}
                </label>
                <StatusBadge v-if="d.exists" tone="gray" :label="t('scan.exists')" />
                <StatusBadge v-else tone="green" :label="t('scan.newFound')" />
              </div>
              <div class="mt-1.5 font-mono text-xs text-zinc-500 dark:text-zinc-400">{{ d.mac }}</div>
              <div v-if="d.vendor" class="mt-1 text-xs text-zinc-500 dark:text-zinc-400">{{ d.vendor }}</div>
              <div v-if="!d.exists" class="mt-2">
                <input
                  v-model="customNames[d.mac]"
                  class="input h-9 text-xs"
                  maxlength="64"
                  :placeholder="`${t('scan.deviceName')}（${defaultNameForIp(d.ip)}）`"
                />
              </div>
            </article>
          </div>
        </template>

        <div v-if="scan.lastImport" class="mt-3 rounded-lg bg-emerald-50 px-3 py-2.5 text-sm text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span>{{ t('scan.importSummary', { imported: scan.lastImport.imported, skipped: scan.lastImport.skipped }) }}</span>
            <RouterLink to="/devices" class="font-semibold underline underline-offset-2">{{ t('scan.goToDevices') }}</RouterLink>
          </div>
          <ul class="mt-1 list-disc pl-5 text-xs">
            <li v-for="r in scan.lastImport.results" :key="r.mac">
              {{ r.ip }} · {{ r.mac }} — {{ r.status === 'created' ? t('scan.created') : t('scan.skippedReason', { reason: r.reason }) }}
            </li>
          </ul>
        </div>
      </div>
    </div>

    <!-- 最近扫描 -->
    <div class="card p-4">
      <h2 class="text-sm font-semibold">{{ t('scan.recentTitle') }}</h2>
      <ErrorState v-if="scan.error" :message="scan.error" @retry="loadRecent" />
      <div v-else-if="scan.recent.length === 0" class="py-4 text-xs text-zinc-500 dark:text-zinc-400">
        {{ t('scan.noRecent') }}<span v-if="scan.recentRefreshedAt">{{ t('scan.recentRefreshed', { time: formatTime(scan.recentRefreshedAt) }) }}</span>
      </div>
      <ul v-else class="mt-3 space-y-2 text-sm">
        <li
          v-for="item in scan.recent"
          :key="item.scan_id"
          class="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-zinc-50 px-3 py-2 dark:bg-[#151822]"
        >
          <span class="min-w-0">
            <span class="font-mono text-xs">{{ item.cidr }}</span>
            <span class="text-xs text-zinc-500 dark:text-zinc-400"> · {{ item.agent_id }} · {{ t('scan.foundCount', { count: item.progress.found }) }}</span>
          </span>
          <span class="flex items-center gap-2">
            <StatusBadge
              :tone="item.status === 'completed' ? 'green' : item.status === 'running' ? 'blue' : item.status === 'failed' ? 'red' : 'gray'"
              :label="scanStatusLabel(item.status)"
            />
            <button class="btn-secondary min-h-[44px] px-3" @click="openScan(item.scan_id)">{{ t('scan.view') }}</button>
          </span>
        </li>
      </ul>
    </div>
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
