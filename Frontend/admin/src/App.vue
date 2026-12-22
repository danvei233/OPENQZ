<script setup>
import { useColorMode } from '@vueuse/core'
import {
  Boxes,
  CalendarClock,
  ClipboardList,
  Cpu,
  Download,
  Layers3,
  LayoutDashboard,
  ListChecks,
  ListTree,
  Server,
  Settings,
  Shield,
  ShieldCheck,
  UserCog,
  UsersRound,
} from 'lucide-vue-next'
import { computed, onMounted, provide, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import ThemeButton from './components/ThemeButton.vue'
import Button from './components/ui/Button.vue'
import Dialog from './components/ui/Dialog.vue'
import Input from './components/ui/Input.vue'
import WorkspaceView from './components/WorkspaceView.vue'
import { systemUpdateKey, useSystemUpdate } from './composables/useSystemUpdate.js'
import AdminLayout from './layouts/default.vue'
import { createAdminApi } from './lib/api.js'
import { businessId } from './lib/businessId.mjs'
import { createWorkbench, hostConsoleSection, maxWorkspaceTabs, nodeMonitorLabels, nodeMonitorSection, nodeNetworkSection, sectionLabels } from './workbench.mjs'

const storageKey = 'openqz.admin.session.v1'
const workspaceStorageKey = 'openqz.admin.workspaces.v1'
const token = ref(readToken())
const username = ref(localStorage.getItem('openqz.admin.username') || '管理员')
const loginForm = reactive({ username: '', password: '' })
const loginBusy = ref(false)
const loginError = ref('')
const loginNotice = ref('')
const requestError = ref('')
const workspaceNotice = ref('')
const workspaceOwner = ref('')
const site = reactive({ title: 'OpenQZ', logo: '', background: '' })
const passwordOpen = ref(false)
const passwordBusy = ref(false)
const passwordError = ref('')
const passwordForm = reactive({ oldPassword: '', newPassword: '', confirmPassword: '' })
const bench = reactive(createWorkbench('overview'))
const tabGeneration = reactive({})
const workspaceQueries = new Map()
const manageRequest = ref(null)
const permissions = ref(null)
const router = useRouter()
const route = useRoute()
const colorMode = useColorMode()
const themePreference = colorMode.store

function setInstanceTheme(mode) {
  themePreference.value = mode
}

function readToken() {
  try {
    return localStorage.getItem(storageKey) || ''
  }
  catch { return '' }
}

function clearSession() {
  token.value = ''
  permissions.value = null
  workspaceOwner.value = ''
  workspaceNotice.value = ''
  bench.closeAll()
  workspaceQueries.clear()
  for (const key of Object.keys(tabGeneration))
    delete tabGeneration[key]
  try {
    localStorage.removeItem(storageKey)
  }
  catch {}
  try {
    sessionStorage.removeItem(workspaceStorageKey)
  }
  catch {}
  requestError.value = '登录已失效，请重新登录。'
}

const api = createAdminApi({
  getToken: () => token.value,
  onExpired: clearSession,
})
const updates = useSystemUpdate(api, permissions)
provide(systemUpdateKey, updates)

const sections = [
  { key: 'overview', label: '控制台', icon: LayoutDashboard, group: '概览' },
  { key: 'instances', label: '云主机', icon: Boxes, group: '资源管理' },
  { key: 'nodes', label: '节点', icon: Server, group: '基础设施' },
  { key: 'certificates', label: 'HTTPS 证书', icon: ShieldCheck, group: '基础设施' },
  { key: 'areas', label: '地区', icon: Layers3, group: '资源目录' },
  { key: 'lines', label: '线路', icon: Layers3, group: '资源目录' },
  { key: 'ip-pools', label: 'IP 池', icon: Layers3, group: '资源目录' },
  { key: 'public-ips', label: '公网 IP', icon: Layers3, group: '资源目录' },
  { key: 'private-ips', label: '私网 IP', icon: Layers3, group: '资源目录' },
  { key: 'nat-ips', label: 'NAT IP', icon: Layers3, group: '资源目录' },
  { key: 'images', label: '系统镜像（轻舟）', icon: Layers3, group: '基础设施' },
  { key: 'products', label: '套餐管理', icon: Boxes, group: '基础设施' },
  { key: 'customers', label: '客户', icon: UsersRound, group: '基础设施' },
  { key: 'expiry', label: '到期策略', icon: CalendarClock, group: '运营' },
  { key: 'tasks', label: '任务中心', icon: ListChecks, group: '运营' },
  { key: 'admins', label: '管理员', icon: UserCog, group: '系统管理' },
  { key: 'roles', label: '权限组', icon: Shield, group: '系统管理' },
  { key: 'permissions', label: '权限目录', icon: ListTree, group: '系统管理' },
  { key: 'audit-logs', label: '操作日志', icon: ClipboardList, group: '系统管理' },
  { key: 'site-settings', label: '站点设置', icon: Settings, group: '系统管理' },
  { key: 'system-update', label: '系统更新', icon: Download, group: '系统管理' },
]
function sectionPermission(section) {
  if (section === 'overview')
    return ''
  if (section === 'instance')
    return 'instances.read'
  if (section === hostConsoleSection)
    return 'nodes.write'
  if (section === 'certificates' || Object.hasOwn(nodeMonitorLabels, section))
    return 'nodes.read'
  if (section === 'permissions')
    return 'roles.read'
  if (['areas', 'lines', 'ip-pools', 'public-ips', 'private-ips', 'nat-ips', 'images', 'products'].includes(section))
    return 'resources.read'
  if (['site-settings', 'expiry', 'system-update'].includes(section))
    return 'settings.read'
  return `${section}.read`
}
function sectionAllowed(section) {
  const required = sectionPermission(section)
  return !required || permissions.value?.includes(required)
}
const navigation = computed(() => sections.filter(item => sectionAllowed(item.key)))
const currentTab = computed(() => bench.tabs.find(tab => tab.key === bench.activeKey))

watch(token, async (value) => {
  permissions.value = null
  if (!value)
    return
  try {
    const [me] = await Promise.all([api.me(), router.isReady()])
    if (token.value !== value)
      return
    permissions.value = me.effectivePermissions || []
    workspaceOwner.value = me.username || ''
    let saved
    try {
      saved = JSON.parse(sessionStorage.getItem(workspaceStorageKey) || 'null')
    }
    catch {}
    bench.restore(saved, workspaceOwner.value, sectionAllowed)
    if (route.redirectedFrom?.path === '/' && bench.activeKey !== 'overview')
      navigateToTab(currentTab.value, 'replace')
    else syncRoute()
  }
  catch (error) {
    if (token.value === value)
      requestError.value = error.message
  }
}, { immediate: true })

async function refreshSite() {
  try {
    const response = await fetch('/api/v1/site')
    if (!response.ok)
      return
    Object.assign(site, await response.json())
    document.title = site.title || 'OpenQZ'
  }
  catch {}
}
onMounted(refreshSite)

watch([workspaceOwner, () => bench.activeKey, () => bench.tabs], () => {
  if (!workspaceOwner.value)
    return
  try {
    sessionStorage.setItem(workspaceStorageKey, JSON.stringify({
      owner: workspaceOwner.value,
      activeKey: bench.activeKey,
      tabs: bench.tabs,
    }))
  }
  catch {}
}, { deep: true })

function syncRoute() {
  const section = route.meta.section
  if (!permissions.value || !section)
    return
  if (!sectionAllowed(section)) {
    navigateToTab(currentTab.value, 'replace')
    return
  }
  let tab
  if (section === 'instance' || section === hostConsoleSection || Object.hasOwn(nodeMonitorLabels, section)) {
    const id = businessId(route.params.id)
    if (!id) {
      navigateToTab(currentTab.value, 'replace')
      return
    }
    if (route.params.id !== String(id)) {
      router.replace({ name: section, params: { id: String(id) } })
      return
    }
    const existing = bench.tabs.find(tab => tab.key === `${section}:${id}`)
    if (existing) {
      bench.activate(existing.key)
      tab = existing
    }
    else if (section === 'instance') {
      tab = bench.openInstance(id)
    }
    else if (section === hostConsoleSection) {
      tab = bench.openHostConsole(id)
    }
    else {
      tab = bench.openNodeMonitor(id, undefined, section)
    }
  }
  else if (Object.hasOwn(sectionLabels, section)) {
    tab = bench.openSection(section)
    if (tab)
      workspaceQueries.set(tab.key, { ...route.query })
  }
  if (!tab) {
    showTabLimit()
    navigateToTab(currentTab.value, 'replace')
  }
}
watch(() => route.fullPath, syncRoute)

function navigateToTab(tab, method = 'push', query) {
  if (tab.section === 'instance')
    return router[method]({ name: 'instance', params: { id: String(tab.instanceId) } })
  if (tab.section === hostConsoleSection)
    return router[method]({ name: hostConsoleSection, params: { id: String(tab.hostId) } })
  if (Object.hasOwn(nodeMonitorLabels, tab.section))
    return router[method]({ name: tab.section, params: { id: String(tab.nodeId) } })
  return router[method]({ name: tab.section, query: query ?? workspaceQueries.get(tab.key) })
}

async function signIn() {
  if (loginBusy.value)
    return
  loginBusy.value = true
  loginError.value = ''
  try {
    const response = await api.login({ username: loginForm.username.trim(), password: loginForm.password })
    if (!response?.token)
      throw new Error('管理服务没有返回有效会话。')
    token.value = response.token
    username.value = loginForm.username.trim()
    try {
      localStorage.setItem(storageKey, response.token)
      localStorage.setItem('openqz.admin.username', username.value)
    }
    catch {}
    loginForm.password = ''
    requestError.value = ''
  }
  catch (error) {
    loginError.value = error.message
  }
  finally {
    loginBusy.value = false
  }
}

function openPasswordDialog() {
  Object.assign(passwordForm, { oldPassword: '', newPassword: '', confirmPassword: '' })
  passwordError.value = ''
  passwordOpen.value = true
}

async function changePassword() {
  if (passwordForm.newPassword !== passwordForm.confirmPassword) {
    passwordError.value = '两次输入的新密码不一致。'
    return
  }
  passwordBusy.value = true
  passwordError.value = ''
  try {
    await api.changeOwnPassword({ oldPassword: passwordForm.oldPassword, newPassword: passwordForm.newPassword })
    Object.assign(passwordForm, { oldPassword: '', newPassword: '', confirmPassword: '' })
    passwordOpen.value = false
    clearSession()
    requestError.value = ''
    loginNotice.value = '密码已更新，请重新登录。'
  }
  catch (error) {
    passwordError.value = error.message
  }
  finally {
    passwordBusy.value = false
  }
}

async function signOut() {
  const oldToken = token.value
  clearSession()
  requestError.value = ''
  if (oldToken) {
    try {
      await fetch('/api/v1/admin/logout', { method: 'POST', headers: { Authorization: `Bearer ${oldToken}` } })
    }
    catch {}
  }
}

function openSection(key, query) {
  if (sectionAllowed(key))
    return openTab(bench.openSection(key), query)
}

function openNodeMonitor(id, name, section = nodeMonitorSection) {
  if (sectionAllowed(section))
    return openTab(bench.openNodeMonitor(id, name, section))
}

function hostRenamed(id, name) {
  const tab = bench.tabs.find(item => item.section === hostConsoleSection && String(item.hostId) === String(id))
  if (tab)
    tab.title = `${name} · 控制台`
}

function openHostConsole(id, name) {
  if (sectionAllowed(hostConsoleSection))
    return openTab(bench.openHostConsole(id, name))
}

async function openInstance(id, name, options = {}) {
  if (!sectionAllowed('instance'))
    return
  const tab = bench.openInstance(id, name)
  await openTab(tab)
  if (tab && bench.activeKey === tab.key)
    manageRequest.value = { key: tab.key, open: Boolean(options.manage) }
}

function showTabLimit() {
  workspaceNotice.value = `已打开 ${maxWorkspaceTabs} 个标签页。请关闭一个标签页后再打开新页面。`
}

async function openTab(tab, query) {
  if (!tab) {
    showTabLimit()
    return
  }
  requestError.value = ''
  workspaceNotice.value = ''
  await navigateToTab(tab, 'push', query)
}

function activateTab(key) {
  const tab = bench.tabs.find(item => item.key === key)
  if (tab)
    openTab(tab)
}

function reorderTab(key, targetKey) {
  bench.moveTab(key, targetKey)
}

function closeTab(key) {
  if (bench.tabs[0]?.key === key)
    return
  const wasActive = bench.activeKey === key
  bench.close(key)
  workspaceQueries.delete(key)
  delete tabGeneration[key]
  workspaceNotice.value = ''
  if (wasActive)
    navigateToTab(currentTab.value)
}

function closeOtherTabs() {
  bench.closeOthers()
  cleanClosedTabs()
}

function closeAllTabs() {
  bench.closeAll()
  cleanClosedTabs()
  navigateToTab(currentTab.value)
}

function cleanClosedTabs() {
  for (const key of workspaceQueries.keys()) {
    if (!bench.tabs.some(tab => tab.key === key))
      workspaceQueries.delete(key)
  }
  for (const key of Object.keys(tabGeneration)) {
    if (!bench.tabs.some(tab => tab.key === key))
      delete tabGeneration[key]
  }
  workspaceNotice.value = ''
}

function refreshTab() {
  const key = bench.activeKey
  tabGeneration[key] = (tabGeneration[key] || 0) + 1
}

function manageInstance() {
  manageRequest.value = { key: bench.activeKey }
}
</script>

<template>
  <main v-if="!token" class="login-shell" :style="site.background ? { backgroundImage: `url(${JSON.stringify(site.background)})`, backgroundSize: 'cover', backgroundPosition: 'center' } : undefined">
    <ThemeButton v-model="themePreference" class="login-theme-button" />
    <section class="login-card">
      <div class="brand-lockup">
        <div class="brand-mark">
          <img v-if="site.logo" :src="site.logo" alt="" class="h-full w-full object-contain"><Cpu v-else />
        </div>
        <h1>{{ site.title }}</h1>
      </div>
      <form class="login-form" @submit.prevent="signIn">
        <Input v-model="loginForm.username" aria-label="管理员账号" autocomplete="username" required autofocus placeholder="账号" />
        <Input v-model="loginForm.password" aria-label="密码" type="password" autocomplete="current-password" required placeholder="密码" />
        <div v-if="loginError || requestError" class="login-error" role="alert">
          {{ loginError || requestError }}
        </div>
        <p v-if="loginNotice" role="status">
          {{ loginNotice }}
        </p>
        <Button type="submit" :disabled="loginBusy">
          {{ loginBusy ? '正在登录…' : '登录' }}
        </Button>
      </form>
    </section>
  </main>

  <AdminLayout
    v-else v-model:color-mode="themePreference" :navigation="navigation" :current-tab="currentTab"
    :tabs="bench.tabs" :active-key="bench.activeKey" :username="username" :request-error="requestError" :workspace-notice="workspaceNotice"
    :site="site" :update-status="updates.status.value"
    @open-section="openSection" @activate="activateTab" @close-tab="closeTab" @reorder-tab="reorderTab"
    @refresh-tab="refreshTab" @close-other-tabs="closeOtherTabs" @close-all-tabs="closeAllTabs"
    @manage-instance="manageInstance" @sign-out="signOut" @change-password="openPasswordDialog" @clear-error="requestError = ''" @clear-workspace-notice="workspaceNotice = ''"
  >
    <p v-if="permissions === null" class="page-scroll" role="status">
      {{ requestError ? '账号权限加载失败，请刷新页面重试。' : '正在读取账号权限…' }}
    </p>
    <WorkspaceView
      v-else :api="api" :tabs="bench.tabs" :generations="tabGeneration" :mode="colorMode"
      :permissions="permissions" :manage-request="manageRequest"
      @open-instance="openInstance" @open-section="openSection"
      @open-node-monitor="openNodeMonitor" @open-node-network-monitor="(id, name) => openNodeMonitor(id, name, nodeNetworkSection)"
      @open-host-console="openHostConsole"
      @host-renamed="hostRenamed"
      @site-updated="refreshSite"
      @theme-change="setInstanceTheme"
    />
  </AdminLayout>
  <Dialog v-model:open="passwordOpen" title="修改管理员密码" :busy="passwordBusy" compact>
    <form class="dialog-form" @submit.prevent="changePassword">
      <label class="field">当前密码<Input v-model="passwordForm.oldPassword" type="password" required autocomplete="current-password" /></label>
      <label class="field">新密码<Input v-model="passwordForm.newPassword" type="password" required minlength="8" maxlength="72" autocomplete="new-password" /></label>
      <label class="field">确认新密码<Input v-model="passwordForm.confirmPassword" type="password" required minlength="8" maxlength="72" autocomplete="new-password" /></label>
      <div v-if="passwordError" role="alert" class="text-destructive">
        {{ passwordError }}
      </div>
      <div class="flex justify-end gap-2">
        <Button variant="outline" :disabled="passwordBusy" @click="passwordOpen = false">
          取消
        </Button><Button type="submit" :disabled="passwordBusy">
          保存密码
        </Button>
      </div>
    </form>
  </Dialog>
</template>
