<template>
  <div class="space-y-4 sm:space-y-6">
    <div class="flex items-center justify-between gap-2">
      <h1 class="text-xl font-bold">{{ t('logs.title') }}</h1>
      <div class="flex items-center gap-2">
        <button
          type="button"
          class="btn-secondary min-h-[38px] gap-1.5 px-3 text-xs md:hidden"
          :aria-expanded="filtersOpen"
          @click="filtersOpen = !filtersOpen"
        >
          <span>{{ t('logs.filterToggle') }}</span>
          <span
            v-if="activeFilterCount > 0"
            class="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-indigo-500 px-1 text-[10px] font-semibold text-white"
          >{{ activeFilterCount }}</span>
        </button>
        <button class="btn-secondary min-h-[38px] px-3 text-xs sm:min-h-[40px] sm:text-sm" :disabled="logs.loading" @click="load">{{ t('common.refresh') }}</button>
      </div>
    </div>

    <!-- 筛选（手机端默认折叠，桌面端常显） -->
    <div
      class="card grid grid-cols-2 gap-3 p-3.5 md:grid md:grid-cols-3 lg:grid-cols-6 sm:p-4"
      :class="filtersOpen ? 'grid' : 'hidden md:grid'"
    >
      <label class="field col-span-2 sm:col-span-1">
        <span>{{ t('logs.filterAction') }}</span>
        <select v-model="logs.filters.action" class="input" @change="applyFilters">
          <option value="">{{ t('common.all') }}</option>
          <option v-for="a in KNOWN_ACTIONS" :key="a" :value="a">{{ formatAuditAction(a) }} ({{ a }})</option>
        </select>
      </label>
      <label class="field">
        <span>{{ t('logs.filterResult') }}</span>
        <select v-model="logs.filters.result" class="input" @change="applyFilters">
          <option value="">{{ t('common.all') }}</option>
          <option value="success">{{ t('logs.success') }}</option>
          <option value="failed">{{ t('logs.failed') }}</option>
        </select>
      </label>
      <label class="field">
        <span>{{ t('logs.filterTargetType') }}</span>
        <select v-model="logs.filters.target_type" class="input" @change="applyFilters">
          <option value="">{{ t('common.all') }}</option>
          <option value="device">{{ t('logs.targetDevice') }}</option>
          <option value="group">{{ t('logs.targetGroup') }}</option>
          <option value="network">{{ t('logs.targetNetwork') }}</option>
          <option value="agent">{{ t('logs.targetAgent') }}</option>
          <option value="schedule">{{ t('logs.targetSchedule') }}</option>
          <option value="subnet">{{ t('logs.targetSubnet') }}</option>
          <option value="user">{{ t('logs.targetUser') }}</option>
        </select>
      </label>
      <label class="field col-span-2 sm:col-span-1">
        <span>{{ t('logs.filterActor') }}</span>
        <input v-model="logs.filters.actor" class="input" :placeholder="t('logs.filterActorPlaceholder')" @keyup.enter="applyFilters" />
      </label>
      <label class="field col-span-2 sm:col-span-1">
        <span>{{ t('logs.filterFrom') }}</span>
        <input v-model="fromInput" class="input" type="datetime-local" />
      </label>
      <label class="field col-span-2 sm:col-span-1">
        <span>{{ t('logs.filterTo') }}</span>
        <input v-model="toInput" class="input" type="datetime-local" />
      </label>
      <div class="col-span-2 flex items-center justify-end gap-2 pt-1 md:col-span-3 lg:col-span-6">
        <button class="btn-secondary min-h-[38px] flex-1 px-4 text-xs sm:flex-none sm:text-sm" @click="reset">{{ t('logs.resetFilters') }}</button>
        <button class="btn-primary min-h-[38px] flex-1 px-4 text-xs sm:flex-none sm:text-sm" @click="applyFilters">{{ t('logs.applyFilter') }}</button>
      </div>
    </div>

    <ErrorState v-if="logs.error && logs.items.length > 0" :message="logs.error" compact @retry="load" />
    <div class="card overflow-hidden">
      <div v-if="logs.loading" class="space-y-2 p-4" aria-busy="true">
        <span class="sr-only">{{ t('common.loading') }}</span>
        <div v-for="i in 4" :key="i" class="skeleton h-12"></div>
      </div>
      <ErrorState v-else-if="logs.error" :message="logs.error" @retry="load" />
      <EmptyState
        v-else-if="logs.items.length === 0"
        :title="t('logs.emptyTitle')"
        :hint="t('logs.emptyHint')"
        icon="📋"
      />
      <ul v-else class="divide-y divide-zinc-100 dark:divide-[#1e222e]">
        <li v-for="l in logs.items" :key="l.id" class="px-4 py-3">
          <button class="flex w-full flex-wrap items-start justify-between gap-2 text-left" @click="toggleExpand(l.id)">
            <span class="min-w-0">
              <span
                class="mr-2 rounded bg-zinc-100 px-2 py-0.5 text-xs font-medium text-indigo-600 dark:bg-[#151822] dark:text-indigo-300"
                :title="l.action"
              >
                {{ formatAuditAction(l.action) }}
              </span>
              <StatusBadge :tone="l.result === 'success' ? 'green' : 'red'" :label="l.result === 'success' ? t('logs.success') : t('logs.failed')" />
              <span class="ml-2 inline-block max-w-28 shrink-0 truncate align-middle text-xs text-zinc-500 dark:text-zinc-400" :title="t('logs.actorTitle', { actor: l.actor })">{{ l.actor }}</span>
              <span class="ml-2 break-words text-sm">{{ l.detail }}</span>
            </span>
            <span class="shrink-0 text-xs text-zinc-500 dark:text-zinc-400" :title="formatTime(l.created_at)">{{ formatTime(l.created_at) }}</span>
          </button>
          <div v-if="expanded.has(l.id)" class="mt-2 grid grid-cols-2 gap-x-4 gap-y-1 text-xs text-zinc-500 dark:text-zinc-400 sm:grid-cols-4">
            <span>{{ t('logs.detailActor', { value: l.actor }) }}</span>
            <span>{{ t('logs.detailIp', { value: l.ip_address }) }}</span>
            <span>{{ t('logs.detailTarget', { type: l.target_type, id: l.target_id || '—' }) }}</span>
            <span>{{ t('logs.detailId', { value: l.id }) }}</span>
          </div>
        </li>
      </ul>
      <div class="border-t border-zinc-200 px-3 py-2 dark:border-[#222633] md:px-4 md:py-2.5">
        <Pagination
          :total="logs.total"
          :page="logs.page"
          :page-size="logs.pageSize"
          @change="changePage"
          @size-change="changeSize"
        />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import Pagination from '../components/Pagination.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { KNOWN_ACTIONS, useLogsStore } from '../stores/logs'
