import test from 'node:test'
import assert from 'node:assert/strict'
import { createOpenQzAdapter, openqzAdapter } from '../src/mmui/api/adapters/openqzAdapter.js'

test('opens the authorized snapshot before polling the live power state', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const calls = []
  globalThis.fetch = async (path) => {
    calls.push(path)
    return Response.json({ id: 42, name: 'demo', state: path.includes('?') ? 'running' : 'stopped' })
  }
  const { dashboard } = createOpenQzAdapter({ mode: 'admin', getSession: () => ({ token: 'scoped' }), getInstanceId: () => 42 })
  const initial = await dashboard.getHomePayload({ snapshot: true })
  assert.equal(initial.host.name, 'demo')
  assert.equal(initial.host.status, '同步中')
  assert.equal((await dashboard.refreshState()).powerState, 'stopped')
  assert.deepEqual(calls, ['/api/v1/admin/instances/42?view=snapshot', '/api/v1/admin/instances/42'])
})

test('keeps disk boot available when the node does not expose an ISO catalog', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const adapter = createOpenQzAdapter({ getSession: () => ({ token: 'session' }), getInstanceId: () => 42 })
  const writes = []
  globalThis.fetch = async (path, options) => {
    if (path.endsWith('/instances/42')) return Response.json({ id: 42, name: 'KVM', bootMode: 'CD', mountedISO: 'rescue.iso' })
    if (path.endsWith('/isos')) return Response.json({ items: [], supported: false })
    writes.push([path, JSON.parse(options.body)])
    return Response.json({ ok: true })
  }
  await adapter.dashboard.getHomePayload()
  assert.deepEqual(await adapter.dashboard.refreshIsoOptions(), { items: [], supported: false })
  assert.equal((await adapter.dashboard.refreshEmbeddedPayload()).pages.iso.isoListSupported, false)
  const boot = await adapter.dashboard.setBootMode({ bootType: 'IDE' })
  assert.equal(boot.pages.iso.currentBoot, 'IDE')
  assert.equal(boot.pages.iso.currentIso, 'rescue.iso')
  assert.deepEqual(writes, [['/api/v1/portal/instances/42/boot-order', { boot: 'IDE' }]])
})

test('shows VNC as unavailable for new Hyper-V controllers', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const adapter = createOpenQzAdapter({
    getSession: () => ({ token: 'session' }),
    getInstanceId: () => 'vm-1',
  })
  const calls = []
  globalThis.fetch = async (path, options) => {
    calls.push([path, options.method])
    if (path.endsWith('/instances/vm-1')) {
      return Response.json({
        id: 'vm-1',
        name: 'Hyper-V VM',
        state: 'running',
        virtualType: 'hyperv',
        console: { controllerVersion: '新的' },
      })
    }
    throw new Error(`Unexpected request: ${path}`)
  }
  const payload = await adapter.dashboard.getHomePayload()
  assert.equal(payload.pages.vnc.primaryMethods[0].enabled, false)
  assert.equal(payload.pages.vnc.primaryMethods[0].actionLabel, '暂无 VNC')
  assert.equal(payload.portableActions.some(({ key }) => key === 'vnc'), false)
  await assert.rejects(adapter.dashboard.openVnc(), /当前控制器暂无 VNC/)
  assert.deepEqual(calls, [['/api/v1/portal/instances/vm-1', 'GET']])
})

