<template>
  <div class="fixed inset-0 z-[80] flex items-end justify-center bg-black/60 sm:items-center sm:p-4" @click.self="close">
    <div role="dialog" aria-modal="true" class="card max-h-[92vh] w-full max-w-2xl overflow-y-auto p-5">
      <div class="flex items-center justify-between">
        <h2 class="text-lg font-semibold">{{ editing ? t('forms.editDevice') : t('forms.addDevice') }}</h2>
        <button class="btn-ghost min-h-[44px] min-w-[44px]" @click="close" :aria-label="t('common.close')">✕</button>
      </div>

      <form class="mt-4 space-y-5" @submit.prevent="submit">
        <!-- 基础信息 -->
        <fieldset>
          <legend class="mb-2 text-sm font-semibold">{{ t('forms.basicInfo') }}</legend>
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label class="field">
              <span>{{ t('forms.name') }} *</span>
              <input v-model="form.name" class="input" required maxlength="64" :placeholder="t('forms.namePlaceholder')" />
              <span v-if="errors.name" class="field-error">{{ errors.name }}</span>
            </label>
            <label class="field">
              <span>{{ t('forms.mac') }} *</span>
              <input
                v-model="macInput"
                class="input font-mono"
                required
                placeholder="AA:BB:CC:DD:EE:FF"
                inputmode="text"
                @input="onMacInput"
              />
              <span v-if="macHint" class="field-hint">{{ macHint }}</span>
              <span v-if="errors.mac" class="field-error">{{ errors.mac }}</span>
            </label>
            <label class="field">
              <span>{{ t('forms.ip') }}</span>
              <input v-model="form.ip" class="input font-mono" :placeholder="t('forms.ipPlaceholder')" inputmode="decimal" />
              <span v-if="errors.ip" class="field-error">{{ errors.ip }}</span>
            </label>
            <label class="field">
              <span>{{ t('forms.type') }}</span>
              <select v-model="form.device_type" class="input">
                <option v-for="dt in DEVICE_TYPES" :key="dt.value" :value="dt.value">{{ t(dt.labelKey) }}</option>
              </select>
            </label>
            <label class="field">
              <span>{{ t('forms.group') }}</span>
              <select v-model="form.group_id" class="input">
                <option v-for="g in devices.groups" :key="g.id" :value="g.id">{{ g.name }}</option>
              </select>
              <span v-if="errors.group_id" class="field-error">{{ errors.group_id }}</span>
            </label>
            <label class="field">
              <span>{{ t('forms.agent') }} *</span>
              <select v-model="form.agent_id" class="input" required>
                <option value="" disabled>{{ t('forms.agentPlaceholder') }}</option>
                <option v-for="a in approvedAgents" :key="a.id" :value="a.id">
                  {{ a.name }}（{{ a.id }}）{{ a.status === 'connected' ? '' : t('forms.agentOffline') }}
                </option>
              </select>
              <span v-if="agentOfflineWarning" class="field-hint text-amber-600 dark:text-amber-400">
                ⚠ {{ agentOfflineWarning }}
              </span>
              <span v-if="agentNetworkHint" class="field-hint">{{ agentNetworkHint }}</span>
              <span v-if="errors.agent_id" class="field-error">{{ errors.agent_id }}</span>
            </label>
            <label class="field">
              <span>{{ t('forms.network') }}</span>
              <select v-model="form.network_id" class="input">
                <option value="">{{ t('forms.networkAuto') }}</option>
                <option v-for="n in devices.networks" :key="n.id" :value="n.id">
                  {{ formatNetworkLabel(n) }}
                </option>
              </select>
              <span class="field-hint">{{ t('forms.networkMacScope') }}</span>
              <span v-if="networkMismatchWarning" class="field-hint text-amber-600 dark:text-amber-400">
                ⚠ {{ networkMismatchWarning }}
              </span>
              <span v-if="errors.network_id" class="field-error">{{ errors.network_id }}</span>
            </label>
          </div>
          <label class="mt-3 flex items-center gap-2 text-sm">
            <input v-model="form.enabled" type="checkbox" class="h-5 w-5 accent-blue-600" />
            {{ t('forms.enableDevice') }}
          </label>
          <label class="field mt-3">
            <span>{{ t('forms.remark') }}</span>
            <input v-model="form.remark" class="input" maxlength="500" :placeholder="t('common.optional')" />
          </label>
        </fieldset>

        <!-- 高级配置（可折叠，新增基础设备时更清爽） -->
        <div class="rounded-xl border border-slate-200 dark:border-slate-800">
          <button
            type="button"
            class="flex w-full items-center justify-between px-4 py-3 text-left text-sm font-semibold"
            :aria-expanded="showAdvanced"
            @click="showAdvanced = !showAdvanced"
          >
            <span>{{ t('forms.advancedOptions') }}</span>
            <span class="text-xs font-normal text-blue-600 dark:text-blue-400">{{ showAdvanced ? t('forms.advancedHide') : t('forms.advancedShow') }}</span>
          </button>
          <div v-show="showAdvanced" class="space-y-5 border-t border-slate-200 p-4 dark:border-slate-800">
            <!-- 唤醒配置 -->
            <fieldset>
              <legend class="mb-2 text-sm font-semibold">{{ t('forms.wakeConfig') }}</legend>
              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label class="field">
                  <span>{{ t('forms.broadcast') }}</span>
                  <input v-model="form.broadcast_address" class="input font-mono" placeholder="255.255.255.255" />
                  <span v-if="errors.broadcast_address" class="field-error">{{ errors.broadcast_address }}</span>
                </label>
                <label class="field">
                  <span>{{ t('forms.wolPort') }}</span>
                  <input v-model.number="form.wol_port" class="input" type="number" min="1" max="65535" />
                  <span v-if="errors.wol_port" class="field-error">{{ errors.wol_port }}</span>
                </label>
                <label class="field">
                  <span>{{ t('forms.checkMethod') }}</span>
                  <select v-model="form.status_method" class="input">
                    <option v-for="m in STATUS_METHODS" :key="m.value" :value="m.value">{{ t(m.labelKey) }}</option>
                  </select>
                </label>
                <label class="field">
                  <span>{{ t('forms.checkPort') }}</span>
                  <input v-model.number="form.status_port" class="input" type="number" min="1" max="65535" />
                  <span class="field-hint">{{ t('forms.checkPortHint') }}</span>
                  <span v-if="errors.status_port" class="field-error">{{ errors.status_port }}</span>
                </label>
              </div>
            </fieldset>

            <!-- 远程关机 -->
            <fieldset>
              <legend class="mb-2 text-sm font-semibold">{{ t('forms.sleepConfig') }}</legend>
              <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label class="field">
                  <span>{{ t('forms.sleepAdapter') }}</span>
                  <select v-model="form.sleep_type" class="input">
                    <option value="none">{{ t('forms.sleepNone') }}</option>
                    <option value="http_sol">{{ t('forms.sleepHttp') }}</option>
                    <option value="ssh">{{ t('forms.sleepSsh') }}</option>
                  </select>
                </label>
                <label v-if="form.sleep_type === 'http_sol'" class="field">
                  <span>{{ t('forms.sleepEndpoint') }} *</span>
                  <input v-model="form.sleep_endpoint" class="input font-mono" placeholder="http://192.168.1.29:8009" />
                  <span class="field-hint">{{ t('forms.sleepEndpointHint') }}</span>
                  <span class="field-hint text-amber-600 dark:text-amber-400">⚠ {{ t('forms.sleepHttpWarning') }}</span>
                  <span v-if="errors.sleep_endpoint" class="field-error">{{ errors.sleep_endpoint }}</span>
                </label>
                <template v-if="form.sleep_type === 'ssh'">
                  <label class="field">
                    <span>{{ t('forms.sshOs') }}</span>
                    <select v-model="form.ssh_os" class="input">
                      <option value="linux">{{ t('forms.sshOsLinux') }}</option>
                      <option value="windows">{{ t('forms.sshOsWindows') }}</option>
                    </select>
                  </label>
                  <label class="field">
                    <span>{{ t('forms.sshUser') }} *</span>
                    <input v-model="form.ssh_user" class="input" :placeholder="t('forms.sshUserPlaceholder')" />
                    <span v-if="errors.ssh_user" class="field-error">{{ errors.ssh_user }}</span>
                  </label>
                  <label class="field">
                    <span>{{ t('forms.sshPassword') }} {{ editing ? '' : '*' }}</span>
                    <div class="relative flex items-center">
                      <input
                        v-model="form.ssh_password"
                        :type="showSshPassword ? 'text' : 'password'"
                        class="input pr-16"
                        :placeholder="editing ? t('forms.sshPasswordPlaceholderEdit') : t('common.required')"
                        autocomplete="new-password"
                      />
                      <button
                        type="button"
                        class="btn-ghost absolute right-1 min-h-[34px] px-2 text-xs text-slate-500 dark:text-slate-400"
                        :aria-label="showSshPassword ? t('login.hidePassword') : t('login.showPassword')"
                        @click="showSshPassword = !showSshPassword"
                      >
                        {{ showSshPassword ? t('login.hidePassword') : t('login.showPassword') }}
                      </button>
                    </div>
                    <span class="field-hint">
                      {{ t('forms.sshPasswordHint', { osHint: form.ssh_os === 'windows' ? t('forms.sshPasswordHintWindows') : t('forms.sshPasswordHintLinux') }) }}
                    </span>
                    <span v-if="errors.ssh_password" class="field-error">{{ errors.ssh_password }}</span>
                  </label>
                  <label v-if="form.ssh_os === 'linux'" class="field check">
                    <input v-model="form.ssh_use_sudo" type="checkbox" />
                    <span>{{ t('forms.sshUseSudo') }}</span>
                    <span class="field-hint">
                      {{ t('forms.sshUseSudoHint') }}
                    </span>
                  </label>
                  <label class="field">
                    <span>{{ t('forms.sshPort') }}</span>
                    <input v-model.number="form.ssh_port" class="input" type="number" min="1" max="65535" />
                    <span v-if="errors.ssh_port" class="field-error">{{ errors.ssh_port }}</span>
                  </label>
                </template>
              </div>
            </fieldset>
          </div>
        </div>

        <div v-if="generalError" class="rounded-lg bg-rose-50 px-3 py-2 text-sm text-rose-700 dark:bg-rose-950 dark:text-rose-300">
          {{ generalError }}
        </div>

        <div class="flex justify-end gap-2">
          <button type="button" class="btn-secondary min-h-[44px]" @click="close">{{ t('common.cancel') }}</button>
          <button type="submit" class="btn-primary min-h-[44px]" :disabled="submitting">
            {{ submitting ? t('forms.saving') : editing ? t('forms.saveChanges') : t('forms.addDevice') }}
          </button>
        </div>
      </form>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { ApiError, DEVICE_TYPES, formatNetworkLabel, sshSudoApplies, STATUS_METHODS, type Device, type Network } from '../api/types'
