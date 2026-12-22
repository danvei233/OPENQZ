const root = '/api/v1/admin'
const instance = id => `/instances/${encodeURIComponent(id)}`

export function createAdminApi({ getToken, onExpired, fetcher = fetch }) {
  async function request(path, { body, authenticated = true, method, cache, signal } = {}) {
    const headers = { 'Accept': 'application/json', 'Accept-Language': 'zh-CN' }
    const token = authenticated && getToken?.()
    if (token)
      headers.Authorization = `Bearer ${token}`
    const multipart = body instanceof FormData
    if (body !== undefined && !multipart)
      headers['Content-Type'] = 'application/json'
    let response
    try {
      response = await fetcher(`${root}${path}`, {
        method: method || (body === undefined ? 'GET' : 'POST'),
        headers,
        body: body === undefined ? undefined : multipart ? body : JSON.stringify(body),
        ...(cache ? { cache } : {}),
        ...(signal ? { signal } : {}),
      })
    }
    catch {
      throw new Error('连接管理服务失败，请检查网络后重试。')
    }
    const result = path.startsWith('/managed-hosts/') && body?.action === 'media.list' && response.text
      ? await response.text().then(text => JSON.parse(text.replace(/("id"\s*:\s*)(\d{16,})(?=\s*[,}])/g, '$1"$2"'))).catch(() => null)
      : await response.json().catch(() => null)
    if (!response.ok) {
      if (authenticated && response.status === 401 && getToken?.() === token)
        onExpired?.()
      const error = new Error(result?.error || `请求失败（HTTP ${response.status}）`)
      error.status = response.status
      throw error
    }
    if (result === null && response.status !== 204)
      throw new Error('管理服务返回了无效结果。')
    return result
  }
  const post = (path, body) => request(path, { body })
  return {
    login: body => request('/login', { body, authenticated: false }),
    nodes: () => request('/nodes'),
    managedHosts: () => request('/managed-hosts', { cache: 'no-store' }),
    certificates: () => request('/managed-hosts/certificates', { cache: 'no-store' }),
    saveIssuer: body => request('/managed-hosts/certificates/issuer', { method: 'PUT', body }),
    saveCertificate: (id, body) => request(`/managed-hosts/certificates/${encodeURIComponent(id)}`, { method: 'PUT', body }),
    distributeCertificate: (id, revision) => post(`/managed-hosts/certificates/${encodeURIComponent(id)}/distribute`, { revision }),
    pairHost: (code, placement = {}) => post('/managed-hosts/pair', { ...placement, code }),
    lineImages: id => request(`/resources/lines/${encodeURIComponent(id)}/images`, { cache: 'no-store' }),
    hostPairing: id => request(`/managed-hosts/pair/${encodeURIComponent(id)}`, { cache: 'no-store' }),
    hostAvailability: id => request(`/managed-hosts/${encodeURIComponent(id)}/availability`, { cache: 'no-store' }),
    hostSample: id => request(`/managed-hosts/${encodeURIComponent(id)}/sample`, { method: 'POST' }),
    hostConsoleSession: id => request(`/managed-hosts/${encodeURIComponent(id)}/console-session`, { method: 'POST' }),
    hostRemote: (host, vm, kind) => post(`/managed-hosts/${encodeURIComponent(host)}/machines/${encodeURIComponent(vm)}/remote/${kind}`, {}),
    hostTemplates: id => request(`/managed-hosts/${encodeURIComponent(id)}/templates`, { cache: 'no-store' }),
    hostQuery: (id, operation) => post(`/managed-hosts/${encodeURIComponent(id)}/query`, operation),
    submitHostTask: (id, body) => post(`/managed-hosts/${encodeURIComponent(id)}/tasks`, body),
    hostResourceIDs: (id, count) => post(`/managed-hosts/${encodeURIComponent(id)}/resource-ids`, { count }),
    hostTasks: (id, before = 0) => request(`/managed-hosts/${encodeURIComponent(id)}/tasks?before=${encodeURIComponent(before)}&limit=50`, { cache: 'no-store' }),
    hostTask: (id, task) => request(`/managed-hosts/${encodeURIComponent(id)}/tasks/${encodeURIComponent(task)}`, { cache: 'no-store' }),
    setHostName: (id, name) => request(`/managed-hosts/${encodeURIComponent(id)}/name`, { body: { name }, method: 'PUT' }),
    setHostPlacement: (id, body) => request(`/managed-hosts/${encodeURIComponent(id)}/placement`, { body, method: 'PUT' }),
    unbindHost: id => request(`/managed-hosts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    nodeCredentials: id => request(`/nodes/${encodeURIComponent(id)}/credentials`, { cache: 'no-store' }),
    nodeMonitor: id => request(`/nodes/${encodeURIComponent(id)}/monitor`),
    nodeNetworkMonitor: id => request(`/nodes/${encodeURIComponent(id)}/network-monitor`),
    reapplyNodeNetworkRules: id => request(`/nodes/${encodeURIComponent(id)}/network-rules/reapply`, { method: 'POST' }),
    availableInstancePorts: (id, keyword = '') => request(`/instances/${encodeURIComponent(id)}/network/ports/available?keyword=${encodeURIComponent(keyword)}`),
    createNode: body => post('/nodes', body),
    updateNode: (id, body) => request(`/nodes/${encodeURIComponent(id)}`, { method: 'PUT', body }),
    deleteNode: id => request(`/nodes/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    customers: () => request('/customers'),
    createCustomer: body => post('/customers', body),
    updateCustomer: (id, body) => request(`/customers/${encodeURIComponent(id)}`, { method: 'PUT', body }),
    deleteCustomer: id => request(`/customers/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    admins: () => request('/admins'),
    createAdmin: body => post('/admins', body),
    updateAdmin: (id, body) => request(`/admins/${encodeURIComponent(id)}`, { method: 'PUT', body }),
    deleteAdmin: id => request(`/admins/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    recycledAdmins: () => request('/admins/recycle'),
    restoreAdmin: id => request(`/admins/${encodeURIComponent(id)}/restore`, { method: 'POST' }),
    purgeAdmin: id => request(`/admins/${encodeURIComponent(id)}/purge`, { method: 'DELETE' }),
    roles: () => request('/roles'),
    createRole: body => post('/roles', body),
    updateRole: (id, body) => request(`/roles/${encodeURIComponent(id)}`, { method: 'PUT', body }),
    deleteRole: id => request(`/roles/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    recycledRoles: () => request('/roles/recycle'),
    restoreRole: id => request(`/roles/${encodeURIComponent(id)}/restore`, { method: 'POST' }),
    purgeRole: id => request(`/roles/${encodeURIComponent(id)}/purge`, { method: 'DELETE' }),
    permissions: () => request('/permissions'),
    auditLogs: (offset = 0, actor = '') => request(`/audit-logs?offset=${offset}&actor=${encodeURIComponent(actor)}`),
    clearAuditLogs: () => request('/audit-logs', { method: 'DELETE' }),
    me: () => request('/me'),
    changeOwnPassword: body => request('/me/password', { method: 'PUT', body }),
    listResources: kind => request(`/resources/${encodeURIComponent(kind)}`),
    createResource: (kind, body) => post(`/resources/${encodeURIComponent(kind)}`, body),
    createResourcesBatch: (kind, body) => post(`/resources/${encodeURIComponent(kind)}/batch`, body),
    updateResource: (kind, id, body) => request(`/resources/${encodeURIComponent(kind)}/${encodeURIComponent(id)}`, { method: 'PUT', body }),
    deleteResource: (kind, id) => request(`/resources/${encodeURIComponent(kind)}/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    expirySettings: () => request('/settings/expiry'),
    saveExpirySettings: body => request('/settings/expiry', { method: 'PUT', body }),
    siteSettings: () => request('/settings/site'),
    systemUpdate: () => request('/system-update', { cache: 'no-store', signal: AbortSignal.timeout(10000) }),
    checkSystemUpdate: () => post('/system-update/check', {}),
    enrollSystemUpdate: body => post('/system-update/enroll', body),
    saveSystemUpdate: body => post('/system-update/settings', body),
    installSystemUpdate: body => post('/system-update/install', body),
    rollbackSystemUpdate: body => post('/system-update/rollback', body),
    lightboatSettings: () => request('/settings/lightboat', { cache: 'no-store' }),
    saveLightboatSettings: body => request('/settings/lightboat', { method: 'PUT', body }),
    saveSiteSettings: body => request('/settings/site', { method: 'PUT', body }),
    uploadSiteImage: (file) => {
      const body = new FormData()
      body.append('image', file)
      return post('/settings/site-images', body)
    },
    instances: () => request('/instances'),
    instanceNetworkCandidates: (nodeId, host, network) => request(`/instances/network-candidates?nodeId=${encodeURIComponent(nodeId)}${host && network ? `&hostId=${encodeURIComponent(host)}&networkId=${encodeURIComponent(network)}` : ''}`, { cache: 'no-store' }),
    createInstance: body => post('/instances', body),
    instanceImages: id => request(`${instance(id)}/images`, { cache: 'no-store' }),
    instance: id => request(instance(id)),
    instanceCredentials: id => request(`${instance(id)}/credentials`, { cache: 'no-store' }),
    updateInstancePanelPassword: (id, password) => post(`${instance(id)}/panel-password`, { password }),
    updateInstanceSystemPassword: (id, password) => post(`${instance(id)}/system-password`, { password }),
    createInstanceEmbedSession: id => request(`${instance(id)}/embed-session`, { method: 'POST' }),
    instanceNetwork: id => request(`${instance(id)}/network`),
    resetInstanceNetwork: id => request(`${instance(id)}/network/reset`, { method: 'POST' }),
    changeInstanceIP: (id, action, resourceId) => post(`${instance(id)}/network/ips`, { action, resourceId }),
    instanceNetworkRules: id => request(`${instance(id)}/network/rules`),
    addInstanceNetworkRule: (id, body) => post(`${instance(id)}/network/rules`, body),
    removeInstanceNetworkRule: (id, ruleId) => request(`${instance(id)}/network/rules/${encodeURIComponent(ruleId)}`, { method: 'DELETE' }),
    reapplyInstanceNetworkRule: (id, ruleId, sourcePort = '') => post(`${instance(id)}/network/rules/${encodeURIComponent(ruleId)}/reapply`, { sourcePort }),
    updateInstance: (id, body) => request(instance(id), { method: 'PUT', body }),
    updateInstanceConfig: (id, body) => request(`${instance(id)}/config`, { method: 'PUT', body }),
    setRecoveryPointLimits: (id, body) => request(`${instance(id)}/recovery-limits`, { method: 'PUT', body }),
    deleteInstance: id => request(instance(id), { method: 'DELETE' }),
    instanceTasks: id => request(`${instance(id)}/tasks`),
    migrateInstance: (id, body) => request(`${instance(id)}/migration`, { method: 'POST', body }),
    cancelMigration: id => request(`${instance(id)}/migration/cancel`, { method: 'POST' }),
    setInstanceExpiry: (id, expiresAt) => request(`${instance(id)}/expiry`, { method: 'PUT', body: { expiresAt } }),
    releaseInstanceExpiry: id => request(`${instance(id)}/expiry/release`, { method: 'POST' }),
    assign: (id, customerId) => post(`${instance(id)}/assignment`, { customerId }),
    act: (id, body) => post(`${instance(id)}/actions`, body),
    tasks: () => request('/tasks'),
  }
}
