<template>
  <div class="space-y-3 md:space-y-5">
    <!-- Compact single-row header on mobile, spacious on desktop -->
    <div class="flex items-center justify-between gap-2">
      <h1 class="whitespace-nowrap text-lg font-bold tracking-tight md:text-xl">{{ t('devices.title') }}</h1>
      <div class="flex shrink-0 items-center gap-1.5 md:gap-2">
        <button
          type="button"
          class="btn-secondary h-9 w-9 min-h-0 p-0 md:h-auto md:min-h-[40px] md:w-auto md:gap-1.5 md:px-3.5"
          :disabled="devices.refreshingAll || devices.loading"
          :aria-label="devices.refreshingAll ? t('devices.refreshingStatus') : t('devices.refreshStatus')"
          :title="devices.refreshingAll ? t('devices.refreshingStatus') : t('devices.refreshStatus')"
          @click="manualRefresh"
        >
          <AppIcon name="refresh" :size="15" :class="{ 'animate-spin': devices.refreshingAll }" />
          <span class="hidden md:inline">{{ devices.refreshingAll ? t('devices.refreshingStatus') : t('devices.refreshStatus') }}</span>
        </button>
        <button
          type="button"
          class="btn-secondary h-9 min-h-0 px-2.5 text-xs md:h-auto md:min-h-[40px] md:px-3.5 md:text-sm"
          @click="openGroupModal"
        >
          <span class="md:hidden">{{ t('devices.groupShort') }}</span>
          <span class="hidden md:inline">{{ t('devices.newGroup') }}</span>
        </button>
        <button
          type="button"
          class="btn-primary h-9 min-h-0 px-3 text-xs md:h-auto md:min-h-[40px] md:px-4 md:text-sm"
          @click="showForm = true"
        >
          <span class="md:hidden">{{ t('devices.addShort') }}</span>
          <span class="hidden md:inline">{{ t('devices.add') }}</span>
        </button>
      </div>
    </div>

    <!-- Mobile compact search + collapsible filter bar -->
    <div class="space-y-2 md:hidden">
      <div class="flex items-center gap-2">
        <input
          v-model="devices.q"
          class="input h-9 min-h-0 flex-1 text-sm"
          :placeholder="t('devices.searchPlaceholderShort')"
          :aria-label="t('devices.searchLabel')"
          @input="onSearchInput"
          @keyup.enter="search"
        />
        <button
          type="button"
          class="btn-secondary h-9 min-h-0 shrink-0 gap-1.5 px-2.5 text-xs"
          :class="{ 'border-indigo-500/70 text-indigo-600 dark:border-indigo-400/70 dark:text-indigo-300': mobileFiltersOpen || mobileFilterCount > 0 }"
          :aria-expanded="mobileFiltersOpen"
          @click="mobileFiltersOpen = !mobileFiltersOpen"
        >
          <AppIcon name="filter" :size="14" />
          <span>{{ t('devices.filterToggle') }}</span>
          <span
            v-if="mobileFilterCount > 0"
            class="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-indigo-500 px-1 text-[10px] font-semibold leading-none text-white"
          >{{ mobileFilterCount }}</span>
        </button>
      </div>

      <div v-if="mobileFiltersOpen" class="card space-y-2.5 p-3">
        <div class="grid grid-cols-2 gap-2">
          <label class="space-y-1">
            <span class="block text-[11px] font-medium text-zinc-500 dark:text-zinc-400">{{ t('devices.statusFilterLabel') }}</span>
            <select v-model="devices.statusFilter" class="input h-9 min-h-0 py-1 text-xs" @change="search">
              <option value="">{{ t('common.all') }}</option>
              <option value="online">{{ t('common.online') }}</option>
              <option value="offline">{{ t('common.offline') }}</option>
              <option value="unknown">{{ t('common.unknown') }}</option>
              <option value="checking">{{ t('devices.statusChecking') }}</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="block text-[11px] font-medium text-zinc-500 dark:text-zinc-400">{{ t('devices.groupFilterLabel') }}</span>
            <select v-model="devices.groupFilter" class="input h-9 min-h-0 py-1 text-xs" @change="search">
              <option value="">{{ t('common.all') }}</option>
              <option v-for="g in devices.groups" :key="g.id" :value="g.id">{{ g.name }}</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="block text-[11px] font-medium text-zinc-500 dark:text-zinc-400">{{ t('devices.agentFilterLabel') }}</span>
            <select v-model="devices.agentFilter" class="input h-9 min-h-0 py-1 text-xs" @change="search">
              <option value="">{{ t('common.all') }}</option>
              <option v-for="a in agents.items" :key="a.id" :value="a.id">{{ a.name }}</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="block text-[11px] font-medium text-zinc-500 dark:text-zinc-400">{{ t('devices.networkFilterLabel') }}</span>
            <select v-model="devices.networkFilter" class="input h-9 min-h-0 py-1 text-xs" @change="search">
              <option value="">{{ t('common.all') }}</option>
              <option v-for="n in devices.networks" :key="n.id" :value="n.id">{{ formatNetworkLabel(n) }}</option>
            </select>
          </label>
        </div>
        <div class="flex items-center justify-between gap-2 border-t border-zinc-100 pt-2.5 dark:border-[#222633]">
          <label class="inline-flex cursor-pointer items-center gap-2 text-xs text-zinc-600 dark:text-zinc-300">
            <input v-model="verifyWake" type="checkbox" class="h-4 w-4 rounded accent-indigo-500" />
            <span>{{ t('devices.verifyWakeShort') }}</span>
          </label>
          <button
            v-if="hasActiveFilters || verifyWake"
            type="button"
            class="shrink-0 text-xs font-medium text-indigo-600 dark:text-indigo-400"
            @click="resetMobileFilters"
          >
            {{ t('devices.resetFilters') }}
          </button>
        </div>
      </div>
    </div>

    <!-- Desktop 搜索与筛选 -->
    <div class="card hidden space-y-3 p-4 md:block">
      <div class="flex flex-wrap items-end gap-3">
        <label class="field min-w-52 flex-1">
          <span>{{ t('devices.searchLabel') }}</span>
          <input
            v-model="devices.q"
            class="input"
            :placeholder="t('devices.searchPlaceholder')"
            @input="onSearchInput"
            @keyup.enter="search"
          />
        </label>
        <label class="field">
          <span>{{ t('devices.statusFilterLabel') }}</span>
          <select v-model="devices.statusFilter" class="input" @change="search">
            <option value="">{{ t('common.all') }}</option>
            <option value="online">{{ t('common.online') }}</option>
            <option value="offline">{{ t('common.offline') }}</option>
            <option value="unknown">{{ t('common.unknown') }}</option>
            <option value="checking">{{ t('devices.statusChecking') }}</option>
          </select>
        </label>
        <label class="field">
          <span>{{ t('devices.groupFilterLabel') }}</span>
          <select v-model="devices.groupFilter" class="input" @change="search">
            <option value="">{{ t('common.all') }}</option>
            <option v-for="g in devices.groups" :key="g.id" :value="g.id">{{ g.name }}</option>
          </select>
        </label>
        <label class="field">
          <span>{{ t('devices.agentFilterLabel') }}</span>
          <select v-model="devices.agentFilter" class="input" @change="search">
            <option value="">{{ t('common.all') }}</option>
            <option v-for="a in agents.items" :key="a.id" :value="a.id">{{ a.name }}</option>
          </select>
        </label>
        <label class="field">
          <span>{{ t('devices.networkFilterLabel') }}</span>
          <select v-model="devices.networkFilter" class="input" @change="search">
            <option value="">{{ t('common.all') }}</option>
            <option v-for="n in devices.networks" :key="n.id" :value="n.id">{{ formatNetworkLabel(n) }}</option>
          </select>
        </label>
        <button class="btn-secondary min-h-[40px]" @click="search">{{ t('common.search') }}</button>
        <button v-if="hasActiveFilters" class="btn-ghost min-h-[40px]" @click="resetFilters">{{ t('devices.resetFilters') }}</button>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-3 border-t border-zinc-100 pt-3 dark:border-[#222633]">
        <label class="inline-flex cursor-pointer items-center gap-2 text-sm text-zinc-600 dark:text-zinc-300">
          <input v-model="verifyWake" type="checkbox" class="h-4 w-4 accent-indigo-500" />
          {{ t('devices.verifyWake') }}
        </label>
      </div>
    </div>

    <!-- Conditional Batch Wake Bar (only shown when devices are selected) -->
    <div
      v-if="selected.size > 0"
      class="card flex flex-wrap items-center justify-between gap-2 border-indigo-500/30 bg-indigo-500/5 px-3 py-2 dark:border-indigo-400/30 dark:bg-indigo-500/10"
    >
      <span class="text-xs font-medium text-indigo-700 dark:text-indigo-300">
        {{ t('devices.selectedCount', { count: selected.size }) }}
      </span>
      <div class="flex items-center gap-2">
        <button type="button" class="btn-ghost h-8 min-h-0 px-2.5 text-xs" @click="clearSelection">
          {{ t('devices.clearSelection') }}
        </button>
        <button
          type="button"
          class="btn-primary h-8 min-h-0 px-3 text-xs"
          :disabled="batchBusy"
          @click="doBatchWake"
        >
          {{ t('devices.batchWake', { count: selected.size }) }}
        </button>
      </div>
    </div>

    <!-- 列表 -->
    <ErrorState v-if="devices.error && devices.items.length > 0" :message="devices.error" compact @retry="retry" />
    <div class="card overflow-hidden">
      <div v-if="devices.loading" class="space-y-2 p-4" aria-busy="true">
        <span class="sr-only">{{ t('common.loading') }}</span>
        <div v-for="i in 4" :key="i" class="skeleton h-16"></div>
      </div>
      <ErrorState v-else-if="devices.error && devices.items.length === 0" :message="devices.error" @retry="retry" />
      <EmptyState
        v-else-if="devices.items.length === 0"
        :title="t('devices.emptyTitle')"
        :hint="t('devices.emptyHint')"
        icon="🖥️"
      >
        <div class="mt-4 flex flex-wrap justify-center gap-2">
          <button v-if="hasActiveFilters" class="btn-secondary min-h-[44px]" @click="resetFilters">{{ t('devices.resetFilters') }}</button>
          <button class="btn-primary min-h-[44px]" @click="showForm = true">{{ t('devices.add') }}</button>
        </div>
      </EmptyState>
      <div v-else class="device-table-wrap overflow-x-auto">
        <table class="w-full min-w-[960px] text-left text-sm">
          <thead class="border-b border-zinc-200 bg-zinc-50 dark:border-[#222633] dark:bg-[#0e1017]">
            <tr>
              <th class="px-3 py-3"><input v-model="selectAll" type="checkbox" class="h-5 w-5 accent-indigo-500" :aria-label="t('devices.selectAll')" /></th>
              <th class="px-3 py-3">{{ t('devices.colDevice') }}</th>
              <th class="px-3 py-3">{{ t('devices.colMacIp') }}</th>
              <th class="px-3 py-3">{{ t('devices.colAgent') }}</th>
              <th class="px-3 py-3">{{ t('devices.colNetwork') }}</th>
              <th class="px-3 py-3">{{ t('devices.colStatus') }}</th>
              <th class="whitespace-nowrap px-3 py-3">{{ t('devices.colLastChecked') }}</th>
              <th class="px-3 py-3 text-right">{{ t('devices.colActions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in devices.items" :key="d.id" class="border-b border-zinc-100 last:border-0 dark:border-[#222633]">
              <td class="px-3 py-3"><input :checked="selected.has(d.id)" type="checkbox" class="h-5 w-5 accent-indigo-500" :aria-label="t('devices.selectDevice', { name: d.name })" @change="toggleSelect(d.id)" /></td>
              <td class="px-3 py-3">
                <div class="font-medium">{{ d.name }}</div>
                <div class="text-xs text-zinc-500 dark:text-zinc-400">
                  {{ deviceTypeLabel(d.device_type) }} · {{ d.enabled === false ? t('devices.disabled') : t('devices.enabled') }}
                  <span v-if="devices.groupById(d.group_id)?.name">· {{ devices.groupById(d.group_id)?.name }}</span>
                  <span v-if="d.remark">· {{ d.remark }}</span>
                </div>
              </td>
              <td class="px-3 py-3 font-mono text-xs">
                <div class="break-all">{{ d.mac }}</div>
                <div class="text-zinc-500 dark:text-zinc-400">{{ d.ip || t('devices.notConfigured') }}{{ t('devices.port', { port: d.wol_port }) }}</div>
              </td>
              <td class="whitespace-nowrap px-3 py-3 text-xs">
                <span v-if="agentById(d.agent_id)">{{ agentById(d.agent_id)?.name }}</span>
                <span v-else class="text-amber-600 dark:text-amber-400">{{ t('devices.noAgent') }}</span>
              </td>
              <td class="px-3 py-3 text-xs">
                <div>{{ devices.networkById(d.network_id)?.name || t('devices.defaultNetwork') }}</div>
                <div v-if="devices.networkById(d.network_id)?.cidr && devices.networkById(d.network_id)?.cidr !== devices.networkById(d.network_id)?.name" class="font-mono text-zinc-500 dark:text-zinc-400">{{ devices.networkById(d.network_id)?.cidr }}</div>
              </td>
              <td class="px-3 py-3">
                <StatusBadge :tone="statusTone(d.status)" :label="statusLabel(d.status)" />
                <div v-if="d.last_status_error" class="mt-1 max-w-44 break-words text-xs text-amber-600 dark:text-amber-400">
                  {{ d.last_status_error }}
                </div>
              </td>
              <td class="px-3 py-3 text-xs text-zinc-500 dark:text-zinc-400" :title="formatTime(d.last_checked_at)">
                {{ formatRelativeTime(d.last_checked_at) }}
                <div>{{ d.status_method }}</div>
              </td>
              <td class="px-3 py-3">
                <div class="flex items-center justify-end gap-1.5 whitespace-nowrap">
                  <button class="btn-primary h-8 px-2.5 text-xs" :disabled="devices.busyIds.has(d.id) || d.enabled === false" @click="wake(d)">{{ t('devices.wake') }}</button>
                  <button class="btn-secondary h-8 px-2.5 text-xs" :disabled="devices.busyIds.has(d.id) || devices.checkingIds.has(d.id)" @click="check(d)">{{ t('devices.check') }}</button>
                  <button
                    v-if="d.sleep_type === 'http_sol' || d.sleep_type === 'ssh'"
                    class="btn-secondary h-8 px-2.5 text-xs"
                    :disabled="devices.busyIds.has(d.id)"
                    @click="sleep(d)"
                  >
                    {{ t('devices.sleep') }}
                  </button>
                  <button
                    v-if="d.sleep_type === 'ssh' && d.ssh_password_set"
                    class="btn-secondary h-8 px-2.5 text-xs"
                    @click="openTerminal(d)"
                  >
                    {{ t('devices.terminal') }}
                  </button>
                  <button class="btn-secondary h-8 px-2.5 text-xs" @click="edit(d)">{{ t('common.edit') }}</button>
                  <button class="btn-danger-subtle h-8 px-2.5 text-xs" @click="remove(d)">{{ t('common.delete') }}</button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="!devices.loading && devices.items.length > 0" class="device-mobile-list">
        <article v-for="d in devices.items" :key="`mobile-${d.id}`" class="device-mobile-card">
          <div class="device-mobile-head">
            <input :checked="selected.has(d.id)" type="checkbox" class="h-4 w-4 shrink-0 accent-indigo-500" :aria-label="t('devices.selectDevice', { name: d.name })" @change="toggleSelect(d.id)" />
            <div class="device-mobile-title">
              <span class="status-dot" :class="`is-${d.status}`" :title="statusLabel(d.status)"></span>
              <strong>{{ d.name }}</strong>
            </div>
            <span v-if="d.ip" class="mono-pill shrink-0">{{ d.ip }}</span>
            <StatusBadge v-else :tone="statusTone(d.status)" :label="statusLabel(d.status)" />
          </div>
          <div class="device-mobile-sub">
            <span class="device-mobile-meta">
              <span class="sub-mono">{{ d.mac }}</span>
              <span class="sub-sep">·</span>
              <span class="truncate">{{ agentById(d.agent_id)?.name || t('devices.unassigned') }}</span>
              <span class="sub-sep">·</span>
              <span class="truncate">{{ devices.networkById(d.network_id)?.name || t('devices.defaultNetwork') }}</span>
              <span v-if="d.enabled === false" class="shrink-0 text-rose-400">· {{ t('devices.disabled') }}</span>
            </span>
            <span class="device-mobile-time" :title="formatTime(d.last_checked_at)">{{ formatRelativeTime(d.last_checked_at) }}</span>
          </div>
          <div v-if="d.last_status_error" class="device-mobile-error">{{ d.last_status_error }}</div>
          <div class="device-mobile-actions">
            <button type="button" class="device-mobile-act device-wake-btn" :disabled="devices.busyIds.has(d.id) || d.enabled === false" @click="wake(d)">
              <AppIcon name="wake" :size="13" />
              <span>{{ devices.busyIds.has(d.id) ? t('dashboard.wakeSending') : t('devices.wake') }}</span>
            </button>
            <button
              v-if="d.sleep_type === 'ssh' && d.ssh_password_set"
              type="button"
              class="device-mobile-act device-terminal-btn"
              @click="openTerminal(d)"
            >
              <AppIcon name="terminal" :size="13" />
              <span>{{ t('devices.terminal') }}</span>
            </button>
            <button
              v-else
              type="button"
              class="device-mobile-act device-terminal-btn"
              :disabled="devices.busyIds.has(d.id) || devices.checkingIds.has(d.id)"
              @click="check(d)"
            >
              <AppIcon name="refresh" :size="13" :class="{ 'animate-spin': devices.checkingIds.has(d.id) }" />
              <span>{{ t('devices.check') }}</span>
            </button>
            <button
              type="button"
              class="device-mobile-act device-more-trigger"
              :aria-label="t('devices.moreActions')"
              @click="openActionSheet(d)"
            >
              <span aria-hidden="true" class="device-more-dots">•••</span>
              <span>{{ t('nav.more') }}</span>
            </button>
          </div>
        </article>
      </div>
      <div class="border-t border-zinc-200 px-3 py-2 dark:border-[#222633] md:px-4 md:py-2.5">
        <Pagination
          :total="devices.total"
          :page="devices.page"
          :page-size="devices.pageSize"
          @change="changePage"
          @size-change="changeSize"
        />
      </div>
    </div>

    <DeviceForm v-if="showForm" :editing="editingDevice" @close="closeForm" @saved="onSaved" />

    <!-- Mobile Bottom Action Sheet (teleported to body — zero clipping) -->
    <Teleport to="body">
      <div
        v-if="actionSheetDevice"
        class="device-sheet-backdrop"
        @click.self="closeActionSheet"
      >
        <div
          role="dialog"
          aria-modal="true"
          :aria-label="actionSheetDevice.name"
          class="device-sheet-panel"
        >
          <div class="drawer-handle"></div>
          <div class="device-sheet-header">
            <div class="flex min-w-0 items-center gap-2">
              <span class="status-dot" :class="`is-${actionSheetDevice.status}`"></span>
              <strong class="truncate text-[15px] font-semibold">{{ actionSheetDevice.name }}</strong>
            </div>
            <div class="mt-0.5 truncate font-mono text-xs text-zinc-500 dark:text-zinc-400">
              {{ actionSheetDevice.ip || actionSheetDevice.mac }}
            </div>
          </div>
          <div class="device-sheet-actions">
            <button
              type="button"
              class="device-sheet-row"
              :disabled="devices.busyIds.has(actionSheetDevice.id) || devices.checkingIds.has(actionSheetDevice.id)"
              @click="runSheetAction(check)"
            >
              <AppIcon name="refresh" :size="16" class="text-zinc-500 dark:text-zinc-400" />
              <span>{{ t('devices.checkStatus') }}</span>
            </button>
            <button
              v-if="actionSheetDevice.sleep_type === 'http_sol' || actionSheetDevice.sleep_type === 'ssh'"
              type="button"
              class="device-sheet-row"
              :disabled="devices.busyIds.has(actionSheetDevice.id)"
              @click="runSheetAction(sleep)"
            >
              <AppIcon name="power" :size="16" class="text-amber-500" />
              <span>{{ t('devices.sleep') }}</span>
            </button>
            <button
              type="button"
              class="device-sheet-row"
              @click="runSheetAction(edit)"
            >
              <AppIcon name="edit" :size="16" class="text-zinc-500 dark:text-zinc-400" />
              <span>{{ t('common.edit') }}</span>
            </button>
            <button
              type="button"
              class="device-sheet-row is-danger"
              @click="runSheetAction(remove)"
            >
              <AppIcon name="trash" :size="16" />
              <span>{{ t('common.delete') }}</span>
            </button>
          </div>
          <button type="button" class="device-sheet-cancel" @click="closeActionSheet">
            {{ t('common.cancel') }}
          </button>
        </div>
      </div>
    </Teleport>

    <!-- 新建分组弹窗 -->
    <div v-if="showGroupModal" class="fixed inset-0 z-[80] flex items-end justify-center bg-black/60 sm:items-center sm:p-4" @click.self="showGroupModal = false">
      <div role="dialog" aria-modal="true" class="card w-full max-w-md p-5">
        <div class="flex items-center justify-between">
          <h2 class="text-lg font-semibold">{{ t('devices.groupModalTitle') }}</h2>
          <button class="btn-ghost min-h-[44px] min-w-[44px]" :aria-label="t('common.close')" @click="showGroupModal = false">✕</button>
        </div>
        <form class="mt-4 space-y-4" @submit.prevent="submitGroup">
          <label class="field">
            <span>{{ t('devices.groupNameLabel') }} *</span>
            <input v-model="groupForm.name" class="input" required maxlength="64" :placeholder="t('devices.groupNamePlaceholder')" />
          </label>
          <label class="field">
            <span>{{ t('devices.groupDescLabel') }}</span>
            <input v-model="groupForm.description" class="input" maxlength="200" :placeholder="t('common.optional')" />
          </label>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn-secondary min-h-[44px]" @click="showGroupModal = false">{{ t('common.cancel') }}</button>
            <button type="submit" class="btn-primary min-h-[44px]" :disabled="groupSubmitting || !groupForm.name.trim()">{{ t('common.create') }}</button>
          </div>
        </form>
      </div>
    </div>

    <!-- 批量唤醒结果 -->
    <div v-if="devices.lastBatch" class="fixed inset-0 z-[80] flex items-end justify-center bg-black/60 sm:items-center sm:p-4" @click.self="devices.lastBatch = null">
      <div role="dialog" aria-modal="true" class="card max-h-[92vh] w-full max-w-xl overflow-y-auto p-5">
        <div class="flex items-center justify-between">
          <h2 class="text-lg font-semibold">{{ t('devices.batchResultTitle') }}</h2>
          <button class="btn-ghost min-h-[44px] min-w-[44px]" @click="devices.lastBatch = null" :aria-label="t('common.close')">✕</button>
        </div>
        <p class="mt-2 text-sm text-zinc-600 dark:text-zinc-300">
          {{ t('devices.batchResultSummary', { total: devices.lastBatch.total, success: devices.lastBatch.success, failed: devices.lastBatch.failed, skipped: devices.lastBatch.skipped, duration: formatDurationMs(devices.lastBatch.duration_ms) }) }}
        </p>
        <ul class="mt-4 space-y-2 text-sm">
          <li
            v-for="r in devices.lastBatch.results"
            :key="r.device_id"
            class="flex items-start justify-between gap-2 rounded-lg bg-zinc-50 px-3 py-2 dark:bg-[#151822]"
          >
            <span class="min-w-0">
              <span class="font-medium">{{ r.name }}</span>
              <span class="text-xs text-zinc-500"> {{ r.mac }}</span>
              <span v-if="r.reason" class="block text-xs text-zinc-500 dark:text-zinc-400">{{ r.reason }}</span>
            </span>
            <StatusBadge
              :tone="r.status === 'sent' ? 'green' : r.status === 'failed' ? 'red' : 'gray'"
              :label="r.status === 'sent' ? (r.boot_status === 'online' ? t('devices.batchSentOnline') : r.boot_status === 'timeout' ? t('devices.batchSentTimeout') : t('devices.batchSent')) : r.status === 'failed' ? t('devices.batchFailed') : t('devices.batchSkipped')"
            />
          </li>
        </ul>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, DEVICE_TYPES, formatNetworkLabel, type Device } from '../api/types'
import AppIcon from '../components/AppIcon.vue'
import DeviceForm from '../components/DeviceForm.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import Pagination from '../components/Pagination.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { t } from '../locales'
import { useAgentsStore } from '../stores/agents'
import { useDevicesStore } from '../stores/devices'
import { useUiStore } from '../stores/ui'
import { formatDurationMs, formatRelativeTime, formatTime } from '../utils/format'

const devices = useDevicesStore()
const agents = useAgentsStore()
const ui = useUiStore()
const router = useRouter()

const showForm = ref(false)
const editingDevice = ref<Device | null>(null)
const selected = ref<Set<string>>(new Set())
const verifyWake = ref(false)
const batchBusy = ref(false)
const showGroupModal = ref(false)
const groupSubmitting = ref(false)
const groupForm = reactive({ name: '', description: '' })
const mobileFiltersOpen = ref(false)
const actionSheetDevice = ref<Device | null>(null)
let searchDebounceTimer: number | null = null

const hasActiveFilters = computed(() =>
  Boolean(devices.q || devices.statusFilter || devices.agentFilter || devices.networkFilter || devices.groupFilter),
)

const mobileFilterCount = computed(() => {
  let count = 0
  if (devices.statusFilter) count++
  if (devices.groupFilter) count++
  if (devices.agentFilter) count++
  if (devices.networkFilter) count++
  if (verifyWake.value) count++
  return count
})

const selectAll = computed({
  get: () => devices.items.length > 0 && devices.items.every((d) => selected.value.has(d.id)),
  set: (v: boolean) => {
    selected.value = v ? new Set(devices.items.map((d) => d.id)) : new Set()
  },
})

function deviceTypeLabel(type: string): string {
  const found = DEVICE_TYPES.find((x) => x.value === type)
  return found ? t(found.labelKey) : t('devices.typeOther')
}

const STATUS_TONE: Record<string, 'green' | 'red' | 'amber' | 'gray'> = {
  online: 'green',
  offline: 'red',
  unknown: 'amber',
  checking: 'gray',
}

function statusTone(s: string) {
  return STATUS_TONE[s] ?? 'gray'
}

function statusLabel(s: string) {
  switch (s) {
    case 'online': return t('common.online')
    case 'offline': return t('common.offline')
    case 'unknown': return t('common.unknown')
    case 'checking': return t('devices.statusChecking')
    default: return s
  }
}

function agentById(id: string) {
  return agents.items.find((a) => a.id === id)
}

function toggleSelect(id: string) {
  const next = new Set(selected.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selected.value = next
}

function clearSelection() {
  selected.value = new Set()
}

function resetMobileFilters() {
  verifyWake.value = false
  resetFilters()
}

function openActionSheet(d: Device) {
  actionSheetDevice.value = d
}

function closeActionSheet() {
  actionSheetDevice.value = null
}

function runSheetAction(fn: (d: Device) => void) {
  const target = actionSheetDevice.value
  actionSheetDevice.value = null
  if (target) fn(target)
}

function onSearchInput() {
  if (searchDebounceTimer !== null) window.clearTimeout(searchDebounceTimer)
  searchDebounceTimer = window.setTimeout(() => {
    searchDebounceTimer = null
    search()
  }, 300)
}

function search() {
  if (searchDebounceTimer !== null) {
    window.clearTimeout(searchDebounceTimer)
    searchDebounceTimer = null
  }
  selected.value = new Set()
  devices.page = 1
  void devices.load()
}

function resetFilters() {
  devices.q = ''
  devices.statusFilter = ''
  devices.agentFilter = ''
  devices.networkFilter = ''
  devices.groupFilter = ''
  search()
}

function retry() {
  void devices.load()
}

function manualRefresh() {
  void devices.refreshAll({ force: true })
}

function changePage(p: number) {
  selected.value = new Set()
  devices.page = p
  void devices.load()
}

function changeSize(size: number) {
  selected.value = new Set()
  devices.pageSize = size
  devices.page = 1
  void devices.load()
}

function edit(d: Device) {
  editingDevice.value = d
  showForm.value = true
}

function closeForm() {
  showForm.value = false
  editingDevice.value = null
}

function onSaved() {
  closeForm()
  void devices.load()
}

function openGroupModal() {
  groupForm.name = ''
  groupForm.description = ''
  showGroupModal.value = true
}

async function submitGroup() {
  const name = groupForm.name.trim()
  if (!name || groupSubmitting.value) return
  groupSubmitting.value = true
  try {
    await devices.createGroup(name, groupForm.description.trim())
    ui.toast(t('devices.groupCreated', { name }), 'success')
    showGroupModal.value = false
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.groupCreateFailed'), 'error')
  } finally {
    groupSubmitting.value = false
  }
}

async function wake(d: Device) {
  try {
    const res = await devices.wake(d.id, verifyWake.value)
    if (verifyWake.value && res.boot_status === 'online') {
      ui.toast(t('devices.wakeOnlineNamed', { name: d.name }), 'success')
    } else if (verifyWake.value && res.boot_status === 'timeout') {
      ui.toast(t('devices.wakeTimeoutNamed', { name: d.name }), 'info')
    } else {
      ui.toast(t('devices.wakeSentNamed', { name: d.name }), 'success')
      devices.trackWakeStatus(d.id)
    }
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.wakeFailed'), 'error')
  }
}

async function check(d: Device) {
  try {
    const res = await devices.check(d.id)
    ui.toast(t('devices.checkResult', { name: d.name, state: statusLabel(res.state), detail: res.error_reason || (res.latency_ms > 0 ? `${res.latency_ms}ms` : res.method) }), 'info')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.checkFailed'), 'error')
  }
}

async function sleep(d: Device) {
  const ok = await ui.confirm({
    title: t('devices.sleepTitle'),
    message: t('devices.sleepMessage', { name: d.name, address: d.ip || d.mac }),
    confirmLabel: t('devices.sleepConfirm'),
    danger: true,
  })
  if (!ok) return
  try {
    await devices.sleep(d.id, 'shutdown')
    ui.toast(t('devices.sleepSent', { name: d.name }), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.sleepFailed'), 'error')
  }
}

function openTerminal(d: Device) {
  router.push({ name: 'terminal', params: { id: d.id } })
}

async function remove(d: Device) {
  const ok = await ui.confirm({
    title: t('devices.deleteTitle'),
    message: t('devices.deleteMessage', { name: d.name, mac: d.mac }),
    confirmLabel: t('common.confirmDelete'),
    danger: true,
  })
  if (!ok) return
  try {
    await devices.remove(d.id)
    ui.toast(t('devices.deleted'), 'success')
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.deleteFailed'), 'error')
  }
}

async function doBatchWake() {
  if (selected.value.size === 0 || batchBusy.value) return
  batchBusy.value = true
  try {
    const res = await devices.batchWake([...selected.value], verifyWake.value)
    ui.toast(t('devices.batchDone', { success: res.success, failed: res.failed, skipped: res.skipped }), 'success')
    selected.value = new Set()
  } catch (e) {
    ui.toast(e instanceof ApiError ? e.message : t('devices.batchWakeFailed'), 'error')
  } finally {
    batchBusy.value = false
  }
}

function onKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape') return
  if (actionSheetDevice.value) actionSheetDevice.value = null
  else if (showGroupModal.value) showGroupModal.value = false
  else if (devices.lastBatch) devices.lastBatch = null
}

function onVisibilityChange() {
  if (document.visibilityState === 'visible') {
    void devices.refreshAll({ minIntervalMs: 15_000 })
  }
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
  document.addEventListener('visibilitychange', onVisibilityChange)
  void Promise.all([devices.load(), devices.loadGroups(), devices.loadNetworks(), agents.load()]).then(() => {
    void devices.refreshAll({ minIntervalMs: 15_000 })
  })
})

onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
  document.removeEventListener('visibilitychange', onVisibilityChange)
  if (searchDebounceTimer !== null) window.clearTimeout(searchDebounceTimer)
  devices.cancelWakeTracking()
})
</script>