import { getLocaleTag, t } from '../locales'
import { useAgentsStore } from '../stores/agents'
import { useDevicesStore } from '../stores/devices'
import { useUiStore } from '../stores/ui'
import { isValidIPv4, isValidMac, isValidPort, normalizeMacInput } from '../utils/validate'

const props = defineProps<{ editing?: Device | null }>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void }>()

const agents = useAgentsStore()
const devices = useDevicesStore()
const ui = useUiStore()

const editing = computed(() => !!props.editing)
const form = reactive({
  name: props.editing?.name ?? '',
  mac: props.editing?.mac ?? '',
  ip: props.editing?.ip ?? '',
  device_type: props.editing?.device_type ?? 'pc',
  group_id: props.editing?.group_id ?? 'default',
  agent_id: props.editing?.agent_id ?? '',
  network_id: props.editing?.network_id ?? '',
  enabled: props.editing ? props.editing.enabled !== false : true,
  remark: props.editing?.remark ?? '',
  broadcast_address: props.editing?.broadcast_address ?? '255.255.255.255',
  wol_port: props.editing?.wol_port ?? 9,
  status_method: props.editing?.status_method ?? 'ping',
  status_port: props.editing?.status_port ?? 22,
  sleep_type: props.editing?.sleep_type ?? 'none',
  sleep_endpoint: props.editing?.sleep_endpoint ?? '',
  ssh_user: props.editing?.ssh_user ?? '',
  ssh_port: props.editing?.ssh_port ?? 22,
  ssh_os: props.editing?.ssh_os ?? 'linux',
  ssh_use_sudo: props.editing?.ssh_use_sudo ?? false,
  ssh_password: '',
})
const macInput = ref(form.mac)
const showSshPassword = ref(false)
const showAdvanced = ref(
  Boolean(
    props.editing && (
      (props.editing.broadcast_address && props.editing.broadcast_address !== '255.255.255.255') ||
      (props.editing.wol_port && props.editing.wol_port !== 9) ||
      (props.editing.status_method && props.editing.status_method !== 'ping') ||
      (props.editing.sleep_type && props.editing.sleep_type !== 'none')
    )
  )
)
const initialSnapshot = JSON.stringify(form)
const errors = reactive<Record<string, string>>({})
const generalError = ref('')
const submitting = ref(false)

