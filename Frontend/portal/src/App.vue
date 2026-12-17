<template>
  <div class="portal-root" :data-mmui-theme="state.session ? consoleMode : undefined">
    <div v-if="!ready" class="portal-loading">
      <a-spin size="large" />
    </div>

    <a-config-provider v-else-if="state.session" :theme="consoleTheme">
      <main v-if="state.selectedId">
        <MmuiConsole :key="state.selectedId" :portal-adapter="selectedAdapter" />
      </main>
      <InstancePicker
        v-else-if="state.session.mode === 'customer'"
        :instances="state.instances"
        :username="state.session.username"
        :loading="state.listLoading"
        :error="state.error"
        @select="selectInstance"
        @reload="portal.loadInstances()"
        @logout="signOut"
      />
      <div v-else-if="state.listLoading" class="portal-loading"><a-spin size="large" /></div>
      <main v-else class="portal-empty-state">
        <a-result
          status="warning"
          title="暂时无法打开云主机"
          :sub-title="state.error || '请刷新实例，或联系管理员确认主机状态。'"
        >
          <template #extra>
            <a-button type="primary" :loading="state.listLoading" @click="portal.loadInstances()">
              刷新实例
            </a-button>
            <a-button @click="signOut">退出</a-button>
          </template>
        </a-result>
      </main>

      <a-drawer
        v-model:open="tasksOpen"
        title="任务记录"
        placement="right"
        width="min(480px, 100vw)"
      >
        <div class="task-drawer-toolbar">
          <span>{{ state.instance?.name }} 的最近任务</span>
          <a-button size="small" :loading="tasksLoading" @click="refreshTaskList(false)">
            刷新
          </a-button>
        </div>
        <a-empty v-if="!tasksLoading && !portalTasks.length" description="暂无任务记录" />
        <a-list v-else :data-source="portalTasks" :loading="tasksLoading">
          <template #renderItem="{ item }">
            <a-list-item>
              <template #actions>
                <a-tag :color="taskColor(item.state)">{{ taskStateLabel(item.state) }}</a-tag>
              </template>
              <a-list-item-meta
                :title="taskActionLabel(item.action)"
                :description="`${instanceName(item.instanceId)} · ${formatDate(item.updatedAt || item.createdAt)}`"
              />
              <div v-if="item.message" class="task-message">{{ displayNodeTaskMessage(item.message, item.state) }}</div>
            </a-list-item>
          </template>
        </a-list>
      </a-drawer>
    </a-config-provider>

    <MmuiLogin v-else :sign-in="signIn" :register="register" :busy="state.signingIn" :error="state.error" :site="site" />
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, provide, reactive, ref } from 'vue'
import InstancePicker from './InstancePicker.vue'
import { sameOpenQzId } from './openqz-id.mjs'
import MmuiConsole from './mmui/App.vue'
import { useThemeMode } from './mmui/composables/useThemeMode.js'
import { mmuiThemeModes } from './mmui/theme/antdTheme.js'
import MmuiLogin from './mmui-login/views/HomeView.vue'
import { createPortalApi, createPortalSession } from './portal.mjs'
import { createOpenQzAdapter, displayNodeTaskMessage, openqzSelectedInstanceKey } from './mmui/api/adapters/openqzAdapter'

const state = reactive({})
const site = reactive({ title: 'OpenQZ', logo: '', background: '' })
const api = createPortalApi()
const portal = createPortalSession(state, api, window.localStorage, { dashboardOwnsDetails: true })
const { mode: consoleMode, initThemeMode } = useThemeMode()
const stopTheme = initThemeMode()
const consoleTheme = computed(() => mmuiThemeModes[consoleMode.value].antdTheme)
provide('mmui:signOut', signOut)
const ready = ref(false)
const tasksOpen = ref(false)
const tasksLoading = ref(false)
const portalTasks = ref([])
let taskPollTimer = 0
const pendingTaskCount = computed(() => portalTasks.value.filter((task) => ['pending', 'running'].includes(task.state)).length)
provide('mmui:portalActions', {
  canSwitch: computed(() => state.session?.mode === 'customer'),
  showInstances, openTaskHistory, pendingTaskCount,
})
const selectedAdapter = computed(() => {
  const id = state.selectedId
  const token = state.session?.token
  return createOpenQzAdapter({
    getInstanceId: () => id,
    getSession: () => state.session?.token === token && state.selectedId === id ? state.session : null,
    onExpired: () => portal.signOut('登录已失效，请重新登录。'),
  })
})

onMounted(async () => {
  const ticket = new URLSearchParams(window.location.hash.slice(1)).get('lightboat')
  if (ticket !== null) window.history.replaceState(null, '', window.location.pathname + window.location.search)
  loadSiteSettings()
  if (ticket !== null) {
    try {
      const response = await fetch('/api/v1/portal/lightboat', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ticket }),
      })
      if (!response.ok) throw new Error()
      const { token, name, id, vnc } = await response.json()
      if (!token || !name || !id) throw new Error()
      window.localStorage.setItem('openqz.portal.session.v1', JSON.stringify({ token, username: name, instanceName: name, mode: 'instance' }))
      window.localStorage.setItem(openqzSelectedInstanceKey, id)
      if (vnc) {
        window.location.replace(`/openqz-vnc.html#${encodeURIComponent(id)}`)
        return
      }
      await portal.restore(id)
    } catch {
      state.error = '控制台链接已失效或暂时无法连接，请从财务面板重新打开。'
    }
  } else {
    await portal.restore(window.localStorage.getItem(openqzSelectedInstanceKey))
  }
  ready.value = true
  await refreshTaskList()
  taskPollTimer = window.setInterval(() => refreshTaskList(false), 6000)
})

