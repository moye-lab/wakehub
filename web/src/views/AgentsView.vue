<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h1 class="text-xl font-bold">{{ t('agents.title') }}</h1>
      <button class="btn-primary min-h-[44px]" @click="showCreate = true">{{ t('agents.preissue') }}</button>
    </div>

    <p class="text-sm text-zinc-500 dark:text-zinc-400">
      {{ t('agents.intro') }}
      <span v-if="agents.pendingCount() > 0" class="font-medium text-amber-600 dark:text-amber-400">
        {{ t('agents.pendingNow', { count: agents.pendingCount() }) }}
      </span>
    </p>

    <ErrorState v-if="agents.error && agents.items.length > 0" :message="agents.error" compact @retry="retry" />
    <div v-if="agents.loading" class="py-8 text-center text-sm text-zinc-500">{{ t('common.loading') }}</div>
    <ErrorState v-else-if="agents.error" :message="agents.error" @retry="retry" />
    <EmptyState
      v-else-if="agents.items.length === 0"
      :title="t('agents.emptyTitle')"
      :hint="t('agents.emptyHint')"
      icon="📡"
    />
    <div v-else class="grid gap-4 md:grid-cols-2">
      <div v-for="a in agents.items" :key="a.id" class="card space-y-3 p-4">
        <div class="flex items-start justify-between gap-2">
          <div class="min-w-0">
            <div class="truncate font-semibold">{{ a.name }}</div>
            <div class="truncate font-mono text-xs text-zinc-500 dark:text-zinc-400">{{ a.id }}</div>
          </div>
          <StatusBadge
            :tone="a.status === 'connected' ? 'green' : a.status === 'pending' ? 'amber' : a.status === 'disabled' ? 'red' : 'gray'"
            :label="agentStatusLabel(a.status)"
          />
        </div>
        <dl class="grid grid-cols-2 gap-x-3 gap-y-1 text-xs">
          <dt class="text-zinc-500 dark:text-zinc-400">IP</dt><dd class="font-mono break-all">{{ a.ip || '—' }}</dd>
          <dt class="text-zinc-500 dark:text-zinc-400">{{ t('agents.os') }}</dt><dd>{{ a.os || '—' }} / {{ a.arch || '—' }}</dd>
          <dt class="text-zinc-500 dark:text-zinc-400">{{ t('agents.version') }}</dt><dd>{{ a.version || '—' }}</dd>
          <dt class="text-zinc-500 dark:text-zinc-400">{{ t('agents.subnet') }}</dt><dd class="font-mono break-all">{{ a.subnet || '—' }}</dd>
          <dt class="text-zinc-500 dark:text-zinc-400">{{ t('agents.lastHeartbeat') }}</dt><dd>{{ formatTime(a.last_heartbeat_at) }}</dd>
          <dt class="text-zinc-500 dark:text-zinc-400">{{ t('agents.lastSeen') }}</dt><dd>{{ formatTime(a.last_seen_at) }}</dd>
        </dl>
        <div>
          <div class="mb-1 text-xs font-medium text-zinc-500 dark:text-zinc-400">{{ t('agents.allowlist') }}</div>
          <div class="flex flex-wrap gap-1.5">
            <span v-for="s in a.allowed_subnets" :key="s" class="inline-flex items-center gap-1 rounded-full bg-zinc-100 px-2 py-0.5 font-mono text-xs dark:bg-[#151822]">
              {{ s }}
              <button class="text-rose-500" :aria-label="t('agents.removeSubnetAria', { cidr: s })" @click="removeSubnet(a, s)">✕</button>
            </span>
            <span v-if="!a.allowed_subnets?.length" class="text-xs text-slate-400">{{ t('agents.notConfigured') }}</span>
          </div>
          <form class="mt-2 flex gap-2" @submit.prevent="addSubnet(a)">
            <input v-model="subnetInputs[a.id]" class="input min-h-[44px] flex-1 font-mono" :placeholder="t('agents.addSubnetPlaceholder')" />
            <button type="submit" class="btn-secondary min-h-[44px]">{{ t('common.add') }}</button>
          </form>
        </div>
        <div>
          <div class="mb-1 text-xs font-medium text-zinc-500 dark:text-zinc-400">{{ t('agents.managedNetworks') }}</div>
          <div class="flex flex-wrap gap-1.5">
            <span v-for="n in agentNetworks[a.id] ?? []" :key="n.id" class="inline-flex items-center gap-1 rounded-full bg-blue-50 px-2 py-0.5 text-xs text-indigo-600 dark:bg-blue-950 dark:text-indigo-300">
              {{ formatNetworkLabel(n) }}
            </span>
            <span v-if="!(agentNetworks[a.id] ?? []).length" class="text-xs text-slate-400">{{ t('agents.unassigned') }}</span>
          </div>
        </div>
        <div class="grid grid-cols-2 gap-2 border-t border-zinc-100 pt-3 dark:border-[#222633] sm:flex sm:flex-wrap sm:gap-1.5">
          <button v-if="a.status === 'pending'" class="btn-primary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="agents.busyIds.has(a.id)" @click="approve(a)">{{ t('agents.approve') }}</button>
          <button v-if="a.status === 'pending'" class="btn-danger-subtle min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="agents.busyIds.has(a.id)" @click="reject(a)">{{ t('agents.reject') }}</button>
          <button v-if="a.status !== 'pending'" class="btn-secondary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="agents.busyIds.has(a.id)" @click="reissue(a)">{{ t('agents.reissue') }}</button>
          <button v-if="a.status !== 'pending'" class="btn-secondary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="agents.busyIds.has(a.id)" @click="revoke(a)">{{ t('agents.revoke') }}</button>
          <button v-if="a.status === 'disabled'" class="btn-primary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="agents.busyIds.has(a.id)" @click="enable(a)">{{ t('common.enable') }}</button>
          <button v-if="a.status !== 'disabled' && a.status !== 'pending'" class="btn-secondary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="agents.busyIds.has(a.id)" @click="disable(a)">{{ t('common.disable') }}</button>
          <button class="btn-danger-subtle min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="agents.busyIds.has(a.id)" @click="removeAgent(a)">{{ t('common.delete') }}</button>
        </div>
      </div>
    </div>

    <!-- 预签发表单 -->
    <div v-if="showCreate" class="fixed inset-0 z-[80] flex items-end justify-center bg-black/60 sm:items-center sm:p-4" @click.self="showCreate = false">
      <div role="dialog" aria-modal="true" class="card w-full max-w-md p-5">
        <div class="flex items-center justify-between">
          <h2 class="text-lg font-semibold">{{ t('agents.preissueTitle') }}</h2>
          <button class="btn-ghost min-h-[44px] min-w-[44px]" @click="showCreate = false" :aria-label="t('common.close')">✕</button>
        </div>
        <form class="mt-4 space-y-4" @submit.prevent="create">
          <label class="field">
            <span>{{ t('agents.agentIdLabel') }}</span>
            <input v-model="createForm.agent_id" class="input font-mono" :placeholder="t('agents.agentIdPlaceholder')" />
            <span class="field-hint">{{ t('agents.agentIdHint') }}</span>
          </label>
          <label class="field">
            <span>{{ t('agents.nameLabel') }}</span>
            <input v-model="createForm.name" class="input" required maxlength="64" :placeholder="t('agents.namePlaceholder')" />
          </label>
          <label class="field">
            <span>{{ t('agents.subnetLabel') }}</span>
            <input v-model="createForm.subnet" class="input font-mono" :placeholder="t('agents.subnetPlaceholder')" />
            <span class="field-hint">{{ t('agents.subnetHint') }}</span>
          </label>
          <p v-if="createError" class="rounded-lg bg-rose-50 px-3 py-2 text-sm text-rose-700 dark:bg-rose-950 dark:text-rose-300">{{ createError }}</p>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn-secondary min-h-[44px]" @click="showCreate = false">{{ t('common.cancel') }}</button>
            <button type="submit" class="btn-primary min-h-[44px]" :disabled="creating">{{ t('agents.createAndIssue') }}</button>
          </div>
        </form>
      </div>
    </div>

    <AgentTokenModal
      v-if="agents.lastIssuedToken"
      :token="agents.lastIssuedToken.token"
      @close="agents.lastIssuedToken = null"
    />
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { ApiError, formatNetworkLabel, type Agent, type Network } from '../api/types'
import AgentTokenModal from '../components/AgentTokenModal.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { t } from '../locales'
import { useAgentsStore } from '../stores/agents'
import { useUiStore } from '../stores/ui'
import { formatTime } from '../utils/format'
import { isValidCIDR } from '../utils/validate'