const approvedAgents = computed(() => agents.items.filter((a) => a.status !== 'pending' && a.status !== 'disabled'))

const macHint = computed(() => {
  if (!macInput.value) return ''
  if (isValidMac(macInput.value)) return ''
  return t('forms.macHint')
})

const agentOfflineWarning = computed(() => {
  if (!form.agent_id) return ''
  const a = agents.items.find((x) => x.id === form.agent_id)
  if (a && a.status !== 'connected') return t('forms.agentOfflineWarning', { name: a.name })
  return ''
})

// 所选 Agent 的管理网络（v0.2.9 问题 15）：拉取失败时只留空、不编造。
const agentNetworks = ref<Network[]>([])

async function loadAgentNetworksForSelected() {
  if (!form.agent_id) {
    agentNetworks.value = []
    return
  }
  try {
    const res = await api.listAgentNetworks(form.agent_id)
    agentNetworks.value = res.networks
  } catch {
    agentNetworks.value = []
  }
}

watch(
  () => form.agent_id,
  () => void loadAgentNetworksForSelected(),
)

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && !ui.confirmState) void close()
}

onMounted(() => {
  void loadAgentNetworksForSelected()
  window.addEventListener('keydown', onKeydown)
})

onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
})

const selectedAgent = computed(() => agents.items.find((x) => x.id === form.agent_id))

