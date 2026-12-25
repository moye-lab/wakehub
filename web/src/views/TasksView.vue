<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h1 class="text-xl font-bold">{{ t('tasks.title') }}</h1>
      <button class="btn-primary min-h-[44px]" @click="showForm = true">{{ t('tasks.newTask') }}</button>
    </div>

    <ErrorState v-if="tasks.error && tasks.items.length > 0" :message="tasks.error" compact @retry="retry" />
    <div v-if="tasks.loading" class="py-8 text-center text-sm text-zinc-500">{{ t('common.loading') }}</div>
    <ErrorState v-else-if="tasks.error" :message="tasks.error" @retry="retry" />
    <EmptyState
      v-else-if="tasks.items.length === 0"
      :title="t('tasks.emptyTitle')"
      :hint="t('tasks.emptyHint')"
      icon="⏰"
    />
    <div v-else class="space-y-3">
      <div v-for="task in tasks.items" :key="task.id" class="card p-4">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0">
            <div class="flex flex-wrap items-center gap-2">
              <span class="font-semibold">{{ task.name }}</span>
              <StatusBadge :tone="task.action === 'sleep' ? 'amber' : 'blue'" :label="actionLabel(task.action)" />
              <StatusBadge :tone="task.enabled ? 'green' : 'gray'" :label="task.enabled ? t('tasks.enabled') : t('tasks.paused')" />
              <StatusBadge v-if="task.run_once" tone="blue" :label="t('tasks.runOnceBadge')" />
              <StatusBadge
                v-if="task.last_run_status"
                :tone="task.last_run_status === 'success' ? 'green' : task.last_run_status === 'skipped' ? 'gray' : task.last_run_status === 'partial' ? 'amber' : 'red'"
                :label="t('tasks.lastRun', { status: runStatusLabel(task.last_run_status) })"
              />
            </div>
            <div class="mt-1 text-xs text-zinc-500 dark:text-zinc-400">
              {{ describeCron(task.cron_expr) }}（{{ task.cron_expr }}）· {{ task.timezone }} ·
              {{ t('tasks.targetLabel', { name: task.target_name ?? t('tasks.targetDeleted'), type: task.target_type === 'device' ? t('tasks.targetTypeDevice') : t('tasks.targetTypeGroup') }) }} ·
              {{ t('tasks.retryCount', { count: task.retry_count }) }}
            </div>
            <div class="mt-1 text-xs text-zinc-500 dark:text-zinc-400">
              {{ t('tasks.lastRunAt', { time: formatTime(task.last_run_at) }) }} · {{ t('tasks.nextRunAt', { time: formatTime(task.next_run_at) }) }}
            </div>
          </div>
          <div class="grid w-full grid-cols-2 gap-2 sm:flex sm:w-auto sm:flex-wrap sm:gap-1.5">
            <button v-if="task.enabled" class="btn-secondary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="tasks.busyIds.has(task.id)" @click="pause(task)">{{ t('tasks.pause') }}</button>
            <button v-else class="btn-primary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" :disabled="tasks.busyIds.has(task.id)" @click="resume(task)">{{ t('tasks.resume') }}</button>
            <button class="btn-secondary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" @click="openRuns(task)">{{ t('tasks.runs') }}</button>
            <button class="btn-secondary min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" @click="edit(task)">{{ t('common.edit') }}</button>
            <button class="btn-danger-subtle min-h-[36px] px-3 text-xs sm:min-h-[38px] sm:text-sm" @click="remove(task)">{{ t('common.delete') }}</button>
          </div>
        </div>
      </div>
    </div>

    <Pagination
      :total="tasks.total"
      :page="tasks.page"
      :page-size="tasks.pageSize"
      @change="changePage"
      @size-change="changeSize"
    />

    <TaskForm v-if="showForm" :editing="editingTask" @close="closeForm" @saved="onSaved" />

    <!-- 运行记录抽屉 -->
    <div v-if="tasks.runsTask" class="fixed inset-0 z-[80] flex justify-end bg-black/60" @click.self="tasks.closeRuns()">
      <div role="dialog" aria-modal="true" class="h-full w-full max-w-xl overflow-y-auto bg-white p-5 dark:bg-[#11131a]">
        <div class="flex items-center justify-between">
          <h2 class="text-lg font-semibold">{{ t('tasks.runsTitle', { name: tasks.runsTask.name }) }}</h2>
          <button class="btn-ghost min-h-[44px] min-w-[44px]" @click="tasks.closeRuns()" :aria-label="t('common.close')">✕</button>
        </div>
        <div v-if="tasks.runsLoading" class="py-8 text-center text-sm text-zinc-500">{{ t('common.loading') }}</div>
        <ErrorState v-else-if="tasks.runsError" :message="tasks.runsError" @retry="reloadRuns" />
        <div v-else-if="!tasks.runs?.items.length" class="py-8 text-center text-sm text-zinc-500">{{ t('tasks.noRuns') }}</div>
        <ul v-else class="mt-4 space-y-3">
          <li v-for="r in tasks.runs.items" :key="r.id" class="rounded-lg bg-zinc-50 p-3 dark:bg-[#151822]">
            <div class="flex flex-wrap items-center justify-between gap-2 text-sm">
              <StatusBadge
                :tone="r.status === 'success' ? 'green' : r.status === 'skipped' ? 'gray' : r.status === 'partial' ? 'amber' : 'red'"
                :label="runStatusLabel(r.status)"
              />
              <span class="text-xs text-zinc-500 dark:text-zinc-400">
                {{ formatTime(r.started_at) }} · {{ formatDurationMs(r.duration_ms) }}
              </span>
            </div>
            <p class="mt-2 text-sm">{{ r.output }}</p>
            <ul v-if="r.devices?.length" class="mt-2 space-y-1 text-xs">
              <li v-for="d in r.devices" :key="d.device_id" class="flex justify-between gap-2">
                <span>{{ d.name }}</span>
                <span :class="d.status === 'success' ? 'text-emerald-600 dark:text-emerald-400' : d.status === 'failed' ? 'text-rose-600 dark:text-rose-400' : 'text-zinc-500'">
                  {{ d.status === 'success' ? t('tasks.runSuccess') : d.status === 'failed' ? t('tasks.deviceFailed', { reason: d.reason }) : t('tasks.deviceSkipped', { reason: d.reason }) }}
                </span>
              </li>
            </ul>
          </li>
        </ul>
        <div v-if="tasks.runs" class="mt-4">
          <Pagination
            :total="tasks.runs.total"
            :page="tasks.runs.page"
            :page-size="tasks.runs.page_size"
            @change="(p) => tasks.runsTask && tasks.loadRuns(tasks.runsTask, p)"
            @size-change="() => {}"
          />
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
