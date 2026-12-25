import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { t } from '../locales'
import { useAuthStore } from '../stores/auth'

const routes: RouteRecordRaw[] = [
  { path: '/login', name: 'login', component: () => import('../views/LoginView.vue'), meta: { public: true, titleKey: 'nav.login' } },
  { path: '/', name: 'dashboard', component: () => import('../views/DashboardView.vue'), meta: { titleKey: 'nav.dashboard' } },
  { path: '/devices', name: 'devices', component: () => import('../views/DevicesView.vue'), meta: { titleKey: 'nav.devices' } },
  { path: '/devices/:id/terminal', name: 'terminal', component: () => import('../views/TerminalView.vue'), meta: { titleKey: 'nav.terminal' } },
  { path: '/agents', name: 'agents', component: () => import('../views/AgentsView.vue'), meta: { titleKey: 'nav.agents' } },
  { path: '/tasks', name: 'tasks', component: () => import('../views/TasksView.vue'), meta: { titleKey: 'nav.tasks' } },
  { path: '/scan', name: 'scan', component: () => import('../views/ScanView.vue'), meta: { titleKey: 'nav.scan' } },
  { path: '/logs', name: 'logs', component: () => import('../views/LogsView.vue'), meta: { titleKey: 'nav.logs' } },
  { path: '/settings', name: 'settings', component: () => import('../views/SettingsView.vue'), meta: { titleKey: 'nav.settings' } },
  { path: '/:pathMatch(.*)*', redirect: '/' },
]

export const router = createRouter({
  history: createWebHistory(),
  routes,
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (to.meta.public) return true
  if (!auth.checked) await auth.restore()
  if (!auth.me) {
    const query = to.fullPath && to.fullPath !== '/' && to.name !== 'login' ? { redirect: to.fullPath } : undefined
    return { name: 'login', query }
  }
  return true
})

router.afterEach((to) => {
  const key = to.meta.titleKey as string | undefined
  document.title = key ? `${t(key)} - WakeHub` : 'WakeHub'
})

export const NAV_ITEMS = [
  { name: 'dashboard', labelKey: 'nav.dashboard', icon: 'dashboard', path: '/' },
  { name: 'devices', labelKey: 'nav.devices', icon: 'devices', path: '/devices' },
  { name: 'scan', labelKey: 'nav.scan', icon: 'scan', path: '/scan' },
  { name: 'tasks', labelKey: 'nav.tasks', icon: 'tasks', path: '/tasks' },
  { name: 'agents', labelKey: 'nav.agents', icon: 'agents', path: '/agents' },
  { name: 'logs', labelKey: 'nav.logs', icon: 'logs', path: '/logs' },
  { name: 'settings', labelKey: 'nav.settings', icon: 'settings', path: '/settings' },
] as const

/** 移动端底部导航只放 5 项，其余收进“更多”。 */
export const MOBILE_NAV = [
  NAV_ITEMS[0],
  NAV_ITEMS[1],
  NAV_ITEMS[2],
  NAV_ITEMS[3],
  { name: 'more', labelKey: 'nav.more', icon: 'more', path: '' },
] as const