test('native MMUI rule actions preserve numeric IDs and distinguish system and unverified rules', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const adapter = createOpenQzAdapter({
    getSession: () => ({ token: 'session' }),
    getInstanceId: () => '42',
  })
  const rules = [
    { id: 51, state: 'ready', rule: { kind: 'port', name: 'SSH', sourcePort: '10022', destinationPort: '22', legacySystem: true, legacyPublicAddress: 'old.example.test' } },
    { id: 52, state: 'unverified', rule: { kind: 'firewall', direction: '?', method: '?', protocol: '?' } },
    { id: 53, state: 'ready', rule: { kind: 'domain', domain: 'site.example.test' } },
    { id: 54, state: 'ready', rule: { kind: 'port', name: 'Web', sourcePort: '10080', destinationPort: '80' } },
  ]
  const mutations = []
  globalThis.fetch = async (path, options) => {
    const { method } = options
    if (path === '/api/v1/portal/instances/42') return Response.json({ id: 42, name: 'native', state: 'running', console: { publicAddress: 'vm.example.test' } })
    if (method === 'GET' && path.endsWith('/network/rules')) return Response.json({
      rules, busy: false, portLimit: 2, firewallEnabled: true, domainLimit: 2, domainSupported: true,
    })
    mutations.push([method, path, options.body ? JSON.parse(options.body) : undefined])
    if (method === 'POST') return Response.json({ state: 'succeeded' }, { status: 202 })
    if (method === 'DELETE') return Response.json({ state: 'unknown', message: '节点应答结果待确认' }, { status: 202 })
    throw new Error(`Unexpected request: ${path}`)
  }
  assert.equal((await adapter.dashboard.getHomePayload()).host.id, 42)
  const [system, custom] = await adapter.dashboard.refreshPortMappings()
  assert.deepEqual([system.id, system.sport, system.dport, system.publicIp, system.editable, system.countsTowardQuota], [51, 10022, 22, 'old.example.test', false, false])
  assert.deepEqual([custom.id, custom.name, custom.publicIp, custom.removable], [54, 'Web', 'vm.example.test', true])
  const [unverified] = await adapter.dashboard.refreshFirewallRules()
  assert.deepEqual([unverified.id, unverified.state, unverified.editable, unverified.removable], [52, 'unverified', false, false])
  assert.equal((await adapter.dashboard.refreshDomainWhitelist())[0].domain, 'site.example.test')
  assert.equal(adapter.dashboard.getNetworkRuleMeta('port').limit, 2)
  await adapter.dashboard.createPortMapping({ name: 'HTTPS', sport: 10443, dport: 443 })
  await adapter.dashboard.createFirewallRule({ direction: 'in', method: 'drop', protocol: 'TCP', port: '-1', ip: '0.0.0.0' })
  await adapter.dashboard.createDomainWhitelist({ domain: 'www.example.test' })
  await assert.rejects(adapter.dashboard.deletePortMappings([51]), /系统创建/)
  await assert.rejects(adapter.dashboard.deleteFirewallRule(52), /旧规则状态未知/)
  await assert.rejects(adapter.dashboard.deletePortMappings([54, 51]), /系统创建/)
  await assert.rejects(adapter.dashboard.deleteDomainWhitelist(53), /节点未返回有效应答/)
  assert.deepEqual(mutations, [
    ['POST', '/api/v1/portal/instances/42/network/rules', { kind: 'port', name: 'HTTPS', sourcePort: '10443', destinationPort: '443' }],
    ['POST', '/api/v1/portal/instances/42/network/rules', { kind: 'firewall', direction: 'in', method: 'drop', protocol: 'TCP', port: '-1', ip: '0.0.0.0', priority: '1000' }],
    ['POST', '/api/v1/portal/instances/42/network/rules', { kind: 'domain', domain: 'www.example.test' }],
    ['DELETE', '/api/v1/portal/instances/42/network/rules/53', undefined],
  ])
})

