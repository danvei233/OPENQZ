import { businessId } from './lib/businessId.mjs'

export const sectionLabels = Object.freeze({
  'overview': '控制台',
  'instances': '实例管理',
  'nodes': '节点管理',
  'certificates': 'HTTPS 证书',
  'customers': '客户管理',
  'tasks': '任务中心',
  'expiry': '到期策略',
  'site-settings': '站点设置',
  'system-update': '系统更新',
  'admins': '管理员管理',
  'audit-logs': '操作日志',
  'roles': '权限组管理',
  'permissions': '权限目录',
  'images': '系统镜像',
  'products': '套餐管理',
  'areas': '地区管理',
  'lines': '线路管理',
  'ip-pools': 'IP 池管理',
  'public-ips': '公网 IP',
  'private-ips': '私网 IP',
  'nat-ips': 'NAT IP',
})

export const maxWorkspaceTabs = 30
export const nodeNetworkSection = 'node-network-monitor'
export const nodeMonitorSection = 'node-monitor'
export const hostConsoleSection = 'host-console'
export const nodeMonitorLabels = Object.freeze({
  [nodeNetworkSection]: '云主机监控列表',
  [nodeMonitorSection]: '节点监控',
})

function sectionTab(section) {
  return { key: section, section, title: sectionLabels[section] }
}

function instanceTab(instanceId, title) {
  return { key: `instance:${instanceId}`, section: 'instance', instanceId, title }
}

export function createWorkbench(initialSection = 'instances') {
  return {
    activeKey: initialSection,
    tabs: [sectionTab(initialSection)],
    openSection(section) { return this.open(sectionTab(section)) },
    openInstance(instanceId, name) {
      const id = businessId(instanceId)
      return id ? this.open(instanceTab(id, typeof name === 'string' && name.trim() ? name : '云主机控制台')) : undefined
    },
    openHostConsole(hostId, name) {
      const id = businessId(hostId)
      if (!id)
        return undefined
      const title = typeof name === 'string' && name.trim() ? `${name.trim().slice(0, 120)} · 控制台` : '宿主机控制台'
      return this.open({ key: `${hostConsoleSection}:${id}`, section: hostConsoleSection, hostId: id, title })
    },
    openNodeNetworkMonitor(nodeId, name) {
      return this.openNodeMonitor(nodeId, name, nodeNetworkSection)
    },
    openNodeMonitor(nodeId, name, section = nodeMonitorSection) {
      const id = businessId(nodeId)
      if (!id || !Object.hasOwn(nodeMonitorLabels, section))
        return undefined
      const label = nodeMonitorLabels[section]
      const title = typeof name === 'string' && name.trim() ? `${label} · ${name.trim().slice(0, 120)}` : label
      const key = `${section}:${id}`
      return this.open({ key, section, nodeId: id, title })
    },
    open(tab) {
      const current = this.tabs.find(item => item.key === tab.key)
      if (current) {
        current.title = tab.title
        this.activate(current.key)
        return current
      }
      if (this.tabs.length >= maxWorkspaceTabs)
        return undefined
      this.tabs.push(tab)
      this.activate(tab.key)
      return this.tabs.find(item => item.key === tab.key)
    },
    activate(key) {
      if (this.tabs.some(tab => tab.key === key))
        this.activeKey = key
    },
    moveTab(key, targetKey) {
      const from = this.tabs.findIndex(tab => tab.key === key)
      const to = this.tabs.findIndex(tab => tab.key === targetKey)
      if (from < 1 || to < 1 || from === to)
        return
      const [tab] = this.tabs.splice(from, 1)
      this.tabs.splice(to, 0, tab)
    },
    close(key) {
      const index = this.tabs.findIndex(tab => tab.key === key)
      if (index < 1)
        return
      this.tabs.splice(index, 1)
      if (this.activeKey === key)
        this.activeKey = this.tabs[index - 1].key
    },
    closeOthers() {
      this.tabs = this.tabs.filter((tab, index) => index === 0 || tab.key === this.activeKey)
    },
    closeAll() {
      this.activeKey = this.tabs[0].key
      this.closeOthers()
    },
    restore(saved, owner, isAllowed) {
      this.closeAll()
      if (saved?.owner !== owner || !Array.isArray(saved.tabs))
        return
      for (const tab of saved.tabs) {
        const section = tab?.section
        if (typeof section !== 'string')
          continue
        if (section === 'instance') {
          const id = businessId(tab.instanceId)
          if (id && isAllowed(section))
            this.openInstance(id, typeof tab.title === 'string' ? tab.title.trim().slice(0, 160) : '')
        }
        else if (section === hostConsoleSection && isAllowed(section)) {
          const id = businessId(tab.hostId)
          if (id)
            this.open({ key: `${section}:${id}`, section, hostId: id, title: typeof tab.title === 'string' ? tab.title.slice(0, 160) : '宿主机控制台' })
        }
        else if (Object.hasOwn(nodeMonitorLabels, section) && isAllowed(section)) {
          const id = businessId(tab.nodeId)
          const title = typeof tab.title === 'string' && tab.title.trim() ? tab.title.trim().slice(0, 160) : nodeMonitorLabels[section]
          if (id)
            this.open({ key: `${section}:${id}`, section, nodeId: id, title })
        }
        else if (Object.hasOwn(sectionLabels, section) && isAllowed(section)) {
          this.openSection(section)
        }
        if (this.tabs.length >= maxWorkspaceTabs)
          break
      }
      this.activeKey = initialSection
      this.activate(saved.activeKey)
    },
  }
}
