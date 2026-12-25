<template>
  <div v-if="ui.confirmState" class="modal-backdrop is-top" @click.self="ui.resolveConfirm(false)">
    <div role="alertdialog" aria-modal="true" :aria-label="ui.confirmState.title" class="modal">
      <div class="modal-body">
        <h2 class="text-base font-semibold">{{ ui.confirmState.title }}</h2>
        <p class="muted">{{ ui.confirmState.message }}</p>
        <div class="modal-actions">
          <button type="button" class="btn-secondary" @click="ui.resolveConfirm(false)">{{ t('common.cancel') }}</button>
          <button type="button" :class="ui.confirmState.danger ? 'btn-danger' : 'btn-primary'" @click="ui.resolveConfirm(true)">{{ ui.confirmState.confirmLabel ?? t('common.confirm') }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'
import { t } from '../locales'
import { useUiStore } from '../stores/ui'

const ui = useUiStore()

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && ui.confirmState) {
    ui.resolveConfirm(false)
  }
}

onMounted(() => window.addEventListener('keydown', onKeydown))
onUnmounted(() => window.removeEventListener('keydown', onKeydown))
</script>
