<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h1 class="text-xl font-bold">{{ t('logs.title') }}</h1>
      <button class="btn-secondary min-h-[44px]" :disabled="logs.loading" @click="load">{{ t('common.refresh') }}</button>
    </div>

    <!-- 筛选 -->
    <div class="card flex flex-wrap items-end gap-3 p-4">
      <label class="field min-w-44 flex-1">
        <span>{{ t('logs.filterAction') }}</span>
        <input v-model="logs.filters.action" class="input font-mono" list="log-actions" :placeholder="t('logs.filterActionPlaceholder')" />
        <datalist id="log-actions">
          <option v-for="a in KNOWN_ACTIONS" :key="a" :value="a" />
        </datalist>
      </label>
      <label class="field">
        <span>{{ t('logs.filterResult') }}</span>
        <select v-model="logs.filters.result" class="input">
          <option value="">{{ t('common.all') }}</option>
          <option value="success">{{ t('logs.success') }}</option>
          <option value="failed">{{ t('logs.failed') }}</option>
        </select>
      </label>
      <label class="field">
        <span>{{ t('logs.filterActor') }}</span>
        <input v-model="logs.filters.actor" class="input" :placeholder="t('logs.filterActorPlaceholder')" />
      </label>
      <label class="field">
        <span>{{ t('logs.filterTargetType') }}</span>
        <select v-model="logs.filters.target_type" class="input">
          <option value="">{{ t('common.all') }}</option>
          <option value="device">{{ t('logs.targetDevice') }}</option>
          <option value="group">{{ t('logs.targetGroup') }}</option>
          <option value="agent">{{ t('logs.targetAgent') }}</option>
          <option value="schedule">{{ t('logs.targetSchedule') }}</option>
          <option value="subnet">{{ t('logs.targetSubnet') }}</option>
          <option value="user">{{ t('logs.targetUser') }}</option>
        </select>
      </label>
      <label class="field">
        <span>{{ t('logs.filterFrom') }}</span>
        <input v-model="fromInput" class="input" type="datetime-local" />
      </label>
      <label class="field">
        <span>{{ t('logs.filterTo') }}</span>
        <input v-model="toInput" class="input" type="datetime-local" />
      </label>
      <button class="btn-primary min-h-[44px]" @click="applyFilters">{{ t('logs.applyFilter') }}</button>
      <button class="btn-secondary min-h-[44px]" @click="reset">{{ t('logs.resetFilters') }}</button>
    </div>

    <ErrorState v-if="logs.error && logs.items.length > 0" :message="logs.error" compact @retry="load" />
    <div class="card overflow-hidden">
      <div v-if="logs.loading" class="p-8 text-center text-sm text-slate-500">{{ t('common.loading') }}</div>
      <ErrorState v-else-if="logs.error" :message="logs.error" @retry="load" />
      <EmptyState
        v-else-if="logs.items.length === 0"
        :title="t('logs.emptyTitle')"
        :hint="t('logs.emptyHint')"
        icon="📋"
      />
      <ul v-else class="divide-y divide-slate-100 dark:divide-slate-800">
        <li v-for="l in logs.items" :key="l.id" class="px-4 py-3">
          <button class="flex w-full flex-wrap items-start justify-between gap-2 text-left" @click="toggleExpand(l.id)">
            <span class="min-w-0">
              <span class="mr-2 rounded bg-slate-100 px-2 py-0.5 font-mono text-xs text-blue-700 dark:bg-slate-800 dark:text-blue-300">{{ l.action }}</span>
              <StatusBadge :tone="l.result === 'success' ? 'green' : 'red'" :label="l.result === 'success' ? t('logs.success') : t('logs.failed')" />
              <span class="ml-2 inline-block max-w-28 shrink-0 truncate align-middle text-xs text-slate-500 dark:text-slate-400" :title="t('logs.actorTitle', { actor: l.actor })">{{ l.actor }}</span>
              <span class="ml-2 break-words text-sm">{{ l.detail }}</span>
            </span>
            <span class="shrink-0 text-xs text-slate-500 dark:text-slate-400">{{ formatTime(l.created_at) }}</span>
          </button>
          <div v-if="expanded.has(l.id)" class="mt-2 grid grid-cols-2 gap-x-4 gap-y-1 text-xs text-slate-500 dark:text-slate-400 sm:grid-cols-4">
            <span>{{ t('logs.detailActor', { value: l.actor }) }}</span>
            <span>{{ t('logs.detailIp', { value: l.ip_address }) }}</span>
            <span>{{ t('logs.detailTarget', { type: l.target_type, id: l.target_id || '—' }) }}</span>
            <span>{{ t('logs.detailId', { value: l.id }) }}</span>
          </div>
        </li>
      </ul>
      <div class="border-t border-slate-200 p-4 dark:border-slate-800">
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
import { onMounted, ref } from 'vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import Pagination from '../components/Pagination.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { KNOWN_ACTIONS, useLogsStore } from '../stores/logs'
import { t } from '../locales'
import { formatTime, localInputToRFC3339 } from '../utils/format'

const logs = useLogsStore()
const fromInput = ref('')
const toInput = ref('')
const expanded = ref<Set<string>>(new Set())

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
