<template>
  <div v-if="total > 0" class="flex items-center justify-between gap-2 text-xs">
    <span class="whitespace-nowrap text-zinc-500 dark:text-zinc-400">
      <template v-if="totalPages <= 1">
        {{ t('devices.paginationTotalOnly', { total }) }}
      </template>
      <template v-else>
        <span class="sm:hidden">{{ t('devices.paginationTotalOnly', { total }) }}</span>
        <span class="hidden sm:inline">{{ t('devices.paginationSummary', { total, page, totalPages }) }}</span>
      </template>
    </span>
    <div class="flex shrink-0 items-center gap-1">
      <template v-if="totalPages > 1">
        <button
          type="button"
          class="btn-ghost hidden h-8 w-8 min-h-0 min-w-0 p-0 sm:inline-flex"
          :disabled="page <= 1"
          aria-label="First page"
          @click="$emit('change', 1)"
        >«</button>
        <button
          type="button"
          class="btn-ghost h-8 w-8 min-h-0 min-w-0 p-0"
          :disabled="page <= 1"
          aria-label="Previous page"
          @click="$emit('change', page - 1)"
        >‹</button>
        <span class="whitespace-nowrap px-1.5 font-medium tabular-nums text-zinc-600 dark:text-zinc-300">{{ page }} / {{ totalPages }}</span>
        <button
          type="button"
          class="btn-ghost h-8 w-8 min-h-0 min-w-0 p-0"
          :disabled="page >= totalPages"
          aria-label="Next page"
          @click="$emit('change', page + 1)"
        >›</button>
        <button
          type="button"
          class="btn-ghost hidden h-8 w-8 min-h-0 min-w-0 p-0 sm:inline-flex"
          :disabled="page >= totalPages"
          aria-label="Last page"
          @click="$emit('change', totalPages)"
        >»</button>
      </template>
      <select
        :value="pageSize"
        class="input h-8 min-h-0 w-auto px-2 py-0 text-xs"
        :class="{ 'ml-1': totalPages > 1 }"
        :aria-label="t('devices.perPageLabel')"
        @change="$emit('size-change', Number(($event.target as HTMLSelectElement).value))"
      >
        <option v-for="n in [20, 50, 100, 200]" :key="n" :value="n">{{ t('devices.perPage', { n }) }}</option>
      </select>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { t } from '../locales'

const props = defineProps<{ total: number; page: number; pageSize: number }>()
defineEmits<{ (e: 'change', page: number): void; (e: 'size-change', size: number): void }>()

const totalPages = computed(() => Math.max(1, Math.ceil(props.total / props.pageSize)))
</script>
