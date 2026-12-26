<template>
  <div class="app-shell" :class="{ 'is-terminal-route': route.name === 'terminal' }">
    <Toast />
    <ConfirmDialog />

    <RouterView v-if="!auth.me" />

    <div v-else class="app-frame">
      <aside class="app-sidebar">
        <RouterLink to="/" class="brand" :aria-label="t('nav.homePage')">
          <img class="brand-mark" src="/icons/mark-128.png" width="34" height="34" alt="" />
          <span>Wake<em>Hub</em></span>
        </RouterLink>

        <nav :aria-label="t('nav.mainNav')">
          <div v-for="(group, i) in NAV_GROUPS" :key="i" class="nav-group">
            <RouterLink v-for="item in group" :key="item.name" :to="item.path" class="nav-link" :class="{ 'is-current': route.name === item.name }">
              <AppIcon :name="item.icon" :size="18" />
              <span>{{ t(item.labelKey) }}</span>
              <span v-if="item.name === 'agents' && agents.pendingCount() > 0" class="count-pill">{{ agents.pendingCount() }}</span>
            </RouterLink>
          </div>
        </nav>

        <div class="sidebar-foot">
          <div class="sidebar-health">
            <span class="health-dot" :class="healthOk ? 'is-online' : serverStatus === null ? 'is-unknown' : 'is-error'"></span>
            <div>
              <div>{{ healthOk ? t('common.serviceRunning') : (healthText || t('common.checkingService')) }}</div>
              <div class="subtle">v{{ version ?? '—' }}</div>
              <div v-if="uptimeSeconds !== null" class="subtle">{{ t('common.uptimeLabel', { time: formatUptime(uptimeSeconds) }) }}</div>
            </div>
          </div>
          <div class="sidebar-tools">
            <div class="segmented" role="group" :aria-label="t('nav.themeMode')">
              <button type="button" :class="{ selected: ui.theme === 'light' }" :aria-label="t('common.themeLight')" :title="t('common.themeLight')" @click="ui.setTheme('light')"><AppIcon name="sun" :size="14" /></button>
              <button type="button" :class="{ selected: ui.theme === 'system' }" :aria-label="t('common.themeSystem')" :title="t('common.themeSystem')" @click="ui.setTheme('system')"><AppIcon name="system" :size="14" /></button>
              <button type="button" :class="{ selected: ui.theme === 'dark' }" :aria-label="t('common.themeDark')" :title="t('common.themeDark')" @click="ui.setTheme('dark')"><AppIcon name="moon" :size="14" /></button>
            </div>
            <button type="button" class="btn-ghost" :aria-label="t('common.switchLanguage')" :title="t('common.switchLanguage')" @click="toggleLocale">{{ currentLocaleLabel }}</button>
          </div>
          <div class="sidebar-user">
            <strong>{{ auth.me.username }}</strong>
            <button type="button" class="icon-btn" :aria-label="t('common.logout')" :title="t('common.logout')" @click="logout"><AppIcon name="logout" :size="17" /></button>
          </div>
        </div>
      </aside>

      <div class="app-main-column">
        <header class="app-topbar">
          <div class="topbar-title">
            <img class="brand-mark" src="/icons/mark-128.png" width="30" height="30" alt="" />
            <h1>{{ pageTitle }}</h1>
          </div>
          <span class="topbar-health">
            <span class="health-dot" :class="healthOk ? 'is-online' : serverStatus === null ? 'is-unknown' : 'is-error'"></span>
            <span class="truncate-line">{{ healthOk ? t('common.serviceOk') : (healthText || t('common.checking')) }}</span>
          </span>
        </header>

        <main class="app-content"><RouterView /></main>
      </div>
    </div>

    <nav v-if="auth.me" class="mobile-bottom-nav" :aria-label="t('nav.mobileNav')">
      <button v-for="item in MOBILE_NAV" :key="item.name" type="button" class="mobile-nav-item" :class="{ active: item.name === 'more' ? MORE_NAMES.includes(String(route.name)) : route.name === item.name }" @click="onMobileNav(item)">
        <AppIcon :name="item.icon" :size="20" />
        <span>{{ t(item.labelKey) }}</span>
        <span v-if="item.name === 'more' && agents.pendingCount() > 0" class="count-pill">{{ agents.pendingCount() }}</span>
      </button>
    </nav>

    <div v-if="showMore" class="modal-backdrop" @click.self="showMore = false">
      <section class="modal" role="dialog" aria-modal="true" :aria-label="t('nav.moreNav')">
        <div class="modal-head">
          <h2>{{ t('nav.moreFeatures') }}</h2>
          <button type="button" class="icon-btn" :aria-label="t('common.close')" @click="showMore = false">✕</button>
        </div>
        <div class="sheet-actions">
          <RouterLink v-for="item in [NAV_ITEMS[4], NAV_ITEMS[5], NAV_ITEMS[6]]" :key="item.name" :to="item.path" class="sheet-row" @click="showMore = false">
            <AppIcon :name="item.icon" :size="18" />
            <span>{{ t(item.labelKey) }}</span>
            <span v-if="item.name === 'agents' && agents.pendingCount() > 0" class="count-pill">{{ agents.pendingCount() }}</span>
          </RouterLink>
        </div>
        <div class="modal-body">
          <div class="split">
            <span class="label">{{ t('common.language') }}</span>
            <select class="input w-auto" :value="locale" :aria-label="t('common.language')" @change="onLocaleSelect"><option v-for="l in SUPPORTED_LOCALES" :key="l.code" :value="l.code">{{ l.label }}</option></select>
          </div>
          <div class="split">
            <span class="label">{{ t('nav.appearance') }}</span>
            <div class="segmented" role="group" :aria-label="t('nav.themeMode')">
              <button type="button" :class="{ selected: ui.theme === 'light' }" @click="ui.setTheme('light')">{{ t('common.themeLight') }}</button>
              <button type="button" :class="{ selected: ui.theme === 'system' }" @click="ui.setTheme('system')">{{ t('common.themeSystem') }}</button>
              <button type="button" :class="{ selected: ui.theme === 'dark' }" @click="ui.setTheme('dark')">{{ t('common.themeDark') }}</button>
            </div>
          </div>
          <button type="button" class="btn-danger-subtle" @click="showMore = false; logout()">{{ t('nav.logoutCurrent') }}</button>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from './api'
