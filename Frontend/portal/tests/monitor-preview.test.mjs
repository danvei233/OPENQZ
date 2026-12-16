import test from 'node:test'
import assert from 'node:assert/strict'
import { createOpenQzAdapter } from '../src/mmui/api/adapters/openqzAdapter.js'

const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+bLsQAAAAASUVORK5CYII='

test('a screen preview only accepts raster image bytes from the authenticated instance route', async (t) => {
  const priorFetch = globalThis.fetch
  t.after(() => { globalThis.fetch = priorFetch })
  let response = { pic: png }
  const paths = []
  globalThis.fetch = async (path, options) => {
    paths.push([path, options.headers.Authorization, options.cache])
    return Response.json(path.endsWith('/thumbnail') ? response : { id: 42, name: 'test' })
  }
  const adapter = createOpenQzAdapter({
    mode: 'admin', getInstanceId: () => 42, getSession: () => ({ token: 'scoped' }),
  })
  await adapter.dashboard.getHomePayload()
  assert.equal(await adapter.dashboard.getThumbnail(), `data:image/png;base64,${png}`)
  assert.deepEqual(paths.at(-1), ['/api/v1/admin/instances/42/thumbnail', 'Bearer scoped', 'no-store'])
  response = { pic: `data:image/png;base64,${png.slice(0, 64)}\r\n${png.slice(64)}` }
  assert.equal(await adapter.dashboard.getThumbnail(), `data:image/png;base64,${png}`)
  response = { pic: '' }
  assert.equal(await adapter.dashboard.getThumbnail(), '')
  response = { pic: 'aHRtbCBpbnN0ZWFkIG9mIGFuIGltYWdl' }
  await assert.rejects(adapter.dashboard.getThumbnail(), /图片格式异常/)
  response = { pic: 'https://node.internal/screen.jpg' }
  await assert.rejects(adapter.dashboard.getThumbnail(), /图片格式异常/)
})

test('discards late screenshot and historical samples while switching instances', async (t) => {
  const priorFetch = globalThis.fetch
  t.after(() => { globalThis.fetch = priorFetch })
  let id = 42
  let thumbnailReply
  let historyReply
  globalThis.fetch = (path) => {
    if (path.endsWith('/thumbnail')) return new Promise((resolve) => { thumbnailReply = resolve })
    if (path.endsWith('/history/cpu')) return new Promise((resolve) => { historyReply = resolve })
    return Promise.resolve(Response.json({ id, name: 'test' }))
  }
  const adapter = createOpenQzAdapter({ getInstanceId: () => id, getSession: () => ({ token: 'customer' }) })
  await adapter.dashboard.getHomePayload()
  const screenshot = adapter.dashboard.getThumbnail()
  const history = adapter.dashboard.getMonitorHistory('cpu')
  id = 43
  await adapter.dashboard.getHomePayload()
  thumbnailReply(Response.json({ pic: png }))
  historyReply(Response.json({ items: [{ optime: 1700000000, vm_value: 24 }] }))
  await assert.rejects(screenshot, /实例已切换/)
  await assert.rejects(history, /实例已切换/)
})

test('keeps missing metrics distinct from zero and does not timestamp empty samples', async (t) => {
  const priorFetch = globalThis.fetch
  t.after(() => { globalThis.fetch = priorFetch })
  let sample = { cpu: '', mem: null, netflow: [] }
  globalThis.fetch = async (path) => Response.json(path.endsWith('/monitor') ? sample : { id: 42, name: 'test' })
  const adapter = createOpenQzAdapter({ getInstanceId: () => 42, getSession: () => ({ token: 'customer' }) })
  await adapter.dashboard.getHomePayload()
  let values = await adapter.dashboard.refreshMonitor()
  assert.deepEqual([values.cpu, values.memory, values.network, values.labels], [[], [], [], []])
  sample = { cpu: 0, mem: '   ', netflow: [[1700000000, null, 0]] }
  values = await adapter.dashboard.refreshMonitor()
  assert.deepEqual([values.cpu, values.memory, values.network, values.networkDown], [[0], [null], [0], [null]])
  assert.equal(values.labels.length, 1)
})

test('reads the monitoring fields returned by the deployed Hyper-V and KVM node APIs', async (t) => {
  const priorFetch = globalThis.fetch
  t.after(() => { globalThis.fetch = priorFetch })
  let sample = {
    StorageStats: 0, NetworkStats: { BytesSentPersec: 4096, BytesReceivedPersec: 8192 },
    CpuStats: 0, MemoryStats: 17, Traffic: { TrafficOut: 1444, TrafficIn: 1129 },
  }
  globalThis.fetch = async (path) => Response.json(path.endsWith('/monitor') ? sample : { id: 42, name: 'test' })
  const adapter = createOpenQzAdapter({ getInstanceId: () => 42, getSession: () => ({ token: 'customer' }) })
  await adapter.dashboard.getHomePayload()
  let values = await adapter.dashboard.refreshMonitor()
  assert.deepEqual([values.cpu, values.memory, values.network, values.networkDown, values.io], [[0], [17], [4], [8], [null]])

  sample = { cpu: 31.61, mem: 89.8, netflow: [['1700000001', '8192', '16384'], ['1700000000', '1024', '2048']], status: 'running' }
  values = await adapter.dashboard.refreshMonitor()
  assert.deepEqual([values.cpu, values.memory, values.network, values.networkDown, values.io], [[32], [90], [16], [8], [null]])
})

test('shows an unimplemented history API as unavailable without changing realtime monitoring', async (t) => {
  const priorFetch = globalThis.fetch
  t.after(() => { globalThis.fetch = priorFetch })
  globalThis.fetch = async (path) => Response.json(
    path.endsWith('/history/memory') ? { items: [], supported: false } : { id: 42, name: 'test' },
  )
  const adapter = createOpenQzAdapter({ getInstanceId: () => 42, getSession: () => ({ token: 'customer' }) })
  await adapter.dashboard.getHomePayload()
  await assert.rejects(adapter.dashboard.getMonitorHistory('memory'), /节点未开放历史采样/)
})
