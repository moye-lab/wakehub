<template>
  <div class="app-shell min-h-screen" :class="{ 'is-terminal-route': route.name === 'terminal' }">
    <Toast />
    <ConfirmDialog />

    <RouterView v-if="!auth.me" />

    <div v-else class="app-frame">
      <aside class="app-sidebar">
        <RouterLink to="/" class="brand-lockup" :aria-label="t('nav.homePage')">
          <span class="brand-mark"><AppIcon name="logo" :size="22" /></span>
          <span class="brand-copy"><strong>WakeHub</strong></span>
        </RouterLink>

        <nav class="sidebar-nav" :aria-label="t('nav.mainNav')">
          <RouterLink v-for="item in NAV_ITEMS" :key="item.name" :to="item.path" class="nav-link" :class="{ 'nav-link-active': route.name === item.name }">
            <span class="nav-icon" aria-hidden="true"><AppIcon :name="item.icon" :size="18" /></span>
            <span class="nav-label">{{ t(item.labelKey) }}</span>
            <span v-if="item.name === 'agents' && agents.pendingCount() > 0" class="nav-count">{{ agents.pendingCount() }}</span>
          </RouterLink>
        </nav>

        <div class="sidebar-bottom">
          <div class="sidebar-health-card">
            <div class="sidebar-health-top">
              <strong>{{ t('common.selfHosted') }}</strong>
              <span class="health-dot" :class="healthOk ? 'is-online' : serverStatus === null ? 'is-unknown' : 'is-error'"></span>
            </div>
            <div class="sidebar-health-ver">v{{ version ?? '0.4.3' }}</div>
            <div class="sidebar-health-desc">{{ healthOk ? t('common.allSystemsOperational') : (healthText || t('common.checkingService')) }}</div>
          </div>
          <div class="sidebar-user">
            <span class="user-avatar">{{ (auth.me.username || 'U').slice(0, 1).toUpperCase() }}</span>
            <div class="user-meta">
              <span class="user-name">{{ auth.me.username }}</span>
              <small class="user-sub">{{ t('common.selfHosted') }}</small>
            </div>
            <button class="icon-button" :aria-label="t('common.logout')" :title="t('common.logout')" @click="logout"><AppIcon name="logout" :size="16" /></button>
          </div>
        </div>
      </aside>

      <div class="app-main-column">
        <header class="app-topbar">
          <div class="topbar-title-wrap">
            <button class="mobile-menu-trigger" :aria-label="t('nav.openMore')" @click="showMore = true">
              <AppIcon name="menu" :size="20" />
            </button>
            <strong class="mobile-brand-name">WakeHub</strong>
          </div>
          <div class="topbar-actions">
            <span class="topbar-health-pill">
              <span class="health-dot" :class="healthOk ? 'is-online' : serverStatus === null ? 'is-unknown' : 'is-error'"></span>
              <span>{{ healthOk ? t('common.online') : (healthText || t('common.checking')) }}</span>
            </span>
            <button class="topbar-lang-btn hidden md:inline-flex" :aria-label="t('common.switchLanguage')" :title="t('common.switchLanguage')" @click="toggleLocale">{{ currentLocaleLabel }}</button>
            <div class="theme-switch" role="group" :aria-label="t('nav.themeMode')">
              <button :class="{ selected: ui.theme === 'light' }" :aria-label="t('common.themeLight')" :title="t('common.themeLight')" @click="ui.setTheme('light')"><AppIcon name="sun" :size="13" /></button>
              <button :class="{ selected: ui.theme === 'system' }" :aria-label="t('common.themeSystem')" :title="t('common.themeSystem')" @click="ui.setTheme('system')"><AppIcon name="system" :size="13" /></button>
              <button :class="{ selected: ui.theme === 'dark' }" :aria-label="t('common.themeDark')" :title="t('common.themeDark')" @click="ui.setTheme('dark')"><AppIcon name="moon" :size="13" /></button>
            </div>
          </div>
        </header>

        <main class="app-content"><RouterView /></main>
        <footer class="app-footer"><span>WakeHub · Self-Hosted Network Control</span><span v-if="version !== null">v{{ version }}</span><span v-if="uptimeSeconds !== null">{{ t('common.uptimeLabel', { time: formatUptime(uptimeSeconds) }) }}</span></footer>
      </div>
    </div>

    <nav v-if="auth.me" class="mobile-bottom-nav" :aria-label="t('nav.mobileNav')">
      <button v-for="item in MOBILE_NAV" :key="item.name" class="mobile-nav-item relative" :class="{ active: item.name !== 'more' && route.name === item.name }" @click="onMobileNav(item)">
        <span class="relative inline-flex" aria-hidden="true">
          <AppIcon :name="item.icon" :size="20" />
          <span v-if="item.name === 'more' && agents.pendingCount() > 0" class="absolute -right-2 -top-1 flex h-4 min-w-[16px] items-center justify-center rounded-full bg-rose-600 px-1 text-[10px] font-bold leading-none text-white">{{ agents.pendingCount() }}</span>
        </span><small>{{ t(item.labelKey) }}</small>
      </button>
    </nav>

    <div v-if="showMore" class="mobile-drawer-backdrop" @click.self="showMore = false">
      <section class="mobile-more-drawer" role="dialog" aria-modal="true" :aria-label="t('nav.moreNav')">
        <div class="drawer-handle"></div><div class="drawer-heading"><strong>{{ t('nav.moreFeatures') }}</strong><button class="icon-button" :aria-label="t('common.close')" @click="showMore = false">✕</button></div>
        <RouterLink v-for="item in [NAV_ITEMS[4], NAV_ITEMS[5], NAV_ITEMS[6]]" :key="item.name" :to="item.path" class="drawer-link" @click="showMore = false">
          <span><AppIcon :name="item.icon" :size="18" /></span>{{ t(item.labelKey) }}<span v-if="item.name === 'agents' && agents.pendingCount() > 0" class="nav-count">{{ t('common.pendingApproval', { count: agents.pendingCount() }) }}</span><span class="drawer-arrow">›</span>
        </RouterLink>
        <div class="drawer-theme-row"><span>{{ t('common.language') }}</span><select class="input w-auto min-w-[120px]" :value="locale" :aria-label="t('common.language')" @change="onLocaleSelect"><option v-for="l in SUPPORTED_LOCALES" :key="l.code" :value="l.code">{{ l.label }}</option></select></div>
        <div class="drawer-theme-row"><span>{{ t('nav.appearance') }}</span><div class="theme-switch" role="group" :aria-label="t('nav.themeMode')"><button :class="{ selected: ui.theme === 'light' }" :aria-label="t('common.themeLight')" @click="ui.setTheme('light')"><AppIcon name="sun" :size="13" /></button><button :class="{ selected: ui.theme === 'system' }" :aria-label="t('common.themeSystem')" @click="ui.setTheme('system')"><AppIcon name="system" :size="13" /></button><button :class="{ selected: ui.theme === 'dark' }" :aria-label="t('common.themeDark')" @click="ui.setTheme('dark')"><AppIcon name="moon" :size="13" /></button></div></div>
        <button class="drawer-logout" @click="showMore = false; logout()">{{ t('nav.logoutCurrent') }}</button>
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
