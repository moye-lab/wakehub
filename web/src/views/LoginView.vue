<template>
  <div class="flex min-h-screen items-center justify-center p-4">
    <div class="card w-full max-w-md p-6 shadow-xl">
      <h1 class="text-2xl font-bold">WakeHub</h1>
      <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">{{ t('login.subtitle') }}</p>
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
          <input
            v-model="form.password"
            class="input"
            type="password"
            required
            autocomplete="current-password"
            :placeholder="t('login.passwordPlaceholder')"
          />
        </label>
        <p v-if="error" class="rounded-lg bg-rose-50 px-3 py-2 text-sm text-rose-700 dark:bg-rose-950 dark:text-rose-300">
          {{ error }}
        </p>
        <button type="submit" class="btn-primary min-h-[48px] w-full" :disabled="submitting">
          {{ submitting ? t('login.submitting') : t('login.submit') }}
        </button>
      </form>
      <p class="mt-4 text-center text-xs text-slate-400 dark:text-slate-500">
        {{ t('login.sessionNote') }}
      </p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError } from '../api/types'
import { t } from '../locales'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const router = useRouter()

const form = reactive({ username: '', password: '' })
const error = ref('')
const submitting = ref(false)

async function submit() {
  if (submitting.value) return
  error.value = ''
  submitting.value = true
  try {
    await auth.login(form.username.trim(), form.password)
    await router.push({ name: 'dashboard' })
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : t('login.failed')
  } finally {
    submitting.value = false
  }
}
</script>