import { t } from '../locales'
import { formatAuditAction } from '../utils/auditActions'
import { formatTime, localInputToRFC3339 } from '../utils/format'

const logs = useLogsStore()
const fromInput = ref('')
const toInput = ref('')
const filtersOpen = ref(false)
const expanded = ref<Set<string>>(new Set())

const activeFilterCount = computed(() => {
  const f = logs.filters
  let n = 0
  if (f.action) n++
  if (f.result) n++
  if (f.actor) n++
  if (f.target_type) n++
  if (fromInput.value) n++
  if (toInput.value) n++
  return n
})

function toggleExpand(id: string) {
  if (expanded.value.has(id)) expanded.value.delete(id)
  else expanded.value.add(id)
}

function load() {
  void logs.load()
}

function applyFilters() {
  logs.filters.from = fromInput.value ? localInputToRFC3339(fromInput.value) : ''
  logs.filters.to = toInput.value ? localInputToRFC3339(toInput.value) : ''
  logs.page = 1
  load()
}

function reset() {
  fromInput.value = ''
  toInput.value = ''
  logs.resetFilters()
  load()
}

function changePage(p: number) {
  logs.page = p
  load()
}

function changeSize(size: number) {
  logs.pageSize = size
  logs.page = 1
  load()
}

onMounted(() => {
  load()
})
</script>