const agents = useAgentsStore()
const ui = useUiStore()

const showCreate = ref(false)
const creating = ref(false)
const createError = ref('')
const createForm = reactive({ agent_id: '', name: '', subnet: '' })
const subnetInputs = reactive<Record<string, string>>({})
/** 各 Agent 管理的网络（v0.2.9 问题 2），只读展示，分配走 API。 */
const agentNetworks = reactive<Record<string, Network[]>>({})

async function loadAgentNetworks() {
  for (const a of agents.items) {
    try {
      const res = await api.listAgentNetworks(a.id)
      agentNetworks[a.id] = res.networks
    } catch {
      agentNetworks[a.id] = []
    }
  }
}

function agentStatusLabel(s: string): string {
  switch (s) {
    case 'pending': return t('agents.statusPending')
    case 'approved': return t('agents.statusApproved')
    case 'connected': return t('common.online')
    case 'disabled': return t('agents.statusDisabled')
    default: return s
  }
}

async function create() {
  createError.value = ''
  if (!createForm.name.trim()) {
    createError.value = t('agents.nameRequired')
    return
  }
  if (createForm.agent_id && !/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/.test(createForm.agent_id)) {
    createError.value = t('agents.agentIdInvalid')
    return
  }
  if (createForm.subnet && !isValidCIDR(createForm.subnet)) {
    createError.value = t('agents.subnetInvalid')
    return
  }
  creating.value = true
  try {
    await agents.create({
      agent_id: createForm.agent_id || undefined,
      name: createForm.name.trim(),
      subnet: createForm.subnet || undefined,
    })
    showCreate.value = false
    createForm.agent_id = ''
    createForm.name = ''
    createForm.subnet = ''
    ui.toast(t('agents.createdToast'), 'success')
  } catch (e) {
    createError.value = e instanceof ApiError ? e.message : t('agents.createFailed')
  } finally {
    creating.value = false
  }
}

