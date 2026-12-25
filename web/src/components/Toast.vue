<template>
  <div class="toast-stack">
    <div v-for="t in ui.toasts" :key="t.id" role="status" class="toast">
      <span class="health-dot" :class="t.kind === 'success' ? 'is-online' : t.kind === 'error' ? 'is-error' : 'is-info'" aria-hidden="true"></span>
      <span>{{ t.message }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useUiStore } from '../stores/ui'

const ui = useUiStore()
</script>