onBeforeUnmount(() => {
  stopTheme()
  window.clearInterval(taskPollTimer)
})

async function loadSiteSettings() {
  try {
    const response = await fetch('/api/v1/site')
    if (!response.ok) return
    const settings = await response.json()
    Object.assign(site, settings)
    document.title = settings.title || 'OpenQZ'
    for (const name of ['description', 'keywords']) {
      let element = document.querySelector(`meta[name="${name}"]`)
      if (!element) {
        element = document.createElement('meta')
        element.setAttribute('name', name)
        document.head.appendChild(element)
      }
      element.setAttribute('content', settings[name] || '')
    }
  } catch {
    // Keep the default branding when the service is unavailable.
  }
}

async function signIn(credentials) {
  await portal.signIn(credentials)
  if (state.selectedId) window.localStorage.setItem(openqzSelectedInstanceKey, state.selectedId)
  else window.localStorage.removeItem(openqzSelectedInstanceKey)
  await refreshTaskList()
}

async function register(account) {
  await portal.register(account)
  window.localStorage.removeItem(openqzSelectedInstanceKey)
}

function showInstances() {
  if (state.session?.mode !== 'customer') return
  tasksOpen.value = false
  portalTasks.value = []
  portal.clearSelection()
  window.localStorage.removeItem(openqzSelectedInstanceKey)
  window.scrollTo(0, 0)
  portal.loadInstances()
}

async function selectInstance(id) {
  if (state.listLoading) return
  await portal.select(id)
  if (state.selectedId !== id) return
  window.localStorage.setItem(openqzSelectedInstanceKey, id)
  window.scrollTo(0, 0)
  await refreshTaskList()
}

function signOut() {
  const token = state.session?.token
  portal.signOut()
  portalTasks.value = []
  tasksOpen.value = false
  window.localStorage.removeItem(openqzSelectedInstanceKey)
  if (token) api.logout(token).catch(() => {})
}

let taskRequest = 0
async function refreshTaskList(showLoading = true) {
  const requestId = ++taskRequest
  if (!state.session || !state.selectedId) {
    portalTasks.value = []
    tasksLoading.value = false
    return
  }
  const { token } = state.session
  const id = state.selectedId
  if (showLoading) tasksLoading.value = true
  try {
    const tasks = await api.tasks(token, id)
    if (requestId === taskRequest && state.session?.token === token && state.selectedId === id) portalTasks.value = tasks ?? []
  } catch (error) {
    if (requestId === taskRequest && state.session?.token === token && error.status === 401) portal.signOut('登录已失效，请重新登录。')
  } finally {
    if (requestId === taskRequest) tasksLoading.value = false
  }
}

function openTaskHistory() {
  tasksOpen.value = true
  refreshTaskList()
}

function taskActionLabel(action) {
  return ({
    create: '开通云主机',
    start: '启动云主机',
    stop: '关闭云主机',
    restart: '重启云主机',
    poweroff: '强制断电',
    reinstall: '重装系统',
    recreate: '重建云主机',
    update: '修改实例配置',
    delete: '删除云主机',
    lock: '锁定云主机',
    unlock: '解锁云主机',
    migrate: '跨节点迁移',
    reset_network: '重置网络',
    ip_add: '分配 IP',
    ip_remove: '移除 IP',
    ip_primary: '设置主 IP',
    rule_add: '添加网络规则',
    rule_remove: '删除网络规则',
    rule_reapply: '重新下发网络规则',
    create_snapshot: '创建快照',
    restore_snapshot: '恢复快照',
    remove_snapshot: '删除快照',
    create_backup: '创建备份',
    restore_backup: '恢复备份',
    remove_backup: '删除备份',
    password: '修改系统密码',
    'panel-password': '修改面板密码',
    'sync-time': '设置时间同步',
    'guest-grow-root': '扩展系统分区',
    'guest-failover-set': '设置网络灾备',
    'iso-mount': '挂载或卸载 ISO',
    'boot-order': '修改启动方式',
  })[action] || action || '实例操作'
}

function taskStateLabel(status) {
  return ({ pending: '排队中', running: '处理中', succeeded: '已完成', failed: '失败', unknown: '状态未更新' })[status] || '状态未知'
}

function taskColor(status) {
  return ({ pending: 'blue', running: 'processing', succeeded: 'green', failed: 'red', unknown: 'orange' })[status] || 'default'
}

function instanceName(id) {
  return state.instances.find((item) => sameOpenQzId(item.id, id))?.name || id
}

function formatDate(value) {
  if (!value) return '时间未知'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '时间未知' : date.toLocaleString()
}
</script>

