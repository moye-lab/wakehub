<template>
  <div class="fixed inset-0 z-[80] flex items-end justify-center bg-black/60 sm:items-center sm:p-4" @click.self="close">
    <div role="dialog" aria-modal="true" class="card max-h-[92vh] w-full max-w-xl overflow-y-auto p-5">
      <div class="flex items-center justify-between">
        <h2 class="text-lg font-semibold">{{ editing ? t('tasks.formEditTitle') : t('tasks.formCreateTitle') }}</h2>
        <button class="btn-ghost min-h-[44px] min-w-[44px]" @click="close" :aria-label="t('common.close')">✕</button>
      </div>

      <form class="mt-4 space-y-4" @submit.prevent="submit">
        <label class="field">
          <span>{{ t('tasks.nameLabel') }}</span>
          <input v-model="form.name" class="input" required maxlength="64" :placeholder="t('tasks.namePlaceholder')" />
          <span v-if="errors.name" class="field-error">{{ errors.name }}</span>
        </label>

        <fieldset>
          <legend class="mb-2 text-sm font-semibold">{{ t('tasks.execTime') }}</legend>
          <div class="flex flex-wrap gap-2" role="tablist" :aria-label="t('tasks.timeMode')">
            <button
              v-for="k in kindOptions"
              :key="k.value"
              type="button"
              role="tab"
              :aria-selected="draft.kind === k.value"
              class="min-h-[44px] rounded-lg border px-3 text-sm"
              :class="draft.kind === k.value
                ? 'border-blue-600 bg-blue-50 text-blue-700 dark:border-blue-500 dark:bg-blue-950 dark:text-blue-300'
                : 'border-slate-300 dark:border-slate-700'"
              @click="draft.kind = k.value"
            >
              {{ k.label }}
            </button>
          </div>

          <div class="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label v-if="draft.kind !== 'custom'" class="field">
              <span>{{ t('tasks.timeLabel') }}</span>
              <input v-model="draft.time" class="input" type="time" required />
            </label>
            <label v-if="draft.kind === 'once'" class="field">
              <span>{{ t('tasks.dateLabel') }}</span>
              <input v-model="draft.date" class="input" type="date" required :min="todayStr" />
            </label>
            <div v-if="draft.kind === 'weekly'" class="field">
              <span>{{ t('tasks.weekdayLabel') }}</span>
              <div class="flex flex-wrap gap-2">
                <button
                  v-for="w in weekdayOptions"
                  :key="w.value"
                  type="button"
                  class="min-h-[44px] rounded-lg border px-3 text-sm"
                  :class="draft.weekdays?.includes(w.value)
                    ? 'border-blue-600 bg-blue-50 text-blue-700 dark:border-blue-500 dark:bg-blue-950 dark:text-blue-300'
                    : 'border-slate-300 dark:border-slate-700'"
                  :aria-pressed="draft.weekdays?.includes(w.value)"
                  @click="toggleWeekday(w.value)"
                >
                  {{ w.label }}
                </button>
              </div>
            </div>
            <label v-if="draft.kind === 'custom'" class="field sm:col-span-2">
              <span>{{ t('tasks.cronLabel') }}</span>
              <input v-model="draft.cron" class="input font-mono" placeholder="0 8 * * 1-5" required />
              <span class="field-hint">{{ t('tasks.cronHint') }}</span>
            </label>
          </div>
          <p v-if="compiledCron" class="mt-2 text-xs text-slate-500 dark:text-slate-400">
            {{ t('tasks.cronToSubmit') }}<code class="font-mono">{{ compiledCron }}</code>
            <span v-if="draft.kind !== 'custom'">（{{ describeCron(compiledCron) }}）</span>
          </p>
        </fieldset>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label class="field">
            <span>{{ t('tasks.timezoneLabel') }}</span>
            <select v-model="form.timezone" class="input">
              <option v-for="tz in TIMEZONE_OPTIONS" :key="tz" :value="tz">{{ tz }}</option>
            </select>
          </label>
          <label class="field">
            <span>{{ t('tasks.retryLabel') }}</span>
            <input v-model.number="form.retry_count" class="input" type="number" min="0" max="5" />
          </label>
        </div>

        <fieldset>
          <legend class="mb-2 text-sm font-semibold">{{ t('tasks.targetLegend') }}</legend>
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label class="field">
              <span>{{ t('tasks.actionLabel') }}</span>
              <select v-model="form.action" class="input">
                <option v-for="a in actionOptions" :key="a.value" :value="a.value">{{ a.label }}</option>
              </select>
            </label>
            <label class="field">
              <span>{{ t('tasks.targetTypeLabel') }}</span>
              <select v-model="form.target_type" class="input">
                <option value="device">{{ t('tasks.targetTypeDeviceOption') }}</option>
                <option value="group">{{ t('tasks.targetTypeGroupOption') }}</option>
              </select>
            </label>
            <label class="field">
              <span>{{ t('tasks.targetSelectLabel') }}</span>
              <input
                v-if="form.target_type === 'device'"
                v-model="deviceSearch"
                class="input mb-2"
                type="search"
                :placeholder="t('tasks.searchDevicePlaceholder')"
                :aria-label="t('tasks.searchDeviceAria')"
              />
              <select v-model="form.target_id" class="input" required>
                <option value="" disabled>{{ t('tasks.selectPlaceholder') }}</option>
                <template v-if="form.target_type === 'device'">
                  <option v-for="d in selectorDevices" :key="d.id" :value="d.id">{{ d.name }}（{{ d.ip || d.mac }}）</option>
                </template>
                <template v-else>
                  <option v-for="g in devices.groups" :key="g.id" :value="g.id">{{ g.name }}</option>
                </template>
              </select>
              <span v-if="errors.target_id" class="field-error">{{ errors.target_id }}</span>
            </label>
          </div>
          <p v-if="form.action === 'sleep'" class="mt-2 text-xs text-slate-500 dark:text-slate-400">
            {{ t('tasks.sleepNote') }}
          </p>
        </fieldset>

        <div class="flex flex-wrap gap-4 text-sm">
          <label class="flex items-center gap-2">
            <input v-model="form.enabled" type="checkbox" class="h-5 w-5 accent-blue-600" />
            {{ t('tasks.enableTask') }}
          </label>
          <label class="flex items-center gap-2">
            <input v-model="form.run_once" type="checkbox" class="h-5 w-5 accent-blue-600" :disabled="draft.kind === 'once'" />
            {{ t('tasks.runOnceLabel') }}
          </label>
          <span v-if="draft.kind === 'once'" class="w-full text-xs text-slate-500 dark:text-slate-400">{{ t('tasks.onceAutoDisableNote') }}</span>
        </div>

        <div v-if="generalError" class="rounded-lg bg-rose-50 px-3 py-2 text-sm text-rose-700 dark:bg-rose-950 dark:text-rose-300">
          {{ generalError }}
        </div>

        <div class="flex justify-end gap-2">
          <button type="button" class="btn-secondary min-h-[44px]" @click="close">{{ t('common.cancel') }}</button>
          <button type="submit" class="btn-primary min-h-[44px]" :disabled="submitting">
            {{ submitting ? t('tasks.saving') : editing ? t('tasks.saveChanges') : t('tasks.createTask') }}
          </button>
        </div>
      </form>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { ApiError, type Schedule } from '../api/types'
