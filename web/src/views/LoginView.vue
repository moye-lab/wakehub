<template>
  <div class="login-shell">
    <div class="w-full max-w-[380px]">
      <div class="panel login-box">
        <div class="brand login-brand">
          <img class="login-logo" src="/icons/icon-192.png" width="128" height="128" alt="" />
          <h1 class="sr-only">WakeHub</h1>
        </div>
        <p class="muted text-center">{{ t('login.subtitle') }}</p>
        <form class="stack mt-5" @submit.prevent="submit">
          <label class="field">
            <span>{{ t('login.username') }}</span>
            <input v-model="form.username" class="input" type="text" required autocomplete="username" :placeholder="t('login.usernamePlaceholder')" />
          </label>
          <label class="field">
            <span>{{ t('login.password') }}</span>
            <div class="input-suffix">
              <input v-model="form.password" class="input" :type="showPassword ? 'text' : 'password'" required autocomplete="current-password" :placeholder="t('login.passwordPlaceholder')" />
              <button type="button" class="btn-ghost" :aria-label="showPassword ? t('login.hidePassword') : t('login.showPassword')" @click="showPassword = !showPassword">{{ showPassword ? t('login.hidePassword') : t('login.showPassword') }}</button>
            </div>
          </label>
          <p v-if="error" class="alert alert-danger">{{ error }}</p>
          <button type="submit" class="btn-primary min-h-[44px]" :disabled="submitting">{{ submitting ? t('login.submitting') : t('login.submit') }}</button>
        </form>
        <p class="subtle mt-4">{{ t('login.sessionNote') }}</p>
      </div>
      <div class="login-tools">
        <button type="button" class="btn-ghost" :aria-label="t('common.switchLanguage')" @click="toggleLocale">{{ currentLocaleLabel }}</button>
        <div class="segmented" role="group" :aria-label="t('nav.themeMode')">
          <button type="button" :class="{ selected: ui.theme === 'light' }" :aria-label="t('common.themeLight')" :title="t('common.themeLight')" @click="ui.setTheme('light')"><AppIcon name="sun" :size="14" /></button>
          <button type="button" :class="{ selected: ui.theme === 'system' }" :aria-label="t('common.themeSystem')" :title="t('common.themeSystem')" @click="ui.setTheme('system')"><AppIcon name="system" :size="14" /></button>
          <button type="button" :class="{ selected: ui.theme === 'dark' }" :aria-label="t('common.themeDark')" :title="t('common.themeDark')" @click="ui.setTheme('dark')"><AppIcon name="moon" :size="14" /></button>
        </div>
      </div>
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
