import assert from 'node:assert/strict'
import { it } from 'vitest'

import { createAdminApi } from '../src/lib/api.js'

it('reserves numeric resource identities from the selected managed host', async () => {
  const requests = []
  const api = createAdminApi({
    getToken: () => 'token',
    fetcher: async (url, init) => {
      requests.push({ url, init })
      return Response.json([31, 32, 33, 34])
    },
  })
  assert.deepEqual(await api.hostResourceIDs(7, 4), [31, 32, 33, 34])
  assert.equal(requests[0].url, '/api/v1/admin/managed-hosts/7/resource-ids')
  assert.equal(requests[0].init.method, 'POST')
  assert.equal(requests[0].init.headers.Authorization, 'Bearer token')
  assert.deepEqual(JSON.parse(requests[0].init.body), { count: 4 })
})

it('reads a node credential using an authenticated request that bypasses the browser cache', async () => {
  const requests = []
  const api = createAdminApi({
    getToken: () => 'token',
    fetcher: async (url, init) => {
      requests.push({ url, init })
      return Response.json({ apiKey: 'example-key' })
    },
  })
  assert.deepEqual(await api.nodeCredentials('node/one'), { apiKey: 'example-key' })
  assert.equal(requests[0].url, '/api/v1/admin/nodes/node%2Fone/credentials')
  assert.equal(requests[0].init.method, 'GET')
  assert.equal(requests[0].init.cache, 'no-store')
  assert.equal(requests[0].init.headers.Authorization, 'Bearer token')
})

it('sends API actions to the encoded instance path with credentials and JSON', async () => {
  const requests = []
  const api = createAdminApi({
    getToken: () => 'token',
    fetcher: async (url, init) => {
      requests.push({ url, init })
      return new Response(JSON.stringify({ id: 'job-1', state: 'pending' }), { status: 202 })
    },
  })
  const task = await api.act('vm/one', { action: 'reinstall', os: 'debian', osType: 'linux', osPassword: 'fresh' })
  assert.equal(task.id, 'job-1')
  assert.equal(requests[0].url, '/api/v1/admin/instances/vm%2Fone/actions')
  assert.equal(requests[0].init.method, 'POST')
  assert.equal(requests[0].init.headers.Authorization, 'Bearer token')
  assert.deepEqual(JSON.parse(requests[0].init.body), { action: 'reinstall', os: 'debian', osType: 'linux', osPassword: 'fresh' })
})

it('loads task history for the selected instance', async () => {
  const requests = []
  const api = createAdminApi({
    getToken: () => 'token',
    fetcher: async (url, init) => {
      requests.push({ url, init })
      return Response.json([{ id: 'task-1', instanceId: 'vm/one' }])
    },
  })
  const rows = await api.instanceTasks('vm/one')
  assert.equal(rows[0].id, 'task-1')
  assert.equal(requests[0].url, '/api/v1/admin/instances/vm%2Fone/tasks')
  assert.equal(requests[0].init.headers.Authorization, 'Bearer token')
})

it('lists, restores and purges archived administrators and roles', async () => {
  const requests = []
  const api = createAdminApi({
    getToken: () => 'token',
    fetcher: async (url, init) => {
      requests.push([url, init.method, init.headers.Authorization])
      return init.method === 'GET' ? Response.json([]) : new Response(null, { status: 204 })
    },
  })
  await api.recycledAdmins()
  await api.restoreAdmin('admin/one')
  await api.purgeAdmin('admin/one')
  await api.recycledRoles()
  await api.restoreRole('role/one')
  await api.purgeRole('role/one')

  assert.deepEqual(requests, [
    ['/api/v1/admin/admins/recycle', 'GET', 'Bearer token'],
    ['/api/v1/admin/admins/admin%2Fone/restore', 'POST', 'Bearer token'],
    ['/api/v1/admin/admins/admin%2Fone/purge', 'DELETE', 'Bearer token'],
    ['/api/v1/admin/roles/recycle', 'GET', 'Bearer token'],
    ['/api/v1/admin/roles/role%2Fone/restore', 'POST', 'Bearer token'],
    ['/api/v1/admin/roles/role%2Fone/purge', 'DELETE', 'Bearer token'],
  ])
})

