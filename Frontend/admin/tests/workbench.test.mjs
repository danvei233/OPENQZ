import assert from 'node:assert/strict'
import { it } from 'vitest'

import { createWorkbench } from '../src/workbench.mjs'

it('host console tabs reopen and restore their host identity', () => {
  const bench = createWorkbench('overview')
  const tab = bench.openHostConsole(42, 'R620')
  assert.equal(tab.key, 'host-console:42')
  assert.equal(bench.openHostConsole(42, 'R620').key, tab.key)
  assert.equal(bench.tabs.length, 2)
  const restored = createWorkbench('overview')
  restored.restore({ owner: 'admin', activeKey: tab.key, tabs: bench.tabs }, 'admin', () => true)
  assert.equal(restored.activeKey, tab.key)
  assert.equal(restored.tabs[1].hostId, tab.hostId)
})

it('supports a pinned overview for the control console', () => {
  const bench = createWorkbench('overview')
  bench.openSection('nodes')
  bench.close('nodes')
  bench.close('overview')
  assert.equal(bench.activeKey, 'overview')
  assert.deepEqual(bench.tabs.map(({ key }) => key), ['overview'])
})

it('reopening a section or instance activates its existing tab', () => {
  const bench = createWorkbench()
  bench.openSection('nodes')
  bench.openInstance('vm-1', '主机 A')
  bench.openSection('nodes')
  assert.equal(bench.activeKey, 'nodes')
  bench.openInstance('vm-1', '主机 A')
  assert.equal(bench.activeKey, 'instance:vm-1')
  assert.deepEqual(bench.tabs.map(({ key }) => key), ['instances', 'nodes', 'instance:vm-1'])
})

it('switching instances preserves each tab and its own page state', () => {
  const bench = createWorkbench()
  const first = bench.openInstance('vm-1', '主机 A')
  const forms = new Map([[first, { os: 'Debian' }]])
  const second = bench.openInstance('vm-2', '主机 B')
  forms.set(second, { os: 'Windows' })
  assert.equal(forms.get(bench.openInstance('vm-1', '主机 A')).os, 'Debian')
  assert.equal(forms.get(bench.openInstance('vm-2', '主机 B')).os, 'Windows')
})

it('closing the active tab selects a neighbor and keeps the default tab', () => {
  const bench = createWorkbench()
  bench.openSection('nodes')
  bench.openInstance('vm-1', '主机 A')
  bench.close('instance:vm-1')
  assert.equal(bench.activeKey, 'nodes')
  bench.close('nodes')
  bench.close('instances')
  assert.equal(bench.activeKey, 'instances')
  assert.equal(bench.tabs.length, 1)
})

it('keeps all open tabs when a new tab would exceed the workspace limit', () => {
  const bench = createWorkbench('overview')
  for (let i = 1; i < 30; i++)
    bench.openInstance(`vm-${i}`, `主机 ${i}`)

  assert.equal(bench.openSection('nodes'), undefined)
  assert.equal(bench.tabs.length, 30)
  assert.equal(bench.activeKey, 'instance:vm-29')
  assert.equal(bench.openInstance('vm-1', '主机 1').key, 'instance:vm-1')
  assert.equal(bench.activeKey, 'instance:vm-1')
})

it('restores valid and permitted tabs for the signed in administrator', () => {
  const bench = createWorkbench('overview')
  const saved = {
    owner: 'operator',
    activeKey: 'admins',
    tabs: [
      { section: 'admins' },
      { section: 'nodes', title: 'stale title' },
      { section: 'nodes' },
      { section: 'instance', instanceId: 'vm-1', title: '主机 1' },
      { section: 'instance', instanceId: '' },
      { section: 'not-a-page' },
    ],
  }
  const permitted = section => ['overview', 'nodes', 'instance'].includes(section)
  bench.restore(saved, 'someone-else', permitted)
  assert.equal(bench.tabs.length, 1)
  bench.restore(saved, 'operator', permitted)
  assert.deepEqual(bench.tabs.map(({ key, title }) => [key, title]), [
    ['overview', '控制台'],
    ['nodes', '节点管理'],
    ['instance:vm-1', '主机 1'],
  ])
  assert.equal(bench.activeKey, 'overview')
  bench.restore({ ...saved, activeKey: 'instance:vm-1' }, 'operator', permitted)
  assert.equal(bench.activeKey, 'instance:vm-1')
})

it('restores numeric instance tabs and reuses them for decimal route parameters', () => {
  const bench = createWorkbench('overview')
  bench.restore({
    owner: 'operator',
    activeKey: 'instance:47',
    tabs: [
      { section: 'instance', instanceId: 47, title: '云主机' },
      { section: 'instance', instanceId: 9007199254740992 },
    ],
  }, 'operator', () => true)

  assert.equal(bench.activeKey, 'instance:47')
  assert.equal(bench.openInstance('47', '云主机').instanceId, 47)
  assert.deepEqual(bench.tabs.map(({ key }) => key), ['overview', 'instance:47'])
})

it('restores distinct node network monitors and reuses a tab for the same node', () => {
  const bench = createWorkbench('overview')
  const saved = {
    owner: 'operator',
    activeKey: 'node-network-monitor:31',
    tabs: [
      { section: 'node-network-monitor', nodeId: 31, title: '节点 A 云主机' },
      { section: 'node-network-monitor', nodeId: 32, title: '节点 B 云主机' },
      { section: 'node-network-monitor', nodeId: -1 },
    ],
  }
  bench.restore(saved, 'operator', section => section === 'overview')
  assert.equal(bench.tabs.length, 1)
  bench.restore(saved, 'operator', () => true)
  assert.equal(bench.activeKey, 'node-network-monitor:31')
  assert.equal(bench.openNodeNetworkMonitor('31', '节点 A').nodeId, 31)
  assert.deepEqual(bench.tabs.map(({ key }) => key), ['overview', 'node-network-monitor:31', 'node-network-monitor:32'])
})

it('closes other tabs and returns to the pinned tab when closing all', () => {
  const bench = createWorkbench('overview')
  bench.openSection('nodes')
  bench.openSection('admins')
  bench.closeOthers()
  assert.deepEqual(bench.tabs.map(({ key }) => key), ['overview', 'admins'])
  assert.equal(bench.activeKey, 'admins')
  bench.closeAll()
  assert.deepEqual(bench.tabs.map(({ key }) => key), ['overview'])
  assert.equal(bench.activeKey, 'overview')
})

it('moves pages around the pinned console and restores the chosen order without switching pages', () => {
  const bench = createWorkbench('overview')
  bench.openSection('nodes')
  const instance = bench.openInstance(42, '云主机')
  bench.openSection('customers')

  bench.moveTab('instance:42', 'nodes')
  bench.moveTab('customers', 'overview')
  bench.moveTab('overview', 'customers')
  bench.moveTab('nodes', 'closed')
  assert.deepEqual(bench.tabs.map(({ key }) => key), ['overview', 'instance:42', 'nodes', 'customers'])
  assert.equal(bench.activeKey, 'customers')
  assert.equal(bench.tabs[1], instance)

  const restored = createWorkbench('overview')
  restored.restore({ owner: 'operator', activeKey: bench.activeKey, tabs: bench.tabs }, 'operator', () => true)
  assert.deepEqual(restored.tabs.map(({ key }) => key), ['overview', 'instance:42', 'nodes', 'customers'])
  restored.close('customers')
  assert.equal(restored.activeKey, 'nodes')
})
