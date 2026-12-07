<template>
  <div class="space-y-6">
    <h1 class="text-xl font-bold">{{ t('settings.title') }}</h1>

    <!-- 外观 -->
    <section class="card p-4">
      <div class="section-heading"><div><h2>{{ t('settings.appearance') }}</h2><p>{{ t('settings.appearanceHint') }}</p></div></div>
      <div class="theme-choice-grid" role="group" :aria-label="t('settings.chooseTheme')">
        <button class="theme-choice" :class="{ active: ui.theme === 'light' }" @click="ui.setTheme('light')"><span class="theme-preview preview-light">☀</span><strong>{{ t('common.themeLight') }}</strong><small>{{ t('settings.themeLightDesc') }}</small></button>
        <button class="theme-choice" :class="{ active: ui.theme === 'dark' }" @click="ui.setTheme('dark')"><span class="theme-preview preview-dark">☾</span><strong>{{ t('common.themeDark') }}</strong><small>{{ t('settings.themeDarkDesc') }}</small></button>
        <button class="theme-choice" :class="{ active: ui.theme === 'system' }" @click="ui.setTheme('system')"><span class="theme-preview preview-system">◐</span><strong>{{ t('common.themeSystem') }}</strong><small>{{ t('settings.themeSystemDesc') }}</small></button>
      </div>
    </section>

    <!-- 账号与安全 -->
    <section class="card p-4">
      <h2 class="text-sm font-semibold">{{ t('settings.accountSecurity') }}</h2>
      <dl class="mt-3 grid grid-cols-1 gap-y-1 text-sm sm:grid-cols-2">
        <dt class="text-slate-500 dark:text-slate-400">{{ t('settings.currentAdmin') }}</dt>
        <dd>{{ auth.me?.username ?? '—' }} ({{ auth.me?.role ?? '' }})</dd>
        <dt class="text-slate-500 dark:text-slate-400">{{ t('settings.sessionIssued') }}</dt>
        <dd>{{ formatTime(auth.me?.issued_at) }}</dd>
        <dt class="text-slate-500 dark:text-slate-400">{{ t('settings.sessionExpires') }}</dt>
        <dd>{{ formatTime(auth.me?.expires_at) }}{{ t('settings.sessionExpirySuffix') }}</dd>
      </dl>

      <form class="mt-5 space-y-3" @submit.prevent="changePassword">
        <h3 class="text-sm font-medium">{{ t('settings.changePassword') }}</h3>
        <p class="text-xs text-slate-500 dark:text-slate-400">
          {{ t('settings.changePasswordHint') }}
        </p>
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
        <p v-if="pwMessage" class="rounded-lg bg-rose-50 px-3 py-2 text-sm text-rose-700 dark:bg-rose-950 dark:text-rose-300">{{ pwMessage }}</p>
        <button type="submit" class="btn-primary min-h-[44px]" :disabled="pwBusy">
          {{ pwBusy ? t('settings.changing') : t('settings.changeAndRelogin') }}
        </button>
      </form>
    </section>

    <!-- 系统信息 -->
    <section class="card p-4">
      <h2 class="text-sm font-semibold">{{ t('settings.systemInfo') }}</h2>
      <dl class="mt-3 grid grid-cols-1 gap-y-1 text-sm sm:grid-cols-2">
        <dt class="text-slate-500 dark:text-slate-400">{{ t('settings.serverVersion') }}</dt>
        <dd>v{{ stats?.version ?? '—' }}</dd>
        <dt class="text-slate-500 dark:text-slate-400">{{ t('settings.serverStatus') }}</dt>
        <dd>{{ stats?.server_status ?? '—' }}</dd>
        <dt class="text-slate-500 dark:text-slate-400">{{ t('settings.dbStatus') }}</dt>
        <dd>{{ stats?.db_status ?? '—' }}</dd>
        <dt class="text-slate-500 dark:text-slate-400">{{ t('settings.uptime') }}</dt>
        <dd>{{ stats ? formatUptime(stats.uptime_seconds) : '—' }}</dd>
        <dt class="text-slate-500 dark:text-slate-400">{{ t('settings.devicesAgents') }}</dt>
        <dd>{{ t('settings.deviceAgentCounts', { devices: stats?.total_devices ?? 0, agents: stats?.total_agents ?? 0, online: stats?.online_agents ?? 0 }) }}</dd>
      </dl>
    </section>

    <!-- 数据备份 -->
    <section class="card p-4">
      <h2 class="text-sm font-semibold">{{ t('settings.backup') }}</h2>
      <p class="mt-2 text-sm text-slate-600 dark:text-slate-300">
        {{ t('settings.backupHint') }}
      </p>
    </section>

    <!-- 关于 -->
    <section class="card p-4">
      <h2 class="text-sm font-semibold">{{ t('settings.about') }}</h2>
      <p class="mt-2 text-sm text-slate-600 dark:text-slate-300">
        {{ t('settings.aboutText', { version: stats?.version ?? '—' }) }}
      </p>
      <button class="btn-danger mt-4 min-h-[44px]" @click="logout">{{ t('common.logout') }}</button>
    </section>
  </div>
</template>

<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { ApiError, type DashboardStats } from '../api/types'
import { t } from '../locales'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'
import { formatTime, formatUptime } from '../utils/format'
import { passwordError } from '../utils/validate'

const auth = useAuthStore()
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