test('restores an existing mapping when a same-port replacement is rejected', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const adapter = createOpenQzAdapter({ getSession: () => ({ token: 'session' }), getInstanceId: () => 42 })
  const old = { kind: 'port', name: 'SSH', sourcePort: '10022', destinationPort: '22' }
  let rules = [{ id: 54, state: 'ready', rule: old }]
  const writes = []
  globalThis.fetch = async (path, options) => {
    if (path.endsWith('/instances/42')) return Response.json({ id: 42, name: 'native' })
    if (options.method === 'GET') return Response.json({ rules, busy: false, portLimit: 1 })
    if (options.method === 'DELETE') {
      writes.push(path)
      rules = []
    } else {
      const definition = JSON.parse(options.body)
      writes.push(definition)
      if (definition.name === 'Rejected') return Response.json({ state: 'failed', message: '规则被节点拒绝' }, { status: 202 })
      rules = [{ id: 55, state: 'ready', rule: definition }]
    }
    return Response.json({ state: 'succeeded' }, { status: 202 })
  }
  await adapter.dashboard.getHomePayload()
  await assert.rejects(adapter.dashboard.updatePortMapping(54, { name: 'Rejected', sport: 10022, dport: 2200 }), /原规则已恢复/)
  assert.deepEqual(writes, [
    '/api/v1/portal/instances/42/network/rules/54',
    { kind: 'port', name: 'Rejected', sourcePort: '10022', destinationPort: '2200' },
    old,
  ])
  const [restored] = await adapter.dashboard.refreshPortMappings()
  assert.deepEqual([restored.id, restored.sport, restored.dport], [55, 10022, 22])
})

test('does not replay a network change when the node delivers no usable reply', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const adapter = createOpenQzAdapter({ getSession: () => ({ token: 'session' }), getInstanceId: () => 42 })
  const old = { kind: 'port', name: 'SSH', sourcePort: '10022', destinationPort: '22' }
  const writes = []
  globalThis.fetch = async (path, options) => {
    if (path.endsWith('/instances/42')) return Response.json({ id: 42, name: 'native' })
    if (options.method === 'GET') return Response.json({ rules: [{ id: 54, state: 'ready', rule: old }], portLimit: 1 })
    writes.push(options.method)
    if (options.method === 'DELETE') return Response.json({ state: 'succeeded' }, { status: 202 })
    return Response.json({ state: 'unknown', message: '节点应答结果待确认，请核实网络规则（节点响应超时）' }, { status: 202 })
  }
  await adapter.dashboard.getHomePayload()
  await assert.rejects(adapter.dashboard.updatePortMapping(54, { name: 'Update', sport: 10022, dport: 2200 }),
    { message: '原规则已删除，新规则未确认生效：节点未返回有效应答（节点响应超时）' })
  assert.deepEqual(writes, ['DELETE', 'POST'])
})

test('uses the admin instance scope and returns only KVM connection details for the popup', async (t) => {
  const fetch = globalThis.fetch
  t.after(() => { globalThis.fetch = fetch })
  let token = 'scoped-a'
  let respondUnauthorized = false
  let delayedReply
  const requestLog = []
  const expired = []
  const adapter = createOpenQzAdapter({
    mode: 'admin',
    getSession: () => ({ token }),
    getInstanceId: () => 'vm-1',
    onExpired: (requestToken) => expired.push(requestToken),
  })
  globalThis.fetch = async (path, options) => {
    requestLog.push([path, options.headers.Authorization])
    if (path.endsWith('/vnc')) return Response.json({
      type: 'kvm', host: 'example.invalid', token: 'node-connection', password: 'node-vnc-password', unrelated: true,
    })
    if (respondUnauthorized) return Response.json({ error: 'unauthorized' }, { status: 401 })
    if (token === 'previous') return new Promise((resolve) => { delayedReply = resolve })
    return Response.json({ id: 'vm-1', name: 'Scoped VM', virtualType: 'kvm' })
  }
  await adapter.dashboard.getHomePayload()
  token = 'scoped-b'
  assert.deepEqual(await adapter.dashboard.openVnc(), {
    host: 'example.invalid', token: 'node-connection', password: 'node-vnc-password',
  })
  token = 'previous'
  const inFlight = adapter.dashboard.refreshState()
  token = 'current'
  delayedReply(Response.json({ error: 'unauthorized' }, { status: 401 }))
  await inFlight
  assert.deepEqual(expired, [])
  respondUnauthorized = true
  await assert.rejects(adapter.dashboard.refreshState(), /登录已失效/)
  assert.deepEqual(expired, ['current'])
  assert.deepEqual(requestLog, [
    ['/api/v1/admin/instances/vm-1', 'Bearer scoped-a'],
    ['/api/v1/admin/instances/vm-1/vnc', 'Bearer scoped-b'],
    ['/api/v1/admin/instances/vm-1', 'Bearer previous'],
    ['/api/v1/admin/instances/vm-1', 'Bearer current'],
    ['/api/v1/admin/instances/vm-1', 'Bearer current'],
  ])
})

