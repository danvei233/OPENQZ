// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'

import App from '../src/App.vue'
import NodeMonitorPage from '../src/pages/NodeMonitorPage.vue'
import PermissionCatalogPage from '../src/pages/PermissionCatalogPage.vue'
import SystemUpdatePage from '../src/pages/SystemUpdatePage.vue'

const key = 'openqz.admin.workspaces.v1'
const tabs = [
  { section: 'overview' },
  { section: 'nodes' },
  { section: 'admins' },
]

async function openWorkbench(path: string, saved: object, effectivePermissions = ['nodes.read', 'instances.read']) {
  localStorage.setItem('openqz.admin.session.v1', 'test-session')
  sessionStorage.setItem(key, JSON.stringify(saved))
  const fetcher = vi.fn(async (url: string, options?: RequestInit) => {
    if (url === '/api/v1/admin/me')
      return Response.json({ username: 'operator', effectivePermissions })
    if (url === '/api/v1/site')
      return Response.json({ title: 'OpenQZ' })
    if (url === '/api/v1/admin/system-update') {
      return Response.json({
        current: 'v1.0.0',
        settings: { source: 'auto', channel: 'release', auto_check: true },
        latest: { tag: 'v1.0.1' },
        available: true,
      })
    }
    if (url === '/api/v1/admin/permissions' && new Headers(options?.headers).get('Authorization') === 'Bearer test-session')
      return Response.json([{ key: 'roles.read', label: '查看权限组' }])
    if (url === '/api/v1/admin/nodes/31/network-monitor')
      return Response.json({ supported: true, items: [{ instanceName: '主机甲', outboundKBps: 0, inboundKBps: 12 }] })
    throw new Error(`Unexpected request: ${url}`)
  })
  vi.stubGlobal('fetch', fetcher)
  const Page = defineComponent({ props: ['api', 'active', 'instanceId'], template: '<p>Test workspace</p>' })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', redirect: '/overview' },
      ...['overview', 'nodes', 'admins'].map(section => ({ path: `/${section}`, name: section, component: Page, meta: { section } })),
      { path: '/permissions', name: 'permissions', component: PermissionCatalogPage, meta: { section: 'permissions' } },
      { path: '/system-update', name: 'system-update', component: SystemUpdatePage, meta: { section: 'system-update' } },
      { path: '/instance/:id', name: 'instance', component: Page, meta: { section: 'instance' } },
      { path: '/nodes/:id/network-monitor', name: 'node-network-monitor', component: NodeMonitorPage, meta: { section: 'node-network-monitor' } },
    ],
  })
  await router.push(path)
  const view = mount(App, { global: { plugins: [router] } })
  await flushPromises()
  return { router, view, fetcher }
}

afterEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  vi.unstubAllGlobals()
})

it('shares one cached version status between the sidebar and read-only update workspace', async () => {
  const { router, view, fetcher } = await openWorkbench('/overview', {}, ['settings.read'])
  const update = view.get('button[title*="v1.0.0"]')
  expect(update.text()).toContain('发现新版本')
  await update.trigger('click')
  await flushPromises()
  expect(router.currentRoute.value.path).toBe('/system-update')
  expect(view.text()).toContain('v1.0.1')
  expect(view.text()).not.toMatch(/更新设置|一键更新|检查更新|绑定身份验证器/)
  expect(fetcher.mock.calls.filter(([url]) => url.endsWith('/system-update'))).toHaveLength(1)
  view.unmount()
})

it('blocks update API reads and direct access without settings.read', async () => {
  const { router, view, fetcher } = await openWorkbench('/system-update', {}, ['settings.write'])
  expect(router.currentRoute.value.path).toBe('/overview')
  expect(view.text()).not.toContain('系统更新')
  expect(fetcher.mock.calls.some(([url]) => url.endsWith('/system-update'))).toBe(false)
  view.unmount()
})

it('restores the active allowed workspace from the home entry and excludes unauthorized tabs', async () => {
  const { router, view } = await openWorkbench('/', { owner: 'operator', activeKey: 'nodes', tabs })
  expect(router.currentRoute.value.path).toBe('/nodes')
  expect(view.findAll('[role="tab"]').map(tab => tab.text())).toEqual(['控制台', '节点管理'])
  expect(view.get('[role="tab"][aria-selected="true"]').text()).toBe('节点管理')
  expect(JSON.parse(sessionStorage.getItem(key)!).tabs.map((tab: { key: string }) => tab.key)).toEqual(['overview', 'nodes'])
  view.unmount()
})

it('keeps an allowed deep link and sends unauthorized routes to a restored allowed tab', async () => {
  const { router, view } = await openWorkbench('/admins', { owner: 'operator', activeKey: 'nodes', tabs })
  expect(router.currentRoute.value.path).toBe('/nodes')
  await router.push('/overview')
  await flushPromises()
  expect(view.get('[role="tab"][aria-selected="true"]').text()).toBe('控制台')
  view.unmount()
})

it('reports the tab limit when a new route would displace an open workspace', async () => {
  const instances = Array.from({ length: 29 }, (_, index) => ({ section: 'instance', instanceId: `vm-${index + 1}` }))
  const { router, view } = await openWorkbench('/nodes', { owner: 'operator', activeKey: 'instance:vm-1', tabs: instances })
  expect(view.findAll('[role="tab"]')).toHaveLength(30)
  expect(view.get('[role="status"]').text()).toContain('30 个标签页')
  expect(router.currentRoute.value.path).toBe('/instance/vm-1')
  view.unmount()
})

it('uses roles.read to show and restore the permission catalog workspace', async () => {
  const saved = { owner: 'operator', activeKey: 'permissions', tabs: [{ section: 'permissions' }] }
  const { router, view } = await openWorkbench('/', saved, ['roles.read'])
  expect(router.currentRoute.value.path).toBe('/permissions')
  expect(view.get('[role="tab"][aria-selected="true"]').text()).toBe('权限目录')
  expect(view.findAll('button').some(button => button.text() === '权限目录')).toBe(true)
  await view.get('[aria-label="展开全部"]').trigger('click')
  expect(view.text()).toContain('查看权限组')
  view.unmount()
})

it('opens a numeric node network route in its own workspace with nodes.read', async () => {
  const { router, view } = await openWorkbench('/nodes/031/network-monitor', {}, ['nodes.read'])
  expect(router.currentRoute.value.path).toBe('/nodes/31/network-monitor')
  expect(view.get('[role="tab"][aria-selected="true"]').text()).toBe('云主机监控列表')
  expect(view.findAll('th').map(cell => cell.text())).toEqual(['云主机实例', '上行带宽', '下行带宽'])
  expect(view.findAll('td').map(cell => cell.text())).toEqual(['主机甲', '0 KB/s', '12 KB/s'])
  await router.push('/nodes')
  await flushPromises()
  expect(view.findAll('[role="tab"]').map(tab => tab.text())).toEqual(['控制台', '云主机监控列表', '节点管理'])
  view.unmount()
})

it('rejects direct and saved access to the permission catalog without roles.read', async () => {
  const saved = { owner: 'operator', activeKey: 'permissions', tabs: [{ section: 'permissions' }] }
  const { router, view, fetcher } = await openWorkbench('/permissions', saved, ['admins.read', 'roles.write'])
  expect(router.currentRoute.value.path).toBe('/overview')
  expect(view.text()).not.toContain('权限目录')
  expect(fetcher.mock.calls.some(([url]) => url === '/api/v1/admin/permissions')).toBe(false)
  view.unmount()
})