it('reads and saves expiry settings and updates an instance expiry timestamp', async () => {
  const requests = []
  const api = createAdminApi({
    getToken: () => 'token',
    fetcher: async (url, init) => {
      requests.push({ url, init })
      if (init.method === 'PUT')
        return new Response(null, { status: 204 })
      return Response.json({ enabled: false, action: 'shutdown', gracePeriodHours: 72, rules: [] })
    },
  })
  await api.expirySettings()
  await api.saveExpirySettings({ enabled: true, action: 'disconnect', gracePeriodHours: 24, rules: [] })
  await api.setInstanceExpiry('vm/one', '2027-01-01T00:00:00.000Z')
  await api.releaseInstanceExpiry('vm/one')
  assert.deepEqual(requests.map(({ url, init }) => [url, init.method]), [
    ['/api/v1/admin/settings/expiry', 'GET'],
    ['/api/v1/admin/settings/expiry', 'PUT'],
    ['/api/v1/admin/instances/vm%2Fone/expiry', 'PUT'],
    ['/api/v1/admin/instances/vm%2Fone/expiry/release', 'POST'],
  ])
  assert.deepEqual(JSON.parse(requests[1].init.body), { enabled: true, action: 'disconnect', gracePeriodHours: 24, rules: [] })
  assert.deepEqual(JSON.parse(requests[2].init.body), { expiresAt: '2027-01-01T00:00:00.000Z' })
  assert.equal(requests[3].init.body, undefined)
})

it('surfaces the API error and only expires authenticated sessions', async () => {
  let expirations = 0
  const api = createAdminApi({
    getToken: () => 'expired',
    onExpired: () => { expirations++ },
    fetcher: async () => new Response(JSON.stringify({ error: '请重新验证凭据' }), { status: 401 }),
  })
  await assert.rejects(api.login({ username: 'admin', password: 'old' }), /请重新验证凭据/)
  assert.equal(expirations, 0)
  await assert.rejects(api.nodes(), /请重新验证凭据/)
  assert.equal(expirations, 1)
})

it('queries a managed host and submits and reads its durable tasks', async () => {
  const requests = []
  const api = createAdminApi({
    getToken: () => 'token',
    fetcher: async (url, init) => {
      requests.push({ url, init })
      return Response.json({ state: 'succeeded', result: [] })
    },
  })
  const operation = { action: 'power', instanceId: 12, params: { action: 'resume' } }
  await api.hostQuery(3, { action: 'list' })
  await api.submitHostTask(3, { key: 'retry-key', operation })
  await api.hostTasks(3, 28)
  await api.hostTask(3, 29)
  assert.deepEqual(requests.map(({ url, init }) => [url, init.method]), [
    ['/api/v1/admin/managed-hosts/3/query', 'POST'],
    ['/api/v1/admin/managed-hosts/3/tasks', 'POST'],
    ['/api/v1/admin/managed-hosts/3/tasks?before=28&limit=50', 'GET'],
    ['/api/v1/admin/managed-hosts/3/tasks/29', 'GET'],
  ])
  assert.deepEqual(JSON.parse(requests[1].init.body), { key: 'retry-key', operation })
  assert.equal(requests[2].init.cache, 'no-store')
})

it('scopes certificate changes to the selected host and current settings revision', async () => {
  const calls = []
  const api = createAdminApi({
    getToken: () => 'token',
    fetcher: async (path, init) => {
      calls.push([path, init.method, init.body && JSON.parse(init.body)])
      return Response.json({})
    },
  })
  const settings = { revision: 'abc', domain: 'test.example.org', port: 8108 }
  await api.saveCertificate(7, settings)
  await api.distributeCertificate(7, 'xyz')
  assert.deepEqual(calls, [
    ['/api/v1/admin/managed-hosts/certificates/7', 'PUT', settings],
    ['/api/v1/admin/managed-hosts/certificates/7/distribute', 'POST', { revision: 'xyz' }],
  ])
})
