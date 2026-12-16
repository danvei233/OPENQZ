import assert from 'node:assert/strict'
import { describe, it } from 'vitest'

import { createAdminApi } from './api.js'
import { createInstanceEditorDraft, planInstanceEditorChanges } from './instanceEditor.js'

const vm = {
  cpu: 2,
  memoryMB: 2048,
  diskGB: 24,
  portLimit: 3,
  domainLimit: 0,
  configuration: { bandwidth: 20, cpu_limit: 80 },
  firewallEnabled: true,
  snapshotLimit: 2,
  backupLimit: 4,
  remark: '原备注',
}

describe('vPS editor', () => {
  it('leaves unchanged capabilities and passwords untouched', () => {
    const baseline = createInstanceEditorDraft(vm, { panelPassword: 'old-panel', systemPassword: 'old-system' })
    const edited = { ...baseline, cpu: '2', panelPassword: '', remark: '新备注' }
    assert.deepEqual(planInstanceEditorChanges(baseline, edited), { remark: '新备注' })
  })

  it('submits only changed advanced options and retains the required resource values', () => {
    const baseline = createInstanceEditorDraft(vm)
    const edited = { ...baseline, portLimit: '0', configuration: { bandwidth: 30 }, snapshotLimit: '0' }
    assert.deepEqual(planInstanceEditorChanges(baseline, edited), {
      recovery: { snapshotLimit: 0, backupLimit: 4 },
      config: { cpu: 2, memoryMB: 2048, diskGB: 24, portLimit: 0, configuration: { bandwidth: 30 } },
    })
  })

  it('saves the daily reinstall limit independently of node configuration', () => {
    const baseline = createInstanceEditorDraft({ ...vm, reinstallLimit: 3 })
    assert.equal(baseline.reinstallLimit, 3)
    assert.deepEqual(planInstanceEditorChanges(baseline, { ...baseline, reinstallLimit: '0' }), {
      recovery: { snapshotLimit: 2, backupLimit: 4, reinstallLimit: 0 },
    })
    const legacy = createInstanceEditorDraft(vm)
    assert.deepEqual(planInstanceEditorChanges(legacy, { ...legacy, backupLimit: '2' }), {
      recovery: { snapshotLimit: 2, backupLimit: 2 },
    })
  })

  it('uses writer-scoped endpoints and preserves password bytes', async () => {
    const calls = []
    const api = createAdminApi({
      getToken: () => 'writer-token',
      fetcher: async (path, options) => {
        calls.push([path, options.method, options.headers.Authorization, options.body])
        return Response.json(options.method === 'GET' ? { panelPassword: '', systemPassword: 'stored' } : { ok: true })
      },
    })
    const credentials = await api.instanceCredentials('vm/1')
    assert.deepEqual(credentials, { panelPassword: '', systemPassword: 'stored' })
    await api.updateInstancePanelPassword('vm/1', ' new panel ')
    await api.updateInstanceSystemPassword('vm/1', ' new system ')
    assert.deepEqual(calls, [
      ['/api/v1/admin/instances/vm%2F1/credentials', 'GET', 'Bearer writer-token', undefined],
      ['/api/v1/admin/instances/vm%2F1/panel-password', 'POST', 'Bearer writer-token', '{"password":" new panel "}'],
      ['/api/v1/admin/instances/vm%2F1/system-password', 'POST', 'Bearer writer-token', '{"password":" new system "}'],
    ])
  })
})
