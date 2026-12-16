import test from 'node:test'
import assert from 'node:assert/strict'
import { createOpenQzAdapter } from '../src/mmui/api/adapters/openqzAdapter.js'

test('loads recovery points and submits operations for the selected instance', async (t) => {
  const priorFetch = globalThis.fetch
  const calls = []
  globalThis.fetch = async (url, options) => {
    const path = new URL(url, 'http://localhost').pathname
    calls.push({ path, method: options.method })
    if (path === '/api/v1/portal/instances/vm-1') {
      return Response.json({ id: 'vm-1', state: 'running', snapshotLimit: 2, backupLimit: 1 })
    }
    if (options.method === 'GET') {
      return Response.json([{ id: 'point-1', name: 'hot-1', state: 'ready', createdAt: '2026-12-05T12:00:00Z' }])
    }
    return Response.json({ id: 'task-1', state: 'pending' }, { status: 202 })
  }
  t.after(() => { globalThis.fetch = priorFetch })
  const adapter = createOpenQzAdapter({ getSession: () => ({ token: 'token' }), getInstanceId: () => 'vm-1' })
  const payload = await adapter.dashboard.getHomePayload()
  assert.equal(payload.pages.snapshot.total, 2)
  assert.equal(payload.pages.backup.total, 1)
  assert.equal(calls.length, 1)
  const rows = await adapter.dashboard.refreshSnapshots()
  assert.equal(rows[0].state, 2)
  await adapter.dashboard.createSnapshot()
  await adapter.dashboard.restoreSnapshot('point-1')
  await adapter.dashboard.deleteSnapshot('point-1')
  assert.deepEqual(calls.filter((call) => call.method !== 'GET'), [
    { path: '/api/v1/portal/instances/vm-1/recovery-points/snapshot', method: 'POST' },
    { path: '/api/v1/portal/instances/vm-1/recovery-points/snapshot/point-1/restore', method: 'POST' },
    { path: '/api/v1/portal/instances/vm-1/recovery-points/snapshot/point-1', method: 'DELETE' },
  ])
})

test('preserves pending backup operations and reports a node failure or an incomplete response', async (t) => {
  const previous = globalThis.fetch
  t.after(() => { globalThis.fetch = previous })
  let task = { id: 82, state: 'pending' }
  let rows = [{ id: 75, name: 'backup', createdAt: '2026-12-05T12:00:00Z', sourceNodeName: 'source', state: 'deleting' }]
  globalThis.fetch = async (path, { method }) => Response.json(path.endsWith('/instances/42')
    ? { id: 42, backupLimit: 4 }
    : method === 'GET' ? rows : task, { status: method === 'GET' ? 200 : 202 })
  const adapter = createOpenQzAdapter({ getInstanceId: () => 42, getSession: () => ({ token: 'customer' }) })
  await adapter.dashboard.getHomePayload()
  assert.equal((await adapter.dashboard.deleteBackup(75))[0].state, 5)
  task = { id: 83, state: 'failed', message: '节点备份操作未完成' }
  await assert.rejects(adapter.dashboard.restoreBackup(75), /备份操作未完成/)
  task = { id: 84 }
  await assert.rejects(adapter.dashboard.createBackup(), /任务响应缺少有效状态/)
  rows = []
  assert.deepEqual(await adapter.dashboard.refreshBackups(), [])
})
