<template>
  <div class="flex flex-col items-center justify-center px-4 py-12 text-center">
    <p class="font-semibold">{{ title }}</p>
    <p v-if="hint" class="subtle mt-1 max-w-sm">{{ hint }}</p>
    <slot />
  </div>
</template>

<script setup lang="ts">
withDefaults(defineProps<{ title: string; hint?: string; icon?: string }>(), { icon: '📭' })
</script>