import { t } from '../locales'
import { useDevicesStore } from '../stores/devices'
import { useTasksStore } from '../stores/tasks'
import { useUiStore } from '../stores/ui'
import { TIMEZONE_OPTIONS, compileCron, describeCron, getWeekdayOptions, isOnceDateTimeInFuture, parseCron, todayLocalString, type ScheduleDraft } from '../utils/cron'
import { buildScheduleBody, getActionOptions, nextRunOnce } from '../utils/schedule'

const props = defineProps<{ editing?: Schedule | null }>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'saved'): void }>()

const devices = useDevicesStore()
const tasks = useTasksStore()
const ui = useUiStore()

const editing = computed(() => !!props.editing)

const kindOptions = computed(() => [
  { value: 'once', label: t('tasks.kindOnce') },
  { value: 'daily', label: t('tasks.kindDaily') },
  { value: 'weekly', label: t('tasks.kindWeekly') },
  { value: 'custom', label: t('tasks.kindCustom') },
] as const)
const weekdayOptions = computed(() => getWeekdayOptions())
const actionOptions = computed(() => getActionOptions())

const draft = reactive<ScheduleDraft>(
  // v0.3.3 问题 1：编辑时从原 cron 还原草稿，提交才不会把原 cron 覆盖成默认值；
  // 只有新建才用每天 08:00 工作日的默认草稿。
  props.editing
    ? parseCron(props.editing.cron_expr)
    : {
        kind: 'daily',
        time: '08:00',
        weekdays: [1, 2, 3, 4, 5],
        cron: '0 8 * * 1-5',
      },
)
const form = reactive({
  name: props.editing?.name ?? '',
  timezone: props.editing?.timezone ?? 'Asia/Shanghai',
  retry_count: props.editing?.retry_count ?? 1,
  action: (props.editing?.action === 'sleep' ? 'sleep' : 'wake') as 'wake' | 'sleep',
  target_type: (props.editing?.target_type ?? 'device') as 'device' | 'group',
  target_id: props.editing?.target_id ?? '',
  enabled: props.editing ? props.editing.enabled : true,
  // v0.3.3 问题 4：单次任务必须执行后自动禁用，编辑到单次草稿时同样强制勾选。
  run_once: draft.kind === 'once' ? true : (props.editing?.run_once ?? false),
})
// 切离 once 后要恢复的值（编辑单次任务时记原值；新建时记 false）。
const savedNonOnceRunOnce = ref(props.editing?.run_once ?? false)
watch(
  () => draft.kind,
  (kind) => {
    const next = nextRunOnce(kind, form.run_once, savedNonOnceRunOnce.value)
    form.run_once = next.runOnce
    savedNonOnceRunOnce.value = next.savedNonOnceRunOnce
  },
)
/** 单次日期 input 的 min：今天（v0.3.3 问题 4）。 */
const todayStr = todayLocalString()
const errors = reactive<Record<string, string>>({})
const generalError = ref('')
const submitting = ref(false)
const initialSnapshot = JSON.stringify({ form, draft })

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && !ui.confirmState) void close()
}