test('only shows a restart transition after the selected node accepts the task', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const calls = []
  let task = { id: 71, state: 'unknown', message: '电源操作结果待确认' }
  globalThis.fetch = async (path, options) => {
    if (!path.endsWith('/actions')) return Response.json({ id: 42, name: 'host', state: 'running' })
    calls.push([path, options.headers.Authorization, JSON.parse(options.body)])
    return Response.json(task, { status: 202 })
  }
  const adapter = createOpenQzAdapter({ mode: 'admin', getInstanceId: () => 42, getSession: () => ({ token: 'scoped' }) })
  await adapter.dashboard.getHomePayload()
  await assert.rejects(adapter.dashboard.powerAction('reboot'), /节点未返回有效应答/)
  task = { id: 72, state: 'failed', message: '节点操作未完成' }
  await assert.rejects(adapter.dashboard.powerAction('reboot'), /节点操作未完成/)
  task = { id: 73 }
  await assert.rejects(adapter.dashboard.powerAction('reboot'), /任务响应缺少有效状态/)
  task = { id: 74, state: 'pending' }
  const result = await adapter.dashboard.powerAction('reboot')
  assert.equal(result.host.powerState, 'rebooting')
  assert.equal(result.lastTask.id, 74)
  assert.equal(calls.length, 4)
  assert.ok(calls.every(([path, auth, body]) => path === '/api/v1/admin/instances/42/actions' && auth === 'Bearer scoped' && body.action === 'restart'))
})

test('MMUI separates NAT and public addresses and restores the original console cards', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const adapter = createOpenQzAdapter({
    getSession: () => ({ token: 'session' }), getInstanceId: () => 'vm',
  })
  const instance = {
    id: 'vm', name: 'cloud', state: 'locked', os: 'win2022.vhdx', osType: 'windows',
    snapshotLimit: 3, backupLimit: 5, portLimit: 10, domainLimit: 2,
    configuration: { is_nat: true, bandwidth: 15 }, network: {
      eth1: { ip: '192.168.9.34' }, eth2: { ip: '10.1.1.34' },
    },
    console: {
      areaName: '华东', lineName: '上海线路', osName: 'Windows Server 2022',
      traffic: '500', publicAddress: 'forward.example.test', remoteAddress: 'forward.example.test:30389',
      usage: { portMapping: 2, snapshot: 1, backup: 3, firewall: 1, domain: 0 },
    },
  }
  globalThis.fetch = async (path) => path.endsWith('/recovery-points/backup')
    ? Response.json([{ id: 'b', name: 'legacy', state: 'unverified', createdAt: '2026-01-01T00:00:00Z' }])
    : Response.json(instance)
  const payload = await adapter.dashboard.getHomePayload()
  assert.equal(payload.host.status, '锁定')
  assert.equal(payload.host.osName, 'Windows Server 2022')
  assert.equal(payload.host.remoteAddress, 'forward.example.test:30389')
  assert.equal(payload.host.areaName, '华东')
  assert.equal(payload.pages.network.trafficLimit, '500')
  assert.deepEqual(payload.pages.network.tables[0].rows, [
    { primary: '外部 IP：forward.example.test', secondary: 'NAT IP：192.168.9.34' },
    { primary: '私网 IP：10.1.1.34' },
  ])
  assert.deepEqual(payload.quotas.snapshot, { used: 1, total: 3 })
  assert.deepEqual(payload.quickLinks.map(({ title }) => title), ['端口映射', '快照', '备份', '安全策略'])
  assert.equal((await adapter.dashboard.refreshBackups())[0].stateText, '状态未知')
  delete instance.console
  const partial = await adapter.dashboard.refreshEmbeddedPayload()
  assert.equal(partial.host.remoteAddress, '')
  assert.deepEqual(partial.pages.network.tables[0].rows, [
    { secondary: 'NAT IP：192.168.9.34' }, { primary: '私网 IP：10.1.1.34' },
  ])
  assert.equal(partial.pages.vnc.primaryMethods.find(({ key }) => key === 'rdp').enabled, false)
})

