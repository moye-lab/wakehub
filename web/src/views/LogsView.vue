<template>
  <div class="page">
    <div class="page-head">
      <h1>{{ t('logs.title') }}</h1>
      <div class="page-actions">
        <button type="button" class="btn-secondary" :aria-expanded="filtersOpen" @click="filtersOpen = !filtersOpen">
          <AppIcon name="filter" :size="15" />
          <span>{{ t('logs.filterToggle') }}</span>
          <span v-if="activeFilterCount > 0" class="badge tone-blue">{{ activeFilterCount }}</span>
        </button>
        <button type="button" class="btn-secondary" :disabled="logs.loading" @click="load">{{ t('common.refresh') }}</button>
      </div>
    </div>

    <div v-if="filtersOpen" class="panel panel-body">
      <div class="filter-grid log-filters">
      <label class="field">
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
      <label class="field">
        <span>{{ t('logs.filterActor') }}</span>
        <input v-model="logs.filters.actor" class="input" :placeholder="t('logs.filterActorPlaceholder')" @keyup.enter="applyFilters" />
      </label>
      <label class="field">
        <span>{{ t('logs.filterFrom') }}</span>
        <input v-model="fromInput" class="input" type="datetime-local" />
      </label>
      <label class="field">
        <span>{{ t('logs.filterTo') }}</span>
        <input v-model="toInput" class="input" type="datetime-local" />
      </label>
      </div>
      <div class="modal-actions mt-3">
        <button type="button" class="btn-secondary" @click="reset">{{ t('logs.resetFilters') }}</button>
        <button type="button" class="btn-primary" @click="applyFilters">{{ t('logs.applyFilter') }}</button>
      </div>
    </div>

    <ErrorState v-if="logs.error && logs.items.length > 0" :message="logs.error" compact @retry="load" />
    <section class="panel">
      <div v-if="logs.loading" class="panel-body stack" aria-busy="true">
        <span class="sr-only">{{ t('common.loading') }}</span>
        <div v-for="i in 4" :key="i" class="skeleton h-12"></div>
      </div>
      <ErrorState v-else-if="logs.error" :message="logs.error" @retry="load" />
      <EmptyState v-else-if="logs.items.length === 0" :title="t('logs.emptyTitle')" :hint="t('logs.emptyHint')" />
      <ul v-else class="rows">
        <li v-for="l in logs.items" :key="l.id">
          <button type="button" class="log-row" :aria-expanded="expanded.has(l.id)" @click="toggleExpand(l.id)">
            <span class="log-time">{{ formatTime(l.created_at) }}</span>
            <span class="log-result"><StatusBadge :tone="l.result === 'success' ? 'green' : 'red'" :label="l.result === 'success' ? t('logs.success') : t('logs.failed')" /></span>
            <span class="log-text"><b :title="l.action">{{ formatAuditAction(l.action) }}</b>{{ l.detail }}</span>
            <span class="log-actor" :title="t('logs.actorTitle', { actor: l.actor })">{{ l.actor }}</span>
          </button>
          <div v-if="expanded.has(l.id)" class="log-detail">
            <span>{{ t('logs.detailActor', { value: l.actor }) }}</span>
            <span>{{ t('logs.detailIp', { value: l.ip_address }) }}</span>
            <span>{{ t('logs.detailTarget', { type: l.target_type, id: l.target_id || '—' }) }}</span>
            <span>{{ t('logs.detailId', { value: l.id }) }}</span>
          </div>
        </li>
      </ul>
      <div v-if="logs.total > 0" class="panel-foot">
        <Pagination :total="logs.total" :page="logs.page" :page-size="logs.pageSize" @change="changePage" @size-change="changeSize" />
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppIcon from '../components/AppIcon.vue'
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
