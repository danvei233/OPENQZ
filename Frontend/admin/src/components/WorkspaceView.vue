<script setup>
import { computed, nextTick, watch } from 'vue'
import { RouterView, useRoute } from 'vue-router'

import { hostConsoleSection, nodeMonitorLabels, nodeNetworkSection } from '../workbench.mjs'
import HostConsoleWorkspace from './HostConsoleWorkspace.vue'
import InstanceWorkspace from './InstanceWorkspace.vue'

const props = defineProps({
  api: { type: Object, required: true },
  tabs: { type: Array, required: true },
  generations: { type: Object, required: true },
  mode: { type: String, required: true },
  permissions: { type: Array, required: true },
  manageRequest: Object,
})
const emit = defineEmits(['openInstance', 'openSection', 'openNodeMonitor', 'openNodeNetworkMonitor', 'openHostConsole', 'hostRenamed', 'siteUpdated', 'themeChange'])
const catalogSections = ['images', 'products', 'areas', 'lines', 'ip-pools', 'public-ips', 'private-ips', 'nat-ips']
const activeRoute = useRoute()
const activeKey = computed(() => workspaceKey(activeRoute))
const panes = new Map()
const scrollPositions = new Map()
// Keep pane elements in place when the tab strip is sorted: moving an iframe can reload it.
const paneTabs = computed(() => [...props.tabs].sort((a, b) => a.key.localeCompare(b.key)))

function workspaceKey(route) {
  const section = route.meta.section
  return section === 'instance' || section === hostConsoleSection || Object.hasOwn(nodeMonitorLabels, section) ? `${section}:${route.params.id}` : section
}

function setPane(key, pane) {
  if (pane)
    panes.set(key, pane)
  else
    panes.delete(key)
}

watch(() => workspaceKey(activeRoute), async (key, previous, onCleanup) => {
  const previousPane = panes.get(previous)
  if (previousPane && props.tabs.some(tab => tab.key === previous))
    scrollPositions.set(previous, previousPane.scrollTop)
  let cancelled = false
  onCleanup(() => {
    cancelled = true
  })
  await nextTick()
  const pane = panes.get(key)
  if (!cancelled && pane)
    pane.scrollTop = scrollPositions.get(key) || 0
})

watch(() => props.tabs.map(tab => tab.key), (keys) => {
  for (const key of scrollPositions.keys()) {
    if (!keys.includes(key))
      scrollPositions.delete(key)
  }
})

function pageBindings(route, tab) {
  const section = route.meta.section
  if (Object.hasOwn(nodeMonitorLabels, section))
    return { api: props.api, nodeId: tab.nodeId, title: tab.title, network: section === nodeNetworkSection }
  const bindings = { api: props.api, active: true }
  if (['nodes', 'certificates', 'instances', 'customers', 'tasks', 'audit-logs', ...catalogSections].includes(section))
    bindings.permissions = props.permissions
  if (catalogSections.includes(section))
    bindings.kind = section
  if (['overview', 'instances', 'tasks'].includes(section))
    bindings.onOpenInstance = (...args) => emit('openInstance', ...args)
  if (section === 'overview' || section === 'nodes')
    bindings.onOpenSection = (...args) => emit('openSection', ...args)
  if (section === 'nodes') {
    bindings.onOpenNodeMonitor = (...args) => emit('openNodeMonitor', ...args)
    bindings.onOpenNodeNetworkMonitor = (...args) => emit('openNodeNetworkMonitor', ...args)
    bindings.onOpenHostConsole = (...args) => emit('openHostConsole', ...args)
    bindings.onHostRenamed = (...args) => emit('hostRenamed', ...args)
  }
  if (section === 'site-settings')
    bindings.onSiteUpdated = () => emit('siteUpdated')
  return bindings
}
</script>

<template>
  <RouterView v-slot="{ Component, route }">
    <div
      v-for="tab in paneTabs"
      v-show="tab.key === workspaceKey(route)"
      :id="`workspace-pane-${tab.key}`"
      :key="tab.key"
      :ref="pane => setPane(tab.key, pane)"
      :data-workspace="tab.key"
      :aria-labelledby="`workspace-tab-${tab.key}`"
      role="tabpanel"
      class="workspace-pane"
      :class="tab.section === 'instance' || tab.section === hostConsoleSection ? 'instance-pane' : 'page-scroll'"
      :data-active="tab.key === activeKey || undefined"
    >
      <InstanceWorkspace
        v-if="tab.section === 'instance'"
        :key="generations[tab.key] || 0"
        :api="api"
        :instance-id="tab.instanceId"
        :title="tab.title"
        :active="tab.key === workspaceKey(route)"
        :mode="mode"
        :permissions="permissions"
        :manage-request="manageRequest?.key === tab.key ? manageRequest : null"
        @theme-change="emit('themeChange', $event)"
      />
      <HostConsoleWorkspace
        v-else-if="tab.section === hostConsoleSection"
        :key="generations[tab.key] || 0"
        :api="api"
        :host-id="tab.hostId"
        :title="tab.title"
      />
      <div v-else class="workspace-pages">
        <KeepAlive :key="generations[tab.key] || 0">
          <component :is="Component" v-if="tab.key === workspaceKey(route)" v-bind="pageBindings(route, tab)" />
        </KeepAlive>
      </div>
    </div>
  </RouterView>
</template>

<style scoped>
.workspace-pane {
  width: 100%;
  min-height: 0;
}
.instance-pane {
  display: flex;
  flex: 1;
  min-width: 0;
  overflow: hidden;
}
</style>