// Agent ↔ 网络归属提示：管理网络（名称+CIDR）与上报网段。
const agentNetworkHint = computed(() => {
  const a = selectedAgent.value
  if (!a) return ''
  const parts: string[] = []
  const listSep = getLocaleTag() === 'zh-CN' ? '、' : ', '
  if (agentNetworks.value.length > 0) {
    parts.push(t('forms.agentManagedNetworks', { networks: agentNetworks.value.map((n) => formatNetworkLabel(n)).join(listSep) }))
  }
  if (a.subnet) parts.push(t('forms.agentReportedSubnet', { subnet: a.subnet }))
  return parts.length ? t('forms.agentHint', { parts: parts.join(getLocaleTag() === 'zh-CN' ? '，' : ', ') }) : ''
})

// 显式选了 Agent 不管理的网络时提醒（服务端下发睡眠会按问题 7 拦截）。
const networkMismatchWarning = computed(() => {
  if (!form.network_id || !form.agent_id) return ''
  if (agentNetworks.value.length === 0) return ''
  if (agentNetworks.value.some((n) => n.id === form.network_id)) return ''
  return t('forms.networkMismatchWarning')
})

function onMacInput() {
  const normalized = normalizeMacInput(macInput.value)
  macInput.value = normalized
  form.mac = normalized
}

