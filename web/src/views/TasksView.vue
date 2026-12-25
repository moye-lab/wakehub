<template>
  <div class="page">
    <div class="page-head">
      <h1>{{ t('tasks.title') }}</h1>
      <div class="page-actions">
        <button type="button" class="btn-primary" @click="showForm = true">{{ t('tasks.newTask') }}</button>
      </div>
    </div>

    <ErrorState v-if="tasks.error && tasks.items.length > 0" :message="tasks.error" compact @retry="retry" />
    <div v-if="tasks.loading" class="empty">{{ t('common.loading') }}</div>
    <ErrorState v-else-if="tasks.error" :message="tasks.error" @retry="retry" />
    <EmptyState v-else-if="tasks.items.length === 0" :title="t('tasks.emptyTitle')" :hint="t('tasks.emptyHint')" />
    <section v-else class="panel">
      <ul class="rows">
        <li v-for="task in tasks.items" :key="task.id" class="task-row">
          <div class="task-info">
            <div class="task-title">
              <strong>{{ task.name }}</strong>
              <StatusBadge :tone="task.action === 'sleep' ? 'amber' : 'blue'" :label="actionLabel(task.action)" />
              <StatusBadge :tone="task.enabled ? 'green' : 'gray'" :label="task.enabled ? t('tasks.enabled') : t('tasks.paused')" />
              <StatusBadge v-if="task.run_once" tone="gray" :label="t('tasks.runOnceBadge')" />
              <StatusBadge
                v-if="task.last_run_status"
                :tone="task.last_run_status === 'success' ? 'green' : task.last_run_status === 'skipped' ? 'gray' : task.last_run_status === 'partial' ? 'amber' : 'red'"
                :label="t('tasks.lastRun', { status: runStatusLabel(task.last_run_status) })"
              />
            </div>
            <div>{{ describeCron(task.cron_expr) }}　<span class="subtle mono">{{ task.cron_expr }}</span>　<span class="subtle">{{ task.timezone }}</span></div>
            <div class="subtle">{{ t('tasks.targetLabel', { name: task.target_name ?? t('tasks.targetDeleted'), type: task.target_type === 'device' ? t('tasks.targetTypeDevice') : t('tasks.targetTypeGroup') }) }}　{{ t('tasks.retryCount', { count: task.retry_count }) }}</div>
            <div class="subtle">{{ t('tasks.lastRunAt', { time: formatTime(task.last_run_at) }) }}　{{ t('tasks.nextRunAt', { time: formatTime(task.next_run_at) }) }}</div>
          </div>
          <div class="btn-row">
            <button v-if="task.enabled" type="button" class="btn-secondary" :disabled="tasks.busyIds.has(task.id)" @click="pause(task)">{{ t('tasks.pause') }}</button>
            <button v-else type="button" class="btn-primary" :disabled="tasks.busyIds.has(task.id)" @click="resume(task)">{{ t('tasks.resume') }}</button>
            <button type="button" class="btn-secondary" @click="openRuns(task)">{{ t('tasks.runs') }}</button>
            <button type="button" class="btn-secondary" @click="edit(task)">{{ t('common.edit') }}</button>
            <button type="button" class="btn-danger-subtle" @click="remove(task)">{{ t('common.delete') }}</button>
          </div>
        </li>
      </ul>
    </section>

    <Pagination :total="tasks.total" :page="tasks.page" :page-size="tasks.pageSize" @change="changePage" @size-change="changeSize" />

    <TaskForm v-if="showForm" :editing="editingTask" @close="closeForm" @saved="onSaved" />

    <div v-if="tasks.runsTask" class="drawer-backdrop" @click.self="tasks.closeRuns()">
      <div role="dialog" aria-modal="true" class="drawer">
        <div class="modal-head">
          <h2>{{ t('tasks.runsTitle', { name: tasks.runsTask.name }) }}</h2>
          <button type="button" class="icon-btn" :aria-label="t('common.close')" @click="tasks.closeRuns()">✕</button>
        </div>
        <div v-if="tasks.runsLoading" class="empty">{{ t('common.loading') }}</div>
        <ErrorState v-else-if="tasks.runsError" :message="tasks.runsError" @retry="reloadRuns" />
        <div v-else-if="!tasks.runs?.items.length" class="empty">{{ t('tasks.noRuns') }}</div>
        <ul v-else class="rows">
          <li v-for="r in tasks.runs.items" :key="r.id" class="modal-body">
            <div class="split">
              <StatusBadge :tone="r.status === 'success' ? 'green' : r.status === 'skipped' ? 'gray' : r.status === 'partial' ? 'amber' : 'red'" :label="runStatusLabel(r.status)" />
              <span class="subtle">{{ formatTime(r.started_at) }}　{{ formatDurationMs(r.duration_ms) }}</span>
            </div>
            <p>{{ r.output }}</p>
            <ul v-if="r.devices?.length" class="stack-sm">
              <li v-for="d in r.devices" :key="d.device_id" class="split">
                <span>{{ d.name }}</span>
                <span :class="d.status === 'success' ? 'text-ok' : d.status === 'failed' ? 'text-danger' : 'muted'">{{ d.status === 'success' ? t('tasks.runSuccess') : d.status === 'failed' ? t('tasks.deviceFailed', { reason: d.reason }) : t('tasks.deviceSkipped', { reason: d.reason }) }}</span>
              </li>
            </ul>
          </li>
        </ul>
        <div v-if="tasks.runs" class="panel-foot">
          <Pagination :total="tasks.runs.total" :page="tasks.runs.page" :page-size="tasks.runs.page_size" @change="(p) => tasks.runsTask && tasks.loadRuns(tasks.runsTask, p)" @size-change="() => {}" />
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ApiError, type Schedule } from '../api/types'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import Pagination from '../components/Pagination.vue'
import StatusBadge from '../components/StatusBadge.vue'
import TaskForm from '../components/TaskForm.vue'
import { t } from '../locales'
import { useDevicesStore } from '../stores/devices'
import { useTasksStore } from '../stores/tasks'
import { useUiStore } from '../stores/ui'
import { describeCron } from '../utils/cron'
import { formatDurationMs, formatTime } from '../utils/format'
import { actionLabel } from '../utils/schedule'

