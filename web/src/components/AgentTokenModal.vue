<template>
  <div class="fixed inset-0 z-[80] flex items-end justify-center bg-black/60 sm:items-center sm:p-4" @click.self="close">
    <div role="dialog" aria-modal="true" class="card w-full max-w-md p-5">
      <h2 class="text-lg font-semibold">{{ t('agents.tokenTitle') }}</h2>
      <p class="mt-2 text-sm text-slate-600 dark:text-slate-300">
        {{ t('agents.tokenBodyBefore') }}
        <code class="font-mono">WAKEHUB_AGENT_TOKEN</code>
        {{ t('agents.tokenBodyMid') }}<strong>{{ t('agents.tokenBodyStrong') }}</strong>{{ t('agents.tokenBodyAfter') }}
      </p>
      <div class="mt-4 flex items-center gap-2">
        <code class="min-w-0 flex-1 break-all rounded-lg bg-slate-100 px-3 py-2 font-mono text-xs dark:bg-slate-800">
          {{ token }}
        </code>
        <button class="btn-secondary min-h-[44px] shrink-0" @click="copy">{{ t('common.copy') }}</button>
      </div>
      <div class="mt-5 flex justify-end">
        <button class="btn-primary min-h-[44px]" @click="close">{{ t('agents.tokenSaved') }}</button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { t } from '../locales'
import { useUiStore } from '../stores/ui'

const props = defineProps<{ token: string }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const ui = useUiStore()

async function copy() {
  try {
    await navigator.clipboard.writeText(props.token)
    ui.toast(t('agents.tokenCopied'), 'success')
  } catch {
    ui.toast(t('agents.copyFailed'), 'error')
  }
}

function close() {
  emit('close')
}
</script>