test('console state polling picks up a remote address allocated after the instance first opens', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  const adapter = createOpenQzAdapter({ mode: 'admin', getSession: () => ({ token: 'scoped' }), getInstanceId: () => 42 })
  const console = { publicAddress: 'forward.example.test' }
  globalThis.fetch = async (path) => {
    assert.equal(path, '/api/v1/admin/instances/42')
    return Response.json({
      id: 42, osType: 'windows', state: 'running', configuration: { is_nat: true }, console,
    })
  }
  assert.equal((await adapter.dashboard.getHomePayload()).host.remoteAddress, '')
  console.remoteAddress = 'forward.example.test:10008'
  const refreshed = await adapter.dashboard.refreshState()
  assert.equal(refreshed.remoteAddress, 'forward.example.test:10008')
  delete console.remoteAddress
  assert.equal((await adapter.dashboard.refreshState()).remoteAddress, '')
})

test('only reads credentials on request and drops a late reply after the instance changes', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  let selected = 'vm-1'
  const calls = []
  let respond
  globalThis.fetch = async (path) => {
    calls.push(path)
    if (path.endsWith('/credentials')) return new Promise((resolve) => { respond = resolve })
    return Response.json({ id: selected, name: 'cloud' })
  }
  const adapter = createOpenQzAdapter({
    mode: 'admin', getInstanceId: () => selected, getSession: () => ({ token: 'session' }),
  })
  const payload = await adapter.dashboard.getHomePayload()
  assert.equal(payload.host.systemPassword, '')
  assert.deepEqual(calls, ['/api/v1/admin/instances/vm-1'])
  const pending = adapter.dashboard.getCredentials()
  selected = 'vm-2'
  respond(Response.json({ panelPassword: 'old-panel', systemPassword: 'old-system' }))
  await assert.rejects(pending, /已切换/)
  await adapter.dashboard.refreshEmbeddedPayload()
  const current = adapter.dashboard.getCredentials()
  respond(Response.json({ panelPassword: 'panel', systemPassword: 'system', nodeKey: 'internal' }))
  assert.deepEqual(await current, { panelPassword: 'panel', systemPassword: 'system' })
})