async function approve(a: Agent) {
  try {
    await agents.approve(a.id)
    ui.toast(t('agents.approvedToast', { name: a.name }), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.approveFailed'), 'error')
  }
}

async function reject(a: Agent) {
  const ok = await ui.confirm({
    title: t('agents.rejectTitle'),
    message: t('agents.rejectMessage', { name: a.name }),
    confirmLabel: t('agents.rejectConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await agents.reject(a.id)
    ui.toast(t('agents.rejectedToast'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.rejectFailed'), 'error')
  }
}

async function revoke(a: Agent) {
  const ok = await ui.confirm({
    title: t('agents.revokeTitle'),
    message: t('agents.revokeMessage', { name: a.name }),
    confirmLabel: t('agents.revokeConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await agents.revokeToken(a.id)
    ui.toast(t('agents.revokedToast'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.revokeFailed'), 'error')
  }
}

async function reissue(a: Agent) {
  const ok = await ui.confirm({
    title: t('agents.reissueTitle'),
    message: t('agents.reissueMessage', { name: a.name }),
    confirmLabel: t('agents.reissueConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await agents.reissueToken(a.id)
    ui.toast(t('agents.reissuedToast'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.reissueFailed'), 'error')
  }
}

async function disable(a: Agent) {
  const ok = await ui.confirm({
    title: t('agents.disableTitle'),
    message: t('agents.disableMessage', { name: a.name }),
    confirmLabel: t('agents.disableConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await agents.disable(a.id)
    ui.toast(t('agents.disabledToast'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.disableFailed'), 'error')
  }
}

async function enable(a: Agent) {
  try {
    await agents.enable(a.id)
    ui.toast(t('agents.enabledToast'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.enableFailed'), 'error')
  }
}

async function removeAgent(a: Agent) {
  const ok = await ui.confirm({
    title: t('agents.deleteTitle'),
    message: t('agents.deleteMessage', { name: a.name }),
    confirmLabel: t('agents.deleteConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await agents.remove(a.id)
    ui.toast(t('agents.deletedToast'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.deleteFailed'), 'error')
  }
}

async function addSubnet(a: Agent) {
  const cidr = (subnetInputs[a.id] ?? '').trim()
  if (!isValidCIDR(cidr)) {
    ui.toast(t('agents.subnetInvalid'), 'error')
    return
  }
  try {
    await agents.addSubnet(a.id, cidr)
    subnetInputs[a.id] = ''
    ui.toast(t('agents.allowlistUpdated'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.addSubnetFailed'), 'error')
  }
}

async function removeSubnet(a: Agent, cidr: string) {
  const ok = await ui.confirm({
    title: t('agents.removeSubnetTitle'),
    message: t('agents.removeSubnetMessage', { name: a.name, cidr }),
    confirmLabel: t('agents.removeSubnetConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await agents.removeSubnet(a.id, cidr)
    ui.toast(t('agents.allowlistUpdated'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('agents.removeSubnetFailed'), 'error')
  }
}

onMounted(() => {
  void agents.load().then(() => void loadAgentNetworks())
})

// 加载失败后重试（保留列表，管理网络一并重拉）。
function retry() {
  void agents.load().then(() => void loadAgentNetworks())
}
</script>