onMounted(() => window.addEventListener('keydown', onKeydown))
onUnmounted(() => window.removeEventListener('keydown', onKeydown))

/** 目标下拉：全量设备 + 名称/MAC 搜索（v0.3.3 问题 5）。已选设备即使不在
 *  当前搜索结果里也保留在列表顶部，避免选中后搜索一改就“丢了”目标。 */
const deviceSearch = ref('')
const selectorDevices = computed(() => {
  const q = deviceSearch.value.trim().toLowerCase()
  const all = devices.allItems
  const filtered = !q
    ? all
    : all.filter((d) => d.name.toLowerCase().includes(q) || d.mac.toLowerCase().includes(q))
  if (form.target_type === 'device' && form.target_id) {
    const selected = all.find((d) => d.id === form.target_id)
      ?? devices.items.find((d) => d.id === form.target_id)
    if (selected && !filtered.some((d) => d.id === selected.id)) return [selected, ...filtered]
  }
  return filtered
})
if (devices.allItems.length === 0) void devices.loadForSelector()

const compiledCron = computed(() => {
  try {
    return compileCron(draft)
  } catch {
    return ''
  }
})

function toggleWeekday(v: number) {
  const list = draft.weekdays ?? []
  const idx = list.indexOf(v)
  if (idx >= 0) list.splice(idx, 1)
  else list.push(v)
  draft.weekdays = list
}

async function submit() {
  if (submitting.value) return
  generalError.value = ''
  Object.keys(errors).forEach((k) => delete errors[k])
  let cron = ''
  try {
    cron = compileCron(draft)
  } catch (e) {
    generalError.value = e instanceof Error ? e.message : t('tasks.cronInvalid')
    return
  }
  // v0.3.3 问题 4：单次任务的执行时间必须在未来（过去日期 / 今天已过的时间都拒绝）。
  if (draft.kind === 'once' && (!draft.date || !isOnceDateTimeInFuture(draft.date, draft.time))) {
    generalError.value = t('tasks.onceMustBeFuture')
    return
  }
  if (!form.name.trim()) {
    errors.name = t('tasks.nameRequired')
    return
  }
  if (!form.target_id) {
    errors.target_id = t('tasks.targetRequired')
    return
  }
  submitting.value = true
  try {
    const body: Record<string, unknown> = buildScheduleBody({
      name: form.name,
      cron_expr: cron,
      timezone: form.timezone,
      target_type: form.target_type,
      target_id: form.target_id,
      action: form.action,
      retry_count: form.retry_count,
      run_once: form.run_once,
      enabled: form.enabled,
    })
    if (editing.value && props.editing) {
      await tasks.update(props.editing.id, body)
      ui.toast(t('tasks.updatedToast'), 'success')
    } else {
      await tasks.create(body)
      ui.toast(t('tasks.createdToast'), 'success')
    }
    emit('saved')
    emit('close')
  } catch (e) {
    if (e instanceof ApiError) {
      for (const fe of e.errors) errors[fe.field] = fe.message
      if (e.errors.length === 0) generalError.value = e.message
    } else {
      generalError.value = t('tasks.saveFailedRetry')
    }
  } finally {
    submitting.value = false
  }
}

async function close() {
  if (JSON.stringify({ form, draft }) !== initialSnapshot) {
    const ok = await ui.confirm({
      title: t('forms.unsavedTitle'),
      message: t('forms.unsavedMessage'),
      confirmLabel: t('forms.unsavedDiscard'),
      danger: true,
    })
    if (!ok) return
  }
  emit('close')
}
</script>