const tasks = useTasksStore()
const devices = useDevicesStore()
const ui = useUiStore()

const showForm = ref(false)
const editingTask = ref<Schedule | null>(null)

function runStatusLabel(s: string): string {
  switch (s) {
    case 'success': return t('tasks.runSuccess')
    case 'partial': return t('tasks.runPartial')
    case 'failed': return t('tasks.runFailed')
    case 'skipped': return t('tasks.runSkipped')
    default: return s
  }
}

function changePage(p: number) {
  tasks.page = p
  void tasks.load()
}

function changeSize(size: number) {
  tasks.pageSize = size
  tasks.page = 1
  void tasks.load()
}

function edit(task: Schedule) {
  editingTask.value = task
  showForm.value = true
}

// v0.3.3 问题 1：取消也要清空编辑目标，否则“编辑 A → 取消 → 新建”时
// 表单仍以 A 为编辑对象，保存会覆盖 A。
function closeForm() {
  showForm.value = false
  editingTask.value = null
}

function onSaved() {
  editingTask.value = null
}

async function pause(task: Schedule) {
  try {
    await tasks.pause(task.id)
    ui.toast(t('tasks.pausedToast', { name: task.name }), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('tasks.pauseFailed'), 'error')
  }
}

async function resume(task: Schedule) {
  try {
    await tasks.resume(task.id)
    ui.toast(t('tasks.resumedToast', { name: task.name }), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('tasks.resumeFailed'), 'error')
  }
}

async function remove(task: Schedule) {
  const ok = await ui.confirm({
    title: t('tasks.deleteTitle'),
    message: t('tasks.deleteMessage', { name: task.name }),
    confirmLabel: t('tasks.deleteConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await tasks.remove(task.id)
    ui.toast(t('tasks.deletedToast'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('tasks.deleteFailed'), 'error')
  }
}

function openRuns(task: Schedule) {
  void tasks.loadRuns(task)
}

// 加载失败后重试（保留当前页码）。
function retry() {
  void tasks.load()
}

function reloadRuns() {
  if (tasks.runsTask) void tasks.loadRuns(tasks.runsTask, tasks.runs?.page ?? 1)
}

onMounted(() => {
  void Promise.all([tasks.load(), devices.load(), devices.loadGroups(), devices.loadForSelector()])
})
</script>