import AppIcon from './components/AppIcon.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import Toast from './components/Toast.vue'
import { locale, setLocale, SUPPORTED_LOCALES, t, type Locale } from './locales'
import { MOBILE_NAV, NAV_ITEMS } from './router'
import { useAgentsStore } from './stores/agents'
import { useAuthStore } from './stores/auth'
import { useUiStore } from './stores/ui'
import { formatUptime } from './utils/format'
import { createServerHealth } from './utils/serverHealth'

const auth = useAuthStore()
const agents = useAgentsStore()
const ui = useUiStore()
const router = useRouter()
const route = router.currentRoute
const showMore = ref(false)
const health = createServerHealth(() => api.dashboard(), {
  onRecovered: () => void agents.load().catch(() => undefined),
})
const { serverStatus, uptimeSeconds, version, healthOk, healthText } = health
let serverInfoTimer: ReturnType<typeof setInterval> | null = null
const NAV_GROUPS = [
  [NAV_ITEMS[0], NAV_ITEMS[1]],
  [NAV_ITEMS[2], NAV_ITEMS[3]],
  [NAV_ITEMS[4], NAV_ITEMS[5], NAV_ITEMS[6]],
]
const MORE_NAMES: string[] = ['agents', 'logs', 'settings']
const pageTitle = computed(() => {
  const key = route.value.meta.titleKey as string | undefined
  return key ? t(key) : 'WakeHub'
})
const currentLocaleLabel = computed(() => SUPPORTED_LOCALES.find((l) => l.code === locale.value)?.label ?? locale.value)
function toggleLocale() { setLocale(locale.value === 'zh-CN' ? 'en-US' : 'zh-CN') }
function onLocaleSelect(event: Event) { setLocale((event.target as HTMLSelectElement).value as Locale) }
function syncDocumentTitle() {
  const key = route.value.meta.titleKey as string | undefined
  document.title = key ? `${t(key)} - WakeHub` : 'WakeHub'
}

function loadServerInfo() {
  return health.loadServerInfo()
}
function stopServerInfoPolling() { if (serverInfoTimer !== null) clearInterval(serverInfoTimer); serverInfoTimer = null; health.reset() }
function startServerInfoPolling() { stopServerInfoPolling(); void loadServerInfo(); serverInfoTimer = setInterval(() => void loadServerInfo(), 60000) }
function onMobileNav(item: { name: string; path: string }) { if (item.name === 'more') { showMore.value = true; return }; void router.push(item.path) }
async function logout() { const ok = await ui.confirm({ title: t('common.logout'), message: t('common.confirmLogout'), confirmLabel: t('common.logout') }); if (ok) await auth.logout() }
function onGlobalKeydown(e: KeyboardEvent) { if (e.key === 'Escape' && showMore.value) showMore.value = false }
onMounted(() => {
  ui.initTheme()
  syncDocumentTitle()
  window.addEventListener('keydown', onGlobalKeydown)
  auth.bindUnauthorized(() => {
    const cur = router.currentRoute.value
    const query = cur.fullPath && cur.fullPath !== '/' && cur.name !== 'login' ? { redirect: cur.fullPath } : undefined
    void router.push({ name: 'login', query })
  })
})
watch(locale, syncDocumentTitle)
watch(() => auth.me, (me) => { if (me) { startServerInfoPolling(); void agents.load().catch(() => undefined) } else stopServerInfoPolling() }, { immediate: true })
onUnmounted(() => { stopServerInfoPolling(); window.removeEventListener('keydown', onGlobalKeydown) })
</script>
