const configNumbers = ['cpu', 'memoryMB', 'diskGB', 'portLimit', 'domainLimit']
const recoveryNumbers = ['snapshotLimit', 'backupLimit']

function localDateTime(value) {
  if (!value)
    return ''
  const date = new Date(value)
  if (!Number.isFinite(date.getTime()))
    return ''
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
  return local.toISOString().slice(0, 16)
}

export function createInstanceEditorDraft(instance, credentials = {}) {
  return {
    ...Object.fromEntries([...configNumbers, ...recoveryNumbers].map(key => [key, instance[key] ?? 0])),
    reinstallLimit: instance.reinstallLimit ?? null,
    firewallEnabled: Boolean(instance.firewallEnabled),
    configuration: { ...instance.configuration },
    expiresAt: localDateTime(instance.expiresAt),
    remark: instance.remark || '',
    panelPassword: credentials.panelPassword || '',
    systemPassword: credentials.systemPassword || '',
  }
}

export function planInstanceEditorChanges(baseline, draft) {
  const changes = {}
  if (draft.remark !== baseline.remark)
    changes.remark = draft.remark
  if (draft.expiresAt !== baseline.expiresAt)
    changes.expiresAt = draft.expiresAt ? new Date(draft.expiresAt).toISOString() : null
  for (const field of ['panelPassword', 'systemPassword']) {
    if (draft[field] && draft[field] !== baseline[field])
      changes[field] = draft[field]
  }
  const recovery = Object.fromEntries(recoveryNumbers.map(key => [key, Number(draft[key])]))
  if (draft.reinstallLimit !== null && draft.reinstallLimit !== undefined && draft.reinstallLimit !== '') {
    const reinstallLimit = Number(draft.reinstallLimit)
    if (reinstallLimit !== baseline.reinstallLimit)
      recovery.reinstallLimit = reinstallLimit
  }
  if ('reinstallLimit' in recovery || recoveryNumbers.some(key => recovery[key] !== baseline[key]))
    changes.recovery = recovery

  const configuration = Object.fromEntries(Object.entries(draft.configuration).filter(([key, value]) => value !== baseline.configuration[key]))
  const config = {}
  for (const key of configNumbers) {
    const value = Number(draft[key])
    if (value !== baseline[key])
      config[key] = value
  }
  if (draft.firewallEnabled !== baseline.firewallEnabled)
    config.firewallEnabled = draft.firewallEnabled
  if (Object.keys(configuration).length)
    config.configuration = configuration
  if (Object.keys(config).length) {
    changes.config = {
      cpu: Number(draft.cpu),
      memoryMB: Number(draft.memoryMB),
      diskGB: Number(draft.diskGB),
      ...config,
    }
  }
  return changes
}
