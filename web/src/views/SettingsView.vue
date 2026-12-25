<template>
  <div class="page settings">
    <div class="page-head"><h1>{{ t('settings.title') }}</h1></div>

    <section class="panel">
      <div class="setting">
        <header><h2>{{ t('settings.appearance') }}</h2><p>{{ t('settings.appearanceHint') }}</p></header>
        <div class="segmented self-start justify-self-start" role="group" :aria-label="t('settings.chooseTheme')">
          <button type="button" :class="{ selected: ui.theme === 'light' }" :title="t('settings.themeLightDesc')" @click="ui.setTheme('light')"><AppIcon name="sun" :size="15" />{{ t('common.themeLight') }}</button>
          <button type="button" :class="{ selected: ui.theme === 'dark' }" :title="t('settings.themeDarkDesc')" @click="ui.setTheme('dark')"><AppIcon name="moon" :size="15" />{{ t('common.themeDark') }}</button>
          <button type="button" :class="{ selected: ui.theme === 'system' }" :title="t('settings.themeSystemDesc')" @click="ui.setTheme('system')"><AppIcon name="system" :size="15" />{{ t('common.themeSystem') }}</button>
        </div>
      </div>

      <div class="setting">
        <header><h2>{{ t('settings.wakeBehavior') }}</h2><p>{{ t('settings.wakeBehaviorHint') }}</p></header>
        <label class="btn-secondary self-start justify-self-start">
          <input v-model="verifyWake" type="checkbox" @change="saveVerifyWake" />
          <span>{{ t('dashboard.verifyWake') }}</span>
        </label>
      </div>

      <div class="setting">
        <header><h2>{{ t('settings.accountSecurity') }}</h2></header>
        <dl class="kv">
          <dt>{{ t('settings.currentAdmin') }}</dt>
          <dd>{{ auth.me?.username ?? '—' }} ({{ auth.me?.role ?? '' }})</dd>
          <dt>{{ t('settings.sessionIssued') }}</dt>
          <dd>{{ formatTime(auth.me?.issued_at) }}</dd>
          <dt>{{ t('settings.sessionExpires') }}</dt>
          <dd>{{ formatTime(auth.me?.expires_at) }}{{ t('settings.sessionExpirySuffix') }}</dd>
        </dl>
      </div>

      <div class="setting">
        <header><h2>{{ t('settings.changePassword') }}</h2><p>{{ t('settings.changePasswordHint') }}</p></header>
        <form class="stack max-w-sm" @submit.prevent="changePassword">
          <label class="field">
            <span>{{ t('settings.currentPassword') }} *</span>
            <input v-model="pw.current" class="input" type="password" required autocomplete="current-password" />
            <span v-if="pwErrors.current_password" class="field-error">{{ pwErrors.current_password }}</span>
          </label>
          <label class="field">
            <span>{{ t('settings.newPassword') }} *{{ t('settings.newPasswordHint') }}</span>
            <input v-model="pw.next" class="input" type="password" required autocomplete="new-password" />
            <span v-if="pwErrors.new_password" class="field-error">{{ pwErrors.new_password }}</span>
          </label>
          <label class="field">
            <span>{{ t('settings.confirmNewPassword') }} *</span>
            <input v-model="pw.confirm" class="input" type="password" required autocomplete="new-password" />
          </label>
          <p v-if="pwMessage" class="alert alert-danger">{{ pwMessage }}</p>
          <button type="submit" class="btn-primary self-start" :disabled="pwBusy">{{ pwBusy ? t('settings.changing') : t('settings.changeAndRelogin') }}</button>
        </form>
      </div>

      <div class="setting">
        <header><h2>{{ t('settings.systemInfo') }}</h2></header>
        <dl class="kv">
          <dt>{{ t('settings.serverVersion') }}</dt>
          <dd>v{{ stats?.version ?? '—' }}</dd>
          <dt>{{ t('settings.serverStatus') }}</dt>
          <dd>{{ stats?.server_status ?? '—' }}</dd>
          <dt>{{ t('settings.dbStatus') }}</dt>
          <dd>{{ stats?.db_status ?? '—' }}</dd>
          <dt>{{ t('settings.uptime') }}</dt>
          <dd>{{ stats ? formatUptime(stats.uptime_seconds) : '—' }}</dd>
          <dt>{{ t('settings.devicesAgents') }}</dt>
          <dd>{{ t('settings.deviceAgentCounts', { devices: stats?.total_devices ?? 0, agents: stats?.total_agents ?? 0, online: stats?.online_agents ?? 0 }) }}</dd>
        </dl>
      </div>

      <div class="setting">
        <header><h2>{{ t('settings.backup') }}</h2></header>
        <p class="muted">{{ t('settings.backupHint') }}</p>
      </div>

      <div class="setting">
        <header><h2>{{ t('settings.about') }}</h2></header>
        <div class="stack">
          <p class="muted">{{ t('settings.aboutText', { version: stats?.version ?? '—' }) }}</p>
          <button type="button" class="btn-danger-subtle self-start" @click="logout">{{ t('common.logout') }}</button>
        </div>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError, type DashboardStats } from '../api/types'