function validateLocal(): boolean {
  Object.keys(errors).forEach((k) => delete errors[k])
  if (!form.name.trim()) errors.name = t('forms.errNameRequired')
  if (!isValidMac(form.mac)) errors.mac = t('forms.errMacInvalid')
  if (form.ip && !isValidIPv4(form.ip)) errors.ip = t('forms.errIpInvalid')
  if (!form.agent_id) errors.agent_id = t('forms.errAgentRequired')
  if (!isValidPort(form.wol_port)) errors.wol_port = t('forms.errWolPort')
  if (!isValidPort(form.status_port)) errors.status_port = t('forms.errCheckPort')
  if (form.broadcast_address && !isValidIPv4(form.broadcast_address)) errors.broadcast_address = t('forms.errBroadcastInvalid')
  if (form.sleep_type === 'http_sol' && !form.sleep_endpoint.trim()) errors.sleep_endpoint = t('forms.errSleepEndpoint')
  if (form.sleep_type === 'ssh') {
    if (!form.ssh_user.trim()) errors.ssh_user = t('forms.errSshUser')
    if (!isValidPort(form.ssh_port)) errors.ssh_port = t('forms.errSshPort')
    // 编辑时密码留空表示保持原密码；但尚未存过密码时必须填。
    if (!form.ssh_password && (!editing.value || !props.editing?.ssh_password_set)) {
      errors.ssh_password = t('forms.errSshPassword')
    }
  }
  const advancedKeys = ['wol_port', 'status_port', 'broadcast_address', 'sleep_endpoint', 'ssh_user', 'ssh_port', 'ssh_password']
  if (advancedKeys.some((k) => Boolean(errors[k]))) showAdvanced.value = true
  return Object.keys(errors).length === 0
}

async function submit() {
  if (submitting.value) return
  generalError.value = ''
  if (!validateLocal()) return
  submitting.value = true
  try {
    const body: Record<string, unknown> = { ...form, name: form.name.trim(), mac: form.mac.toUpperCase() }
    // sudo 只对 SSH 的 Linux 目标有意义；切到 Windows / 非 SSH 时先归零，
    // 避免表单里残留的旧标记被提交（后端与仓库层同样会归零，双保险）。
    if (!sshSudoApplies(form.sleep_type, form.ssh_os)) body.ssh_use_sudo = false
    let warnings: string[] = []
    if (editing.value && props.editing) {
      ;({ warnings } = await devices.update(props.editing.id, body))
      ui.toast(t('forms.updated'), 'success')
    } else {
      ;({ warnings } = await devices.create(body))
      ui.toast(t('forms.created'), 'success')
    }
    for (const w of warnings) ui.toast(w, 'info')
    emit('saved')
    emit('close')
  } catch (e) {
    if (e instanceof ApiError) {
      for (const fe of e.errors) errors[fe.field] = fe.message
      if (e.errors.length === 0) generalError.value = e.message
    } else {
      generalError.value = t('forms.saveFailed')
    }
  } finally {
    submitting.value = false
  }
}

async function close() {
  if (JSON.stringify(form) !== initialSnapshot) {
    const ok = await ui.confirm({
      title: t('forms.unsavedTitle'),
      message: t('forms.unsavedMessage'),
      confirmLabel: t('forms.unsavedDiscard'),
      danger: true,
    })
    if (!ok) return
  }
  emit('close')
}
</script>