test('maps OpenQZ instance data and submits authenticated power and reinstall actions', async (t) => {
  const priorWindow = globalThis.window
  const priorFetch = globalThis.fetch
  const values = new Map([
    ['openqz.portal.session.v1', JSON.stringify({ token: 'portal-token' })],
    ['openqz.portal.selected-instance', 'ecs-1'],
  ])
  globalThis.window = {
    localStorage: {
      getItem: (key) => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, value),
      removeItem: (key) => values.delete(key),
    },
    location: { reload() {} },
  }
  const instance = {
    id: 'ecs-1',
    name: '测试主机',
    state: 'running',
    os: 'Ubuntu-24.04',
    osType: 'ubuntu',
    virtualType: 'kvm',
    cpu: 4,
    memoryMB: 8192,
    diskGB: 80,
    expiresAt: '2027-01-01T00:00:00.000Z',
    network: {
      ipv4: { ip: '10.0.0.8', public_ip: '203.0.113.24', gateway: '10.0.0.1', netmask: '255.255.255.0' },
      ipv6: { ip: '2001:db8::24' },
    },
  }
  const calls = []
  globalThis.fetch = async (url, request) => {
    const path = new URL(url, 'http://localhost').pathname
    calls.push({ path, ...request, body: request.body ? JSON.parse(request.body) : undefined })
    if (path === '/api/v1/portal/instances') return Response.json([instance])
    if (path === '/api/v1/portal/instances/ecs-1') return Response.json(instance)
    if (path.endsWith('/monitor')) return Response.json({ cpu: 23, mem: 45, netflow: [[1700000000, 1024, 2048]] })
    if (path.endsWith('/thumbnail')) return Response.json({ pic: 'iVBORw0KGgo=' })
    if (path.endsWith('/history/cpu')) return Response.json({ items: [{ optime: 1700000001, vm_value: '25' }, { optime: 1700000000, vm_value: '20' }, { optime: 'invalid', vm_value: 5 }] })
    if (path.endsWith('/history/network')) return Response.json({ items: [{ optime: 1700000000, vm_value: '[12,34]' }, { optime: 1700000001, vm_value: 'invalid' }] })
    if (path.endsWith('/network/rules') && request.method !== 'POST') return Response.json({ rules: [], busy: false, portLimit: 10, firewallEnabled: true })
    if (path.includes('/network/rules')) return Response.json({ id: 'network-task', state: 'pending' }, { status: 202 })
    if (path.endsWith('/network/ports/available')) {
      assert.equal(new URL(url, 'http://localhost').searchParams.get('keyword'), '80')
      return Response.json(['10080', '20080'])
    }
    if (path.endsWith('/isos')) return Response.json({ items: ['installer.iso'] })
    if (path.endsWith('/images')) return Response.json([
      { id: 'ubuntu', name: 'Ubuntu 24.04', fileName: 'Ubuntu-24.04', osType: 'ubuntu', family: 'Ubuntu' },
      { id: 'media-8073849221376656916', name: 'Windows Server 2022', fileName: 'windows2022-guest.qcow2', osType: 'windows', family: 'Windows' },
    ])
    if (path.endsWith('/iso') || path.endsWith('/boot-order')) return Response.json({ ok: true })
    if (path.includes('/recovery-points/')) return Response.json([])
    if (path.endsWith('/system-password') || path.endsWith('/sync-time') || path.endsWith('/panel-password')) return Response.json({ ok: true })
    if (path.endsWith('/actions')) {
      return Response.json({ id: 'task-1', instanceId: 'ecs-1', action: 'reinstall', state: 'pending' }, { status: 202 })
    }
    throw new Error(`Unexpected request: ${path}`)
  }
  t.after(() => {
    if (priorWindow === undefined) delete globalThis.window
    else globalThis.window = priorWindow
    if (priorFetch === undefined) delete globalThis.fetch
    else globalThis.fetch = priorFetch
  })

  const payload = await openqzAdapter.dashboard.getHomePayload()
  assert.equal(payload.host.name, '测试主机')
  assert.equal(await openqzAdapter.dashboard.openVnc(), '/openqz-vnc.html#ecs-1')
  assert.equal(payload.pages.vnc.primaryMethods[0].key, 'vnc')
  assert.deepEqual(await openqzAdapter.dashboard.refreshIsoOptions(), { items: ['installer.iso'], supported: true })
  const isoPayload = await openqzAdapter.dashboard.setMountedIso('installer.iso')
  assert.equal(isoPayload.pages.iso.currentIso, 'installer.iso')
  const bootPayload = await openqzAdapter.dashboard.setBootMode({ bootType: 'CD' })
  assert.equal(bootPayload.pages.iso.currentBoot, 'CD')
  assert.equal(bootPayload.pages.iso.currentIso, 'installer.iso')
  const detached = await openqzAdapter.dashboard.setMountedIso('')
  assert.equal(detached.pages.iso.currentIso, '')
  assert.equal(detached.pages.iso.currentBoot, 'CD')
  assert.deepEqual(calls.filter(({ path }) => path.endsWith('/iso') || path.endsWith('/boot-order')).map(({ body }) => body), [
    { iso: 'installer.iso' }, { boot: 'CD' }, { iso: '' },
  ])
  assert.deepEqual(payload.pages.network.tables[0].rows, [
    { primary: '外部 IP：203.0.113.24', secondary: 'NAT IP：10.0.0.8', mask: '子网掩码：255.255.255.0', gateway: '网关：10.0.0.1' },
    { primary: 'IP：2001:db8::24' },
  ])
  assert.equal(payload.host.remoteAddress, '203.0.113.24')
  assert.equal(payload.host.memory, 8)
  assert.match(payload.host.expireDate, /2027/)
  const monitor = await openqzAdapter.dashboard.refreshMonitor()
  assert.deepEqual(monitor.cpu, [23])
  assert.deepEqual(monitor.memory, [45])
  assert.deepEqual(monitor.network, [2])
  assert.deepEqual(monitor.networkDown, [1])
  assert.equal(monitor.labels.length, 1)
  assert.equal(await openqzAdapter.dashboard.getThumbnail(), 'data' + ':image/png;base64,iVBORw0KGgo=')
  assert.deepEqual(await openqzAdapter.dashboard.getMonitorHistory('cpu'), [[1700000000000, 20], [1700000001000, 25]])
  assert.deepEqual(await openqzAdapter.dashboard.getMonitorHistory('network'), [[1700000000000, 12, 34]])
  assert.equal((await openqzAdapter.dashboard.getNetworkRules()).portLimit, 10)
  assert.deepEqual(await openqzAdapter.dashboard.findPortMappingCandidates('80'), [10080, 20080])
  const rule = { kind: 'port', name: 'SSH', sourcePort: '', destinationPort: '22' }
  await openqzAdapter.dashboard.createNetworkRule(rule)
  await openqzAdapter.dashboard.deleteNetworkRule('rule-one')
  const networkCalls = calls.filter(({ path, method }) => path.includes('/network/rules') && method !== 'GET')
  assert.deepEqual(networkCalls.map(({ method }) => method), ['POST', 'DELETE'])
  assert.deepEqual(networkCalls[0].body, rule)
  await openqzAdapter.dashboard.updateSystemPassword('System-Pass9')
  await openqzAdapter.dashboard.syncTime(true)
  await openqzAdapter.dashboard.updatePanelPassword('Panel-Pass9')
  assert.deepEqual(calls.filter(({ path }) => path.endsWith('/system-password') || path.endsWith('/sync-time') || path.endsWith('/panel-password')).map(({ body }) => body), [
    { password: 'System-Pass9' }, { enabled: true }, { password: 'Panel-Pass9' },
  ])

  await openqzAdapter.dashboard.powerAction('boot')
  await openqzAdapter.dashboard.powerAction('poweroff')
  assert.deepEqual(await openqzAdapter.dashboard.refreshReinstallOptions(), [
    { title: 'Ubuntu', options: ['Ubuntu 24.04'] },
    { title: 'Windows', options: ['Windows Server 2022 · windows2022-guest.qcow2'] },
  ])
  assert.equal((await openqzAdapter.dashboard.refreshState()).status, '运行中')
  await assert.rejects(openqzAdapter.dashboard.reinstallSystem({ image: 'Unlinked Image', password: 'secret123' }), /可用镜像/)
  await openqzAdapter.dashboard.reinstallSystem({ image: 'Ubuntu 24.04', password: 'secret123' })
  await openqzAdapter.dashboard.reinstallSystem({ image: 'Windows Server 2022 · windows2022-guest.qcow2', password: 'secret123' })
  const actions = calls.filter(({ path }) => path.endsWith('/actions'))
  assert.deepEqual(actions.map(({ body }) => body), [
    { action: 'start' },
    { action: 'poweroff' },
    { action: 'reinstall', os: 'Ubuntu-24.04', osType: 'ubuntu', osPassword: 'secret123' },
    { action: 'reinstall', os: 'windows2022-guest.qcow2', osType: 'windows', osPassword: 'secret123' },
  ])
  assert.ok(actions.every(({ headers }) => headers.Authorization === 'Bearer portal-token'))
})