import AppIcon from '../components/AppIcon.vue'
import { t } from '../locales'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { formatTime, formatUptime } from '../utils/format'
import { passwordError } from '../utils/validate'

const auth = useAuthStore()
const verifyWake = ref(localStorage.getItem('wakehub_verify_wake') === '1')
function saveVerifyWake() { localStorage.setItem('wakehub_verify_wake', verifyWake.value ? '1' : '0') }
const ui = useUiStore()
const router = useRouter()

const stats = ref<DashboardStats | null>(null)
const pw = reactive({ current: '', next: '', confirm: '' })
const pwErrors = reactive<Record<string, string>>({})
const pwMessage = ref('')
const pwBusy = ref(false)

/**
 * utils/validate.ts 的 passwordError() 返回 forms.* 翻译键（见 forms.ts）；
 * 此处按键映射为 settings.* 文案，未命中时原样展示（后端字段错误同样原样展示，不翻译）。
 */
function translatePasswordError(msg: string): string {
  if (msg === 'forms.passwordTooShort') return t('settings.passwordTooShort')
  if (msg === 'forms.passwordSameAsUsername') return t('settings.passwordSameAsUsername')
  if (msg === 'forms.passwordDefault') return t('settings.passwordIsDefault')
  return msg
}

async function changePassword() {
  pwMessage.value = ''
  Object.keys(pwErrors).forEach((k) => delete pwErrors[k])
  const err = passwordError(pw.next, auth.me?.username ?? '')
  if (err) {
    pwErrors.new_password = translatePasswordError(err)
    return
  }
  if (pw.next !== pw.confirm) {
    pwErrors.new_password = t('settings.passwordMismatch')
    return
  }
  pwBusy.value = true
  try {
    await auth.changePassword(pw.current, pw.next)
    ui.toast(t('settings.passwordChanged'), 'success')
    await router.push({ name: 'login' })
  } catch (e) {
    if (e instanceof ApiError) {
      for (const fe of e.errors) pwErrors[fe.field] = fe.message
      if (e.errors.length === 0) pwMessage.value = e.message
    } else {
      pwMessage.value = t('settings.changeFailed')
    }
  } finally {
    pwBusy.value = false
  }
}

async function logout() {
  const ok = await ui.confirm({
    title: t('common.logout'),
    message: t('common.confirmLogout'),
    confirmLabel: t('common.logout'),
  })
  if (!ok) return
  await auth.logout()
}

onMounted(() => {
  void api.dashboard().then((s) => {
    stats.value = s
  }).catch(() => {
    // 系统信息加载失败不阻塞设置页
  })
})
</script>
