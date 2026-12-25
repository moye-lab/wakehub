<template>
  <div class="modal-backdrop" @click.self="close">
    <div role="dialog" aria-modal="true" class="modal">
      <div class="modal-body">
        <h2 class="text-base font-semibold">{{ t('agents.tokenTitle') }}</h2>
        <p class="muted">
          {{ t('agents.tokenBodyBefore') }}
          <code class="mono">WAKEHUB_AGENT_TOKEN</code>
          {{ t('agents.tokenBodyMid') }}<strong>{{ t('agents.tokenBodyStrong') }}</strong>{{ t('agents.tokenBodyAfter') }}
        </p>
        <div class="flex items-center gap-2">
          <code class="alert mono min-w-0 flex-1 break-all bg-[var(--wh-surface-soft)]">{{ token }}</code>
          <button type="button" class="btn-secondary shrink-0" @click="copy">{{ t('common.copy') }}</button>
        </div>
        <div class="modal-actions">
          <button type="button" class="btn-primary" @click="close">{{ t('agents.tokenSaved') }}</button>
        </div>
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
