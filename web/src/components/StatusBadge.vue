<template>
  <span class="badge" :class="`tone-${tone}`">
    <i v-if="dot" aria-hidden="true"></i>
    {{ label }}
  </span>
</template>

<script setup lang="ts">
withDefaults(
  defineProps<{ tone: 'green' | 'red' | 'amber' | 'blue' | 'gray'; label: string; dot?: boolean }>(),
  { dot: true },
)
</script>
