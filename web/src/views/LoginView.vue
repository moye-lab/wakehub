<template>
  <div class="login-shell flex min-h-screen items-center justify-center p-4">
    <div class="card w-full max-w-md p-6 shadow-xl sm:p-8">
      <div class="mb-4 flex items-center justify-end gap-2">
        <button
          type="button"
          class="btn-secondary min-h-[34px] px-2.5 text-xs font-semibold"
          :aria-label="t('common.switchLanguage')"
          :title="t('common.switchLanguage')"
          @click="toggleLocale"
        >
          🌐 {{ currentLocaleLabel }}
        </button>
        <div class="theme-switch" role="group" :aria-label="t('nav.themeMode')">
          <button type="button" :class="{ selected: ui.theme === 'light' }" :aria-label="t('common.themeLight')" :title="t('common.themeLight')" @click="ui.setTheme('light')">☀</button>
          <button type="button" :class="{ selected: ui.theme === 'system' }" :aria-label="t('common.themeSystem')" :title="t('common.themeSystem')" @click="ui.setTheme('system')">◐</button>
          <button type="button" :class="{ selected: ui.theme === 'dark' }" :aria-label="t('common.themeDark')" :title="t('common.themeDark')" @click="ui.setTheme('dark')">☾</button>
        </div>
      </div>

      <div class="flex items-center gap-3">
        <span class="login-mark"><AppIcon name="power" :size="26" /></span>
        <div>
          <h1 class="text-2xl font-bold leading-tight">WakeHub</h1>
          <p class="text-sm text-zinc-500 dark:text-zinc-400">{{ t('login.subtitle') }}</p>
        </div>
      </div>
      <form class="mt-6 space-y-4" @submit.prevent="submit">
        <label class="field">
          <span>{{ t('login.username') }}</span>
          <input
            v-model="form.username"
            class="input"
            type="text"
            required
            autocomplete="username"
            :placeholder="t('login.usernamePlaceholder')"
          />
        </label>
        <label class="field">
          <span>{{ t('login.password') }}</span>
          <div class="relative flex items-center">
            <input
              v-model="form.password"
              class="input pr-16"
              :type="showPassword ? 'text' : 'password'"
              required
              autocomplete="current-password"
              :placeholder="t('login.passwordPlaceholder')"
            />
            <button
              type="button"
              class="btn-ghost absolute right-1 min-h-[36px] px-2 text-xs text-zinc-500 dark:text-zinc-400"
              :aria-label="showPassword ? t('login.hidePassword') : t('login.showPassword')"
              @click="showPassword = !showPassword"
            >
              {{ showPassword ? t('login.hidePassword') : t('login.showPassword') }}
            </button>
          </div>
        </label>
        <p v-if="error" class="rounded-lg bg-rose-50 px-3 py-2 text-sm text-rose-700 dark:bg-rose-950 dark:text-rose-300">
          {{ error }}
        </p>
        <button type="submit" class="btn-primary min-h-[48px] w-full" :disabled="submitting">
          {{ submitting ? t('login.submitting') : t('login.submit') }}
        </button>
      </form>
      <p class="mt-4 text-center text-xs text-slate-400 dark:text-zinc-500">
        {{ t('login.sessionNote') }}
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ApiError } from '../api/types'
import AppIcon from '../components/AppIcon.vue'
import { locale, setLocale, SUPPORTED_LOCALES, t } from '../locales'
import { useAuthStore } from '../stores/auth'
import { useUiStore } from '../stores/ui'

const auth = useAuthStore()
const ui = useUiStore()
const route = useRoute()
const router = useRouter()

const form = reactive({ username: '', password: '' })
const showPassword = ref(false)
const error = ref('')
const submitting = ref(false)

const currentLocaleLabel = computed(() => SUPPORTED_LOCALES.find((l) => l.code === locale.value)?.label ?? locale.value)
function toggleLocale() {
  setLocale(locale.value === 'zh-CN' ? 'en-US' : 'zh-CN')
}

function safeRedirectTarget(): string | null {
  const raw = route.query.redirect
  if (typeof raw !== 'string') return null
  // 仅允许站内相对路径（拒绝 //evil.com 或带协议的绝对 URL）
  if (!/^\/(?!\/)/.test(raw) || raw.startsWith('/login')) return null
  return raw
}

async function submit() {
  if (submitting.value) return
  error.value = ''
  submitting.value = true
  try {
    await auth.login(form.username.trim(), form.password)
    const target = safeRedirectTarget()
    if (target) await router.push(target)
    else await router.push({ name: 'dashboard' })
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : t('login.failed')
  } finally {
    submitting.value = false
  }
}
</script>
