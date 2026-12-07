<template>
  <div class="app-shell min-h-screen">
    <Toast />
    <ConfirmDialog />

    <RouterView v-if="!auth.me" />

    <div v-else class="app-frame">
      <aside class="app-sidebar">
        <RouterLink to="/" class="brand-lockup" :aria-label="t('nav.homePage')">
          <span class="brand-mark"><span>⏻</span></span>
          <span class="brand-copy"><strong>WakeHub</strong><small>Network Control Center</small></span>
        </RouterLink>

        <div class="sidebar-section-label">{{ t('nav.workspace') }}</div>
        <nav class="sidebar-nav" :aria-label="t('nav.mainNav')">
          <RouterLink v-for="item in NAV_ITEMS" :key="item.name" :to="item.path" class="nav-link" :class="{ 'nav-link-active': route.name === item.name }">
            <span class="nav-icon" aria-hidden="true">{{ item.icon }}</span>
            <span class="nav-label">{{ t(item.labelKey) }}</span>
            <span v-if="item.name === 'agents' && agents.pendingCount() > 0" class="nav-count">{{ agents.pendingCount() }}</span>
          </RouterLink>
        </nav>

        <div class="sidebar-bottom">
          <div class="sidebar-health">
            <span class="health-dot" :class="healthOk ? 'is-online' : serverStatus === null ? 'is-unknown' : 'is-error'"></span>
            <span><strong>{{ healthText || t('common.checkingService') }}</strong><small>{{ t('common.agentsOnline', { online: agents.onlineCount(), total: agents.items.length }) }}</small></span>
          </div>
          <div class="sidebar-user">
            <span class="user-avatar">{{ (auth.me.username || 'U').slice(0, 1).toUpperCase() }}</span>
            <span class="user-name">{{ auth.me.username }}</span>
            <button class="icon-button" :aria-label="t('common.logout')" :title="t('common.logout')" @click="logout">↗</button>
          </div>
        </div>
      </aside>

      <div class="app-main-column">
        <header class="app-topbar">
          <div class="topbar-title-wrap">
            <span class="mobile-brand-mark"><span>⏻</span></span>
            <strong class="mobile-brand-name">WakeHub</strong>
            <div class="topbar-heading"><span class="eyebrow">WAKEHUB CONTROL CENTER</span><h1>{{ pageTitle }}</h1></div>
          </div>
          <div class="topbar-actions">
            <span class="topbar-health"><span class="health-dot" :class="healthOk ? 'is-online' : serverStatus === null ? 'is-unknown' : 'is-error'"></span>{{ healthText || t('common.checking') }}<span v-if="uptimeSeconds !== null" class="health-uptime">· {{ formatUptime(uptimeSeconds) }}</span></span>
            <span v-if="uptimeSeconds !== null" class="uptime-label">{{ t('common.uptimeLabel', { time: formatUptime(uptimeSeconds) }) }}</span>
            <button class="btn-secondary hidden min-h-[34px] items-center gap-1 px-2.5 text-xs font-semibold md:inline-flex" :aria-label="t('common.switchLanguage')" :title="t('common.switchLanguage')" @click="toggleLocale">🌐 {{ currentLocaleLabel }}</button>
            <div class="theme-switch" role="group" :aria-label="t('nav.themeMode')">
              <button :class="{ selected: ui.theme === 'light' }" :aria-label="t('common.themeLight')" :title="t('common.themeLight')" @click="ui.setTheme('light')">☀</button>
              <button :class="{ selected: ui.theme === 'system' }" :aria-label="t('common.themeSystem')" :title="t('common.themeSystem')" @click="ui.setTheme('system')">◐</button>
              <button :class="{ selected: ui.theme === 'dark' }" :aria-label="t('common.themeDark')" :title="t('common.themeDark')" @click="ui.setTheme('dark')">☾</button>
            </div>
            <div class="topbar-account"><span class="user-avatar">{{ (auth.me.username || 'U').slice(0, 1).toUpperCase() }}</span><span>{{ auth.me.username }}</span></div>
            <button class="mobile-more-trigger" :aria-label="t('nav.openMore')" @click="showMore = true">☰</button>
          </div>
        </header>

        <main class="app-content"><RouterView /></main>
        <footer class="app-footer"><span>WakeHub · Network Wake & Device Management</span><span v-if="version !== null">v{{ version }}</span><span v-if="uptimeSeconds !== null">{{ t('common.serviceRunning') }}</span></footer>
      </div>
    </div>

    <nav v-if="auth.me" class="mobile-bottom-nav" :aria-label="t('nav.mobileNav')">
      <button v-for="item in MOBILE_NAV" :key="item.name" class="mobile-nav-item" :class="{ active: item.name !== 'more' && route.name === item.name }" @click="onMobileNav(item)">
        <span aria-hidden="true">{{ item.icon }}</span><small>{{ t(item.labelKey) }}</small>
      </button>
    </nav>

    <div v-if="showMore" class="mobile-drawer-backdrop" @click.self="showMore = false">
      <section class="mobile-more-drawer" role="dialog" aria-modal="true" :aria-label="t('nav.moreNav')">
        <div class="drawer-handle"></div><div class="drawer-heading"><strong>{{ t('nav.moreFeatures') }}</strong><button class="icon-button" :aria-label="t('common.close')" @click="showMore = false">✕</button></div>
        <RouterLink v-for="item in [NAV_ITEMS[4], NAV_ITEMS[5], NAV_ITEMS[6]]" :key="item.name" :to="item.path" class="drawer-link" @click="showMore = false">
          <span>{{ item.icon }}</span>{{ t(item.labelKey) }}<span v-if="item.name === 'agents' && agents.pendingCount() > 0" class="nav-count">{{ t('common.pendingApproval', { count: agents.pendingCount() }) }}</span><span class="drawer-arrow">›</span>
        </RouterLink>
        <div class="drawer-theme-row"><span>{{ t('common.language') }}</span><select class="input w-auto min-w-[120px]" :value="locale" :aria-label="t('common.language')" @change="onLocaleSelect"><option v-for="l in SUPPORTED_LOCALES" :key="l.code" :value="l.code">{{ l.label }}</option></select></div>
        <div class="drawer-theme-row"><span>{{ t('nav.appearance') }}</span><div class="theme-switch" role="group" :aria-label="t('nav.themeMode')"><button :class="{ selected: ui.theme === 'light' }" :aria-label="t('common.themeLight')" @click="ui.setTheme('light')">☀</button><button :class="{ selected: ui.theme === 'system' }" :aria-label="t('common.themeSystem')" @click="ui.setTheme('system')">◐</button><button :class="{ selected: ui.theme === 'dark' }" :aria-label="t('common.themeDark')" @click="ui.setTheme('dark')">☾</button></div></div>
        <button class="drawer-logout" @click="showMore = false; logout()">{{ t('nav.logoutCurrent') }}</button>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from './api'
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
// v0.3.3 问题 15：健康状态改由 createServerHealth 管理——轮询失败即标异常、
// 丢弃过期 uptime（旧代码 catch 里“保留上次状态”会把宕机的服务端谎报为正常）；
// 恢复后重拉 Agent，刷新在线计数。
const health = createServerHealth(() => api.dashboard(), {
  onRecovered: () => void agents.load().catch(() => undefined),
})
const { serverStatus, dbStatus, uptimeSeconds, version, healthOk, healthText } = health
let serverInfoTimer: ReturnType<typeof setInterval> | null = null
const pageTitle = computed(() => {
  const key = route.value.meta.titleKey as string | undefined
  if (key) return t(key)
  const item = NAV_ITEMS.find((n) => n.name === route.value.name)
  return item ? t(item.labelKey) : 'WakeHub'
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
onMounted(() => { ui.initTheme(); syncDocumentTitle(); auth.bindUnauthorized(() => void router.push({ name: 'login' })) })
watch(locale, syncDocumentTitle)
watch(() => auth.me, (me) => { if (me) { startServerInfoPolling(); void agents.load().catch(() => undefined) } else stopServerInfoPolling() }, { immediate: true })
onUnmounted(stopServerInfoPolling)
</script>
