import { getNetworkRuleState, getNetworkRuleLimit, getRuleCreationRestriction } from './networkRulePresentation.js'
import { sameOpenQzId } from '../../../openqz-id.mjs'

const sessionKey = 'openqz.portal.session.v1'
const selectedKey = 'openqz.portal.selected-instance'

const clone = (value) => JSON.parse(JSON.stringify(value))
const labels = {
  provisioning: '开通中',
  running: '运行中',
  stopped: '已关机',
  suspended: '已停用',
  locked: '锁定',
  recreating: '重建中',
  migrating: '迁移中',
  deleting: '删除中',
  reinstalling: '重装中',
  failed: '异常',
  unknown: '状态未知',
}
export function stateText(state) {
  return labels[state] || state || labels.unknown
}
const numericStates = { running: 2, stopped: 3, provisioning: 1, reinstalling: 4, failed: 5 }
const finiteSample = (value) => {
  if (typeof value !== 'number' && (typeof value !== 'string' || !value.trim())) return null
  const number = Number(value)
  return Number.isFinite(number) && number >= 0 ? number : null
}
const roundSample = (value, divisor = 1) => value == null ? null : Math.round(value / divisor)

export function displayNodeTaskMessage(message, state) {
  const text = typeof message === 'string' ? message.trim() : ''
  if (state === 'unknown') {
    if (!text) return '节点未返回有效应答'
    // Stored tasks may still have wording produced by an older master.
    return text
      .replace(/^(?:节点应答结果待确认|电源操作结果待确认)(?:，请(?:检查节点和回执|核实(?:节点的实际执行记录|网络规则)))?/, '节点未返回有效应答')
      .replace(/^节点操作结果待核实(?:，请核实后重新提交设置)?/, '节点未返回有效应答')
      .replace(/(步骤登记失败|规则状态登记失败)，请核实(?:后处理|任务结果)/, '$1')
  }
  if (state === 'unverified') {
    return text.replace(/，请核实原规则$/, '').replace(/^旧版规则字段需核实/, '旧版规则字段不完整')
  }
  return text
}

function asScreenPreview(picture) {
  if (picture == null || (typeof picture === 'string' && !picture.trim())) return ''
  const invalid = () => new Error('节点返回的屏幕图片格式异常。')
  if (typeof picture !== 'string' || picture.length > 2 * 1024 * 1024) throw invalid()
  const encoded = picture.trim().replace(/^data:image\/(?:png|jpe?g|webp);base64,/i, '').replace(/\s/g, '')
  if (!/^[A-Za-z0-9+/]+={0,2}$/.test(encoded) || encoded.length % 4 === 1) throw invalid()
  let header
  try { header = atob(encoded.slice(0, 16)) } catch { throw invalid() }
  const mime = header.startsWith('\x89PNG\r\n\x1a\n') ? 'png'
    : header.startsWith('\xff\xd8\xff') ? 'jpeg'
      : header.startsWith('RIFF') && header.slice(8, 12) === 'WEBP' ? 'webp' : ''
  if (!mime) throw invalid()
  return `data:image/${mime};base64,${encoded}`
}

function readSession() {
  try {
    const session = JSON.parse(window.localStorage.getItem(sessionKey) || 'null')
    return session && typeof session.token === 'string' ? session : null
  } catch {
    return null
  }
}

function selectedInstanceId() {
  try { return window.localStorage.getItem(selectedKey) || '' } catch { return '' }
}

export function createOpenQzAdapter({
  mode = 'portal',
  getSession = readSession,
  getInstanceId = selectedInstanceId,
  onExpired = () => {
    window.localStorage.removeItem(sessionKey)
    window.location.reload()
  },
  onLoaded = () => {},
  onInitialLoadFailed = () => {},
} = {}) {
const root = `/api/v1/${mode === 'admin' ? 'admin' : 'portal'}`
let currentPayload = null
let reinstallImages = []
let imageRequest = 0
let networkResponse = null
const rulePage = { port: 'port', firewall: 'strategy', domain: 'site' }

async function request(path, { method = 'GET', body, signal, retryOnRotation = true } = {}) {
  const session = getSession()
  if (!session) throw new Error('登录已失效，请重新登录。')
  let response
  try {
    response = await fetch(`${root}${path}`, {
      method,
      cache: 'no-store',
      ...(signal ? { signal } : {}),
      headers: {
        Accept: 'application/json',
        Authorization: `Bearer ${session.token}`,
        ...(body ? { 'Content-Type': 'application/json' } : {}),
      },
      ...(body ? { body: JSON.stringify(body) } : {}),
    })
  } catch (error) {
    if (signal?.aborted) throw error
    throw new Error('连接 OpenQZ 服务失败，请稍后刷新。')
  }
  const result = await response.json().catch(() => null)
  if (response.status === 401) {
    const activeToken = getSession()?.token
    if (activeToken === session.token) onExpired(session.token)
    else if (mode === 'admin' && activeToken && method === 'GET' && retryOnRotation) {
      return request(path, { method, body, signal, retryOnRotation: false })
    }
    throw new Error('登录已失效，请重新登录。')
  }
  if (!response.ok) {
    throw Object.assign(new Error(result?.error || `请求失败（${response.status}）。`), { status: response.status })
  }
  return result
}

function powerState(state) {
  if (state === 'running') return 'running'
  if (state === 'stopped' || state === 'suspended') return 'stopped'
  if (state === 'failed') return 'error'
  return 'pending'
}

function mapNetwork(network = {}, configuration = {}, details = {}) {
  const nat = [true, 1, '1', 'true'].includes(configuration.is_nat)
  const nics = ['eth1', 'ipv4', 'ipv6', 'eth2']
    .map((key) => [key, network?.[key]]).filter(([, value]) => value)
  for (const [key, nic] of [...nics]) {
    for (const address of nic.attachip || []) nics.push([key === 'eth2' ? 'eth2' : 'attached', address])
  }
  const assignedPublic = details.publicAddress || ''
  const isPrivate = (value = '') => /^(?:10\.|127\.|169\.254\.|192\.168\.|172\.(?:1[6-9]|2\d|3[01])\.|100\.(?:6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.|(?:fc|fd|fe[89ab])[0-9a-f]*:|::1$)/i.test(value)
  const directPublic = ([key, nic]) => key !== 'eth2'
    ? (!isPrivate(nic.public_ip) && nic.public_ip) || ((!nat || ['ipv6', 'attached'].includes(key)) && !isPrivate(nic.ip) ? nic.ip : '') : ''
  const publicAddress = assignedPublic || nics.map(directPublic).find(Boolean) || ''
  let publicShown = false
  const rows = nics.map(([key, { ip, public_ip, netmask, gateway }]) => {
    const primaryNic = key === 'eth1' || key === 'ipv4'
    const external = key === 'eth2' ? '' : (primaryNic && nat && assignedPublic && !publicShown ? assignedPublic : !isPrivate(public_ip) && public_ip)
    const privateNic = key === 'eth2' || (!external && isPrivate(ip))
    if (external === publicAddress || (!nat && ip === publicAddress)) publicShown = true
    const localNat = primaryNic && (nat || (external && external !== ip))
    return {
      ...(external ? { primary: `外部 IP：${external}` }
        : ip && !localNat ? { primary: `${privateNic ? '私网 IP' : 'IP'}：${ip}` } : {}),
      ...(localNat && ip && ip !== external ? { secondary: `NAT IP：${ip}` } : {}),
      ...(netmask ? { mask: `子网掩码：${netmask}` } : {}),
      ...(gateway ? { gateway: `网关：${gateway}` } : {}),
    }
  }).filter((row) => Object.keys(row).length)
  if (assignedPublic && !publicShown && !rows.some((row) => row.primary === `IP：${assignedPublic}`)) {
    rows.unshift({ primary: `外部 IP：${assignedPublic}` })
  }
  return {
    publicAddress,
    remoteAddress: details.remoteAddress || (nat ? '' : publicAddress),
    tables: rows.length ? [{ title: '分配 IP 列表', columns: ['primary', 'secondary', 'mask', 'gateway'], rows }] : [],
  }
}

function mapInstance(instance) {
  const state = instance.state || 'unknown'
  const memoryGB = Number(instance.memoryMB || 0) / 1024
  const expireDate = instance.expiresAt ? new Date(instance.expiresAt).toLocaleString('zh-CN') : '未设置'
  const details = instance.console || {}
  const network = mapNetwork(instance.network, instance.configuration, details)
  const trafficUsage = [
    ['上行流量', finiteSample(details.trafficUpMB)],
    ['下行流量', finiteSample(details.trafficDownMB)],
  ].filter(([, value]) => value !== null).map(([label, value]) => ({
    primary: `${label}：`, secondary: `月使用：${value} MB`,
  }))
  if (trafficUsage.length) {
    network.tables.push({ title: '流量使用情况', columns: ['primary', 'secondary'], rows: trafficUsage })
  }
  const reinstallUsed = finiteSample(instance.reinstallUsed ?? details.reinstallUsed)
  const reinstallLimit = finiteSample(instance.reinstallLimit ?? details.reinstallLimit)
  const limits = {
    portMapping: instance.portLimit, snapshot: instance.snapshotLimit, backup: instance.backupLimit,
    firewall: instance.firewallEnabled ? null : 0, domain: instance.domainLimit,
  }
  const quotas = Object.fromEntries(Object.entries(limits).map(([key, total]) => [
    key, { used: details.usage?.[key] ?? null, total: total == null ? null : Number(total) || 0 },
  ]))
  const quickLinks = [
    ['port', 'portMapping', '端口映射', 'BranchesOutlined'], ['snapshot', 'snapshot', '快照', 'CameraOutlined'],
    ['backup', 'backup', '备份', 'CopyOutlined'], ['firewall', 'firewall', '安全策略', 'SafetyCertificateOutlined'],
  ].map(([key, quota, title, icon]) => ({
    key, title, icon, action: '查看详情',
    subtitle: quota === 'firewall' ? `数目：${quotas[quota].used ?? '—'}` : `数目：${quotas[quota].used ?? '—'}/${quotas[quota].total ?? '—'}`,
  }))
  const windows = String(instance.osType || '').toLowerCase().includes('windows')
  const remote = {
    key: windows ? 'rdp' : 'ssh',
    name: windows ? '本地 RDP' : 'SSH 远程',
    description: windows ? '使用系统自带远程桌面客户端连接云主机。' : '使用本地 SSH 客户端登录云主机。',
    actionLabel: windows ? '远程桌面' : '复制命令',
    primary: true, enabled: Boolean(network.remoteAddress), stateText: '默认',
  }
  const webRemote = details.webRemote === true
  const vncAvailable = webRemote || !(details.controllerVersion === '新的' && instance.virtualType === 'hyperv')
  return {
    host: {
      id: instance.id,
      name: instance.name,
      state: numericStates[state] || 0,
      status: stateText(state),
      controllerVersion: details.controllerVersion || '青州',
      webRemote,
      powerState: powerState(state),
      osName: details.osName || instance.os || '',
      osType: instance.osType || '',
      virtualType: instance.virtualType || '',
      monitorHistorySupported: details.monitorHistorySupported === true,
      cpu: Number(instance.cpu) || 0,
      memory: memoryGB,
      memoryMB: Number(instance.memoryMB) || 0,
      disk: Number(instance.diskGB) || 0,
      bandwidth: Number(instance.configuration?.bandwidth) || 0,
      bandwidthIn: Number(instance.configuration?.bandwidth_in) || 0,
      areaName: details.areaName || instance.areaName || '—',
      lineName: details.lineName || instance.lineName || '—',
      buyDate: instance.openedAt ? new Date(instance.openedAt).toLocaleDateString('zh-CN') : '',
      expireDate,
      expiryAction: instance.expiryAction || '',
      networkDisabled: Boolean(instance.networkDisabled),
      remoteAddress: network.remoteAddress,
      publicIp: network.publicAddress,
      panelUser: instance.name,
      traffic: details.traffic ?? '',
      systemPassword: '',
      panelPassword: '',
      image: '',
      panelTitle: 'OpenQZ 云主机控制台',
    },
    brand: { consoleTitle: '云主机控制台', consoleLogo: '' },
    quotas,
    monitors: { cpu: [], memory: [], io: [], network: [], networkDown: [], labels: [] },
    quickLinks,
    portableActions: [
      ...(vncAvailable ? [{ key: 'vnc', label: webRemote ? '控制台' : 'VNC', icon: 'DesktopOutlined' }] : []),
      { key: 'rescue', label: '快速救援', icon: 'ToolOutlined' },
      { key: 'download', label: '一键远程', icon: 'ArrowRightOutlined' },
      { key: 'share', label: '一键分享', icon: 'ShareAltOutlined' },
    ],
    pages: {
      reinstall: {
        quota: reinstallUsed !== null && reinstallLimit !== null ? `${reinstallUsed}/${reinstallLimit}` : '—',
        cards: [],
      },
      iso: {
        isoOptions: [],
        isoListSupported: null,
        bootOptions: ['IDE', 'CD'],
        currentBoot: instance.bootMode || 'IDE',
        currentIso: instance.mountedISO || '',
      },
      network: { tables: network.tables, trafficLimit: details.traffic ?? '' },
      vnc: { primaryMethods: [
        ...(webRemote ? [
          { key: 'vnc', name: instance.virtualType === 'hyperv' ? 'Hyper-V 控制台' : 'PVE 控制台', description: '查看虚拟机屏幕和启动过程。', actionLabel: '打开控制台', enabled: true, stateText: '控制台' },
          { key: 'web', name: windows ? 'Web RDP' : 'Web SSH', description: windows ? '使用系统账号登录远程桌面。' : '使用浏览器登录 SSH 终端。', actionLabel: '网页连接', enabled: true, stateText: '系统登录' },
        ] : vncAvailable
          ? [{ key: 'vnc', name: 'Web VNC', description: '通过网页连接远程控制台。', actionLabel: '打开 VNC', enabled: true, stateText: '控制台' }]
          : [{ key: 'vnc', name: 'Web VNC', description: '暂无 VNC', actionLabel: '暂无 VNC', enabled: false, stateText: '暂无' }]),
        remote,
      ] },
      port: { rows: [], total: quotas.portMapping.total, primaryIp: network.publicAddress },
      snapshot: { rows: [], total: Number(instance.snapshotLimit) || 0 },
      backup: { rows: [], total: Number(instance.backupLimit) || 0 },
      strategy: { rows: [], count: 0 },
      site: { rows: [], used: 0, total: quotas.domain.total, primaryIp: network.publicAddress },
    },
  }
}

async function loadCurrentInstance({ snapshot = false } = {}) {
  const id = getInstanceId()
  if (!id) {
    currentPayload = null
    networkResponse = null
    return null
  }
  const instance = await request(`/instances/${encodeURIComponent(id)}${snapshot ? '?view=snapshot' : ''}`)
  if (!sameOpenQzId(instance.id, id) || !sameOpenQzId(getInstanceId(), id)) throw new Error('实例详情与当前选择不匹配，请刷新。')
  const previous = sameOpenQzId(currentPayload?.host?.id, id) ? currentPayload : null
  if (!previous) {
    reinstallImages = []
    networkResponse = null
  }
  const fresh = mapInstance(instance)
  if (snapshot && ['running', 'stopped', 'suspended'].includes(instance.state)) {
    fresh.host.status = '同步中'
    fresh.host.powerState = 'pending'
    fresh.host.state = 0
  }
  if (previous) {
    fresh.pages.reinstall.cards = previous.pages.reinstall.cards
    fresh.pages.iso.isoOptions = previous.pages.iso.isoOptions
    fresh.pages.iso.isoListSupported = previous.pages.iso.isoListSupported
    for (const key of ['port', 'strategy', 'site', 'snapshot', 'backup']) {
      fresh.pages[key].rows = previous.pages[key].rows
      if (previous.pages[key].meta) fresh.pages[key].meta = previous.pages[key].meta
    }
  }
  currentPayload = fresh
  return currentPayload
}

function scopedInstance() {
  const id = getInstanceId()
  if (!sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('请先加载当前云主机。')
  return { id, path: `/instances/${encodeURIComponent(id)}` }
}

function assertCurrentInstance(id) {
  if (!sameOpenQzId(getInstanceId(), id) || !sameOpenQzId(currentPayload?.host?.id, id)) {
    throw new Error('当前实例已切换。')
  }
}

async function getNetworkRules() {
  const { id, path } = scopedInstance()
  const result = await request(`${path}/network/rules`)
  assertCurrentInstance(id)
  networkResponse = result
  return result
}

function mapNetworkRule({ id, state, message, rule }) {
  const system = rule.legacySystem === true
  const presentation = getNetworkRuleState(state)
  const removable = !system && presentation.removable === true
  const base = {
    id, state, message: displayNodeTaskMessage(message, state), removable, editable: removable && state === 'ready', countsTowardQuota: rule.kind !== 'port' || !system,
    stateLabel: state === 'ready' ? '' : presentation.label, stateColor: presentation.color,
  }
  if (rule.kind === 'port') return {
    ...base, name: rule.name || '', sport: Number(rule.sourcePort) || null, dport: Number(rule.destinationPort) || null,
    publicIp: rule.legacyPublicAddress || currentPayload.host.publicIp,
    kind: system ? '系统创建' : '自定义',
  }
  if (rule.kind === 'firewall') return {
    ...base, direction: rule.direction, method: rule.method, protocol: rule.protocol,
    start_port: rule.port, start_ip: rule.ip, priority: rule.priority,
  }
  return { ...base, domain: rule.domain }
}

function getNetworkRuleMeta(kind) {
  const limit = getNetworkRuleLimit(networkResponse, kind)
  const rows = (networkResponse?.rules || []).filter((row) => row.rule?.kind === kind)
  const used = rows.filter(({ rule }) => kind !== 'port' || !rule.legacySystem).length
  return {
    limit, used, busy: networkResponse?.busy === true,
    creationRestriction: networkResponse ? getRuleCreationRestriction(networkResponse, kind, used) : '正在读取规则配置信息。',
  }
}

async function refreshNetworkRules(kind) {
  const result = await getNetworkRules()
  const rows = (result.rules || []).filter((row) => row.rule?.kind === kind).map(mapNetworkRule)
  const meta = getNetworkRuleMeta(kind)
  const page = currentPayload.pages[rulePage[kind]]
  Object.assign(page, { rows, meta })
  if (meta.limit !== null) page.total = meta.limit
  return rows
}

function requireNetworkSuccess(task) {
  if (task?.state === 'succeeded') return
  const rejected = task?.state === 'failed'
  const message = displayNodeTaskMessage(task?.message, task?.state)
  throw Object.assign(new Error(message || (rejected ? '网络规则操作失败。'
    : task?.state === 'pending' ? '网络规则操作已提交，节点处理中。' : '任务响应缺少有效状态。')), {
    rejected,
  })
}

async function createNetworkRule(definition) {
  const { id, path } = scopedInstance()
  const task = await request(`${path}/network/rules`, { method: 'POST', body: definition })
  assertCurrentInstance(id)
  return task
}

async function deleteNetworkRule(ruleId) {
  const { id, path } = scopedInstance()
  if (!ruleId) throw new Error('请先选择网络规则。')
  const task = await request(`${path}/network/rules/${encodeURIComponent(ruleId)}`, { method: 'DELETE' })
  assertCurrentInstance(id)
  return task
}

async function addNetworkRule(definition) {
  requireNetworkSuccess(await createNetworkRule(definition))
}

const portDefinition = ({ name, sport, dport }) => ({
  kind: 'port', name, sourcePort: String(sport || ''), destinationPort: String(dport),
})
const firewallDefinition = ({ direction, method, protocol, port, ip, priority }) => ({
  kind: 'firewall', direction, method, protocol, port, ip, priority: String(priority || 1000),
})
const domainDefinition = ({ domain }) => ({ kind: 'domain', domain })

async function updateNetworkRule(kind, ruleId, input) {
  const { id } = scopedInstance()
  const { rules = [] } = await getNetworkRules()
  const previous = rules.find((item) => sameOpenQzId(item.id, ruleId) && item.rule?.kind === kind)
  if (previous?.state !== 'ready' || previous.rule.legacySystem) throw new Error('请刷新后选择已生效的自定义规则。')
  const next = ({ port: portDefinition, firewall: firewallDefinition, domain: domainDefinition })[kind](input)
  const old = previous.rule
  if (kind === 'domain' && old.domain === next.domain) return refreshNetworkRules(kind)
  const meta = getNetworkRuleMeta(kind)
  const addFirst = kind === 'firewall' || (meta.limit !== null && meta.used < meta.limit
    && (kind === 'domain' || old.sourcePort !== next.sourcePort))
  if (addFirst) {
    await addNetworkRule(next)
    assertCurrentInstance(id)
    try {
      requireNetworkSuccess(await deleteNetworkRule(ruleId))
    } catch (error) {
      throw new Error(`新规则已生效；删除原规则：${error.message}`)
    }
  } else {
    requireNetworkSuccess(await deleteNetworkRule(ruleId))
    assertCurrentInstance(id)
    try {
      await addNetworkRule(next)
    } catch (error) {
      if (error.rejected || [400, 403, 404, 409, 422].includes(error.status)) {
        assertCurrentInstance(id)
        try {
          await addNetworkRule(old)
        } catch (rollbackError) {
          throw new Error(`新规则保存失败，恢复原规则时收到以下反馈：${rollbackError.message}`)
        }
        throw new Error(`原规则已恢复：${error.message}`)
      }
      throw new Error(`原规则已删除，新规则未确认生效：${error.message}`)
    }
  }
  return refreshNetworkRules(kind)
}

async function removeNetworkRules(kind, ids) {
  const { id } = scopedInstance()
  const { rules = [] } = await getNetworkRules()
  const selected = [...new Set(ids.map(String))].map((ruleId) => {
    const existing = rules.find((row) => sameOpenQzId(row.id, ruleId) && row.rule?.kind === kind)
    if (!existing) throw new Error('找不到选中的规则，请刷新。')
    if (existing.rule.legacySystem) throw new Error('系统创建的条目仅供查看。')
    if (!getNetworkRuleState(existing.state).removable) {
      throw new Error(displayNodeTaskMessage(existing.message, existing.state) || getNetworkRuleState(existing.state).label)
    }
    return existing.id
  })
  for (const ruleId of selected) {
    assertCurrentInstance(id)
    requireNetworkSuccess(await deleteNetworkRule(ruleId))
  }
  return refreshNetworkRules(kind)
}

function recoveryPath(kind) {
  return `${scopedInstance().path}/recovery-points/${kind}`
}

async function findPortMappingCandidates(keywords = '') {
  const { id, path } = scopedInstance()
  const query = new URLSearchParams({ keyword: String(keywords).trim(), limit: '5' })
  const result = await request(`${path}/network/ports/available?${query}`)
  assertCurrentInstance(id)
  return Array.isArray(result) ? result.map(Number).filter((port) => Number.isInteger(port) && port >= 1 && port <= 65535) : []
}

async function refreshRecoveryPoints(kind) {
  const { id } = scopedInstance()
  const rows = await request(recoveryPath(kind))
  assertCurrentInstance(id)
  const states = { creating: 1, ready: 2, failed: 3, restoring: 4, deleting: 5 }
  const mapped = (Array.isArray(rows) ? rows : []).map((row) => ({
    id: row.id,
    name: row.label || row.name,
    state: states[row.state] || 6,
    ...(!states[row.state] ? { stateText: '状态未知' } : {}),
    create_time: new Date(row.createdAt).toLocaleString('zh-CN'),
    source: row.sourceNodeName || row.sourceNodeId || '来源未记录',
    sourcePath: row.sourcePath || '',
  }))
  currentPayload.pages[kind].rows = mapped
  return mapped
}

function requireAcceptedTask(task) {
  if (task?.state === 'pending' || task?.state === 'succeeded') return
  if (task?.state === 'failed') throw new Error(displayNodeTaskMessage(task.message, task.state) || '操作失败。')
  if (task?.state === 'unknown') throw new Error(displayNodeTaskMessage(task.message, task.state))
  throw new Error('任务响应缺少有效状态。')
}

async function recoveryAction(kind, action, id) {
  const { id: instanceId } = scopedInstance()
  let path = recoveryPath(kind)
  if (id) path += `/${encodeURIComponent(id)}`
  if (action === 'restore') path += '/restore'
  const task = await request(path, { method: action === 'remove' ? 'DELETE' : 'POST' })
  assertCurrentInstance(instanceId)
  requireAcceptedTask(task)
  return refreshRecoveryPoints(kind)
}

async function deleteRecoveryPoints(kind, ids) {
  const { id: instanceId } = scopedInstance()
  for (const id of ids) {
    assertCurrentInstance(instanceId)
    let rows = await recoveryAction(kind, 'remove', id)
    for (let attempt = 0; attempt <= 120; attempt += 1) {
      const row = rows.find((point) => sameOpenQzId(point.id, id))
      if (!row) break
      if (row.state !== 5) throw new Error(`删除 ${row.name} 失败。`)
      if (attempt === 120) throw new Error('删除任务仍在处理，请稍后刷新。')
      await new Promise((resolve) => setTimeout(resolve, 1000))
      assertCurrentInstance(instanceId)
      rows = await refreshRecoveryPoints(kind)
    }
  }
  return refreshRecoveryPoints(kind)
}

async function postAction(action, extra = {}) {
  const { id, path } = scopedInstance()
  const result = await request(`${path}/actions`, {
    method: 'POST',
    body: { action, ...extra },
  })
  assertCurrentInstance(id)
  requireAcceptedTask(result)
  if (currentPayload?.host) {
    if (result.state === 'pending') {
      const transition = {
        start: ['starting', '开机中'], stop: ['stopping', '关机中'], poweroff: ['stopping', '关机中'],
        restart: ['rebooting', '重启中'], reinstall: ['reinstalling', '重装中'],
      }[action]
      if (transition) [currentPayload.host.powerState, currentPayload.host.status] = transition
      currentPayload.host.state = action === 'reinstall' ? 4 : 1
    }
    currentPayload.lastTask = result
  }
  return result
}

return {
  bridge: { getConfig: () => ({ adapter: 'openqz', useMock: false }) },
  dashboard: {
    async getHomePayload(options) {
      try {
        const payload = await loadCurrentInstance(options)
        if (!payload) throw new Error('当前账号没有可管理的云主机。')
        onLoaded()
        return clone(payload)
      } catch (error) {
        onInitialLoadFailed()
        throw error
      }
    },
    async refreshEmbeddedPayload() {
      const payload = await loadCurrentInstance()
      return payload ? clone(payload) : null
    },
    async refreshState() {
      const payload = await loadCurrentInstance()
      if (!payload) throw new Error('当前账号没有可管理的云主机。')
      return {
        state: payload.host.state,
        status: payload.host.status,
        powerState: payload.host.powerState,
        remoteAddress: payload.host.remoteAddress,
      }
    },
    async getCredentials() {
      const id = getInstanceId()
      if (!id || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('请先加载当前云主机。')
      const credentials = await request(`/instances/${encodeURIComponent(id)}/credentials`)
      if (!sameOpenQzId(getInstanceId(), id) || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('当前实例已切换。')
      return {
        panelPassword: typeof credentials?.panelPassword === 'string' ? credentials.panelPassword : '',
        systemPassword: typeof credentials?.systemPassword === 'string' ? credentials.systemPassword : '',
      }
    },
    async connectGuestTerminal() {
      const { id, path } = scopedInstance()
      const send = (op, extra = {}) => request(`${path}/guest/terminal`, {
        method: 'POST', body: { op, ...extra },
      }).then(v => v.result)
      const { handle } = await send('open')
      try { assertCurrentInstance(id) } catch (error) {
        await send('close', { handle })
        throw error
      }
      const decoder = new TextDecoder()
      return {
        async read() {
          assertCurrentInstance(id)
          const v = await send('read', { handle })
          const bytes = Uint8Array.from(atob(v.data || ''), c => c.charCodeAt(0))
          return { output: decoder.decode(bytes, { stream: !v.eof }), closed: v.eof }
        },
        write(input) {
          assertCurrentInstance(id)
          const bytes = new TextEncoder().encode(input)
          if (bytes.length > 16384) throw Error('输入超过 16 KiB')
          return send('write', { handle, data: btoa(String.fromCharCode(...bytes)) })
        },
        resize(rows, cols) {
          assertCurrentInstance(id)
          return send('resize', { handle, rows: Math.min(rows, 500), cols: Math.min(cols, 1000) })
        },
        close: () => send('close', { handle }),
      }
    },
    async getGuestStatus() {
      const { id, path } = scopedInstance()
      const data = await request(`${path}/guest`)
      assertCurrentInstance(id)
      return data
    },
    async growGuestRoot() {
      const { id, path } = scopedInstance()
      const result = await request(`${path}/guest/grow-root`, { method: 'POST', body: { confirm: true } })
      assertCurrentInstance(id)
      return result
    },
    async getGuestFailover() {
      const { id, path } = scopedInstance()
      const data = await request(`${path}/guest/failover`)
      assertCurrentInstance(id)
      return data
    },
    async setGuestFailover(policy) {
      const { id, path } = scopedInstance()
      const data = await request(`${path}/guest/failover`, { method: 'PUT', body: policy })
      assertCurrentInstance(id)
      return data
    },
    async refreshMonitor() {
      const { id, path } = scopedInstance()
      const data = await request(`${path}/monitor`)
      assertCurrentInstance(id)
      if (!data || typeof data !== 'object' || Array.isArray(data)) throw new Error('OpenQZ 服务返回的监控数据格式异常。')
      const cpuStats = data.CpuStats ?? data.cpu
      const memoryStats = data.MemoryStats ?? data.mem ?? data.memory
      const cpu = finiteSample(typeof cpuStats === 'object' ? cpuStats?.Usage ?? cpuStats?.cpu : cpuStats)
      const memory = finiteSample(typeof memoryStats === 'object' ? memoryStats?.Usage ?? memoryStats?.memory : memoryStats)
      const io = finiteSample(data.diskIoMBps)
      let network = finiteSample(data.network)
      let networkDown = null
      if (Array.isArray(data.netflow) && data.netflow.length) {
        const latest = data.netflow.filter(Array.isArray).reduce((a, b) => !a || Number(a[0]) <= Number(b[0]) ? b : a, null)
        network = roundSample(finiteSample(latest?.[2]), 1024)
        networkDown = roundSample(finiteSample(latest?.[1]), 1024)
      } else if (Array.isArray(data.NetworkStats) && data.NetworkStats.length) {
        const samples = data.NetworkStats
        const flat = typeof samples[0] === 'number'
        network = finiteSample(flat ? samples[0] : samples.at(-1)?.[1])
        networkDown = finiteSample(flat ? samples[1] : samples.at(-1)?.[2])
      } else if (data.NetworkStats && typeof data.NetworkStats === 'object') {
        network = roundSample(finiteSample(data.NetworkStats.BytesSentPersec), 1024)
        networkDown = roundSample(finiteSample(data.NetworkStats.BytesReceivedPersec), 1024)
      }
      const metrics = { cpu: roundSample(cpu), memory: roundSample(memory), io, network: roundSample(network), networkDown: roundSample(networkDown) }
      const sampled = Object.values(metrics).some(Number.isFinite)
      return {
        ...Object.fromEntries(Object.entries(metrics).map(([key, value]) => [key, sampled ? [value] : []])),
        labels: sampled ? [new Date().toLocaleTimeString('zh-CN', { hour12: false })] : [],
      }
    },
    async getThumbnail({ signal } = {}) {
      const { id, path } = scopedInstance()
      const data = await request(`${path}/thumbnail`, { signal })
      assertCurrentInstance(id)
      return asScreenPreview(data?.pic)
    },
    async getMonitorHistory(metric) {
      if (!['cpu', 'memory', 'network'].includes(metric)) throw new Error('监控指标无效。')
      const { id, path } = scopedInstance()
      const data = await request(`${path}/history/${metric}`)
      assertCurrentInstance(id)
      if (data?.supported === false) throw new Error('此节点未开放历史采样。')
      const samples = Array.isArray(data?.items) ? data.items : []
      return samples.flatMap((sample) => {
        if (!sample || sample.vm_value == null || sample.vm_value === '') return []
        const time = Number(sample.optime) * 1000
        let value = sample.vm_value
        if (metric === 'network' && typeof value === 'string') {
          try { value = JSON.parse(value) } catch { return [] }
        }
        if (metric === 'network' && (!Array.isArray(value) || value.length < 2)) return []
        const point = metric === 'network' ? [time, Number(value?.[0]), Number(value?.[1])] : [time, Number(value)]
        return point.every(Number.isFinite) && time > 0 ? [point] : []
      }).sort((a, b) => a[0] - b[0])
    },
    async powerAction(action) {
      const normalized = ({ boot: 'start', start: 'start', shutdown: 'stop', close: 'stop', reboot: 'restart', restart: 'restart', poweroff: 'poweroff', force: 'poweroff' })[action]
      if (!normalized) throw new Error('请选择有效的电源操作。')
      await postAction(normalized)
      return clone(currentPayload)
    },
    async reinstallSystem(input = {}) {
      const id = getInstanceId()
      if (!id || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('请先加载当前云主机。')
      const image = reinstallImages.find((option) => option.optionLabel === input.image)
      if (!image) throw new Error('请重新选择当前实例的可用镜像。')
      await postAction('reinstall', {
        os: image.fileName,
        osType: image.osType,
        osPassword: input.password,
      })
      return clone(currentPayload)
    },
    async refreshReinstallOptions() {
      const id = getInstanceId()
      if (!id || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('请先加载当前云主机。')
      const version = ++imageRequest
      const result = await request(`/instances/${encodeURIComponent(id)}/images`)
      if (version !== imageRequest) throw new Error('镜像列表已更新，请使用最新列表。')
      if (!sameOpenQzId(getInstanceId(), id) || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('当前实例已切换，请重新加载镜像。')
      const images = Array.isArray(result) ? result : []
      reinstallImages = images.map((image) => ({
        ...image,
        optionLabel: String(image.id).startsWith('media-')
          ? `${image.name} · ${image.fileName}`
          : images.filter((option) => option.name === image.name).length > 1
          ? `${image.name} (${image.fileName})`
          : image.name,
      }))
      const groups = new Map()
      for (const image of reinstallImages) {
        const title = image.family || image.osType
        if (!groups.has(title)) groups.set(title, { title, options: [] })
        groups.get(title).options.push(image.optionLabel)
      }
      const cards = [...groups.values()]
      currentPayload.pages.reinstall.cards = cards
      return cards
    },
    async setBootMode(input = {}) {
      const { id, path } = scopedInstance()
      const boot = String(input.bootType || 'IDE').toUpperCase()
      if (!['IDE', 'CD'].includes(boot)) throw new Error('请选择有效的启动方式。')
      await request(`${path}/boot-order`, { method: 'POST', body: { boot } })
      assertCurrentInstance(id)
      currentPayload.pages.iso.currentBoot = boot
      return clone(currentPayload)
    },
    async setMountedIso(iso) {
      const { id, path } = scopedInstance()
      await request(`${path}/iso`, { method: 'POST', body: { iso } })
      assertCurrentInstance(id)
      currentPayload.pages.iso.currentIso = iso
      return clone(currentPayload)
    },
    async refreshIsoOptions({ refresh = false } = {}) {
      const { id, path } = scopedInstance()
      const result = await request(`${path}/isos${refresh ? '?refresh=1' : ''}`)
      assertCurrentInstance(id)
      const supported = result?.supported !== false
      const items = Array.isArray(result?.items) && supported ? result.items.filter((item) => typeof item === 'string') : []
      Object.assign(currentPayload.pages.iso, { isoOptions: items, isoListSupported: supported })
      return { items, supported }
    },
    async updateSystemPassword(password) {
      const id = getInstanceId()
      if (!id || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('请先加载当前云主机。')
      await request(`/instances/${encodeURIComponent(id)}/system-password`, { method: 'POST', body: { password } })
      return clone(currentPayload)
    },
    async updatePanelPassword(password) {
      const id = getInstanceId()
      if (!id || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('请先加载当前云主机。')
      const session = getSession()
      await request(`/instances/${encodeURIComponent(id)}/panel-password`, { method: 'POST', body: { password } })
      if (session?.mode === 'instance') {
        window.setTimeout(() => {
          if (getSession()?.token === session.token) onExpired()
        }, 1500)
      }
      return clone(currentPayload)
    },
    async syncTime(enabled) {
      const id = getInstanceId()
      if (!id || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('请先加载当前云主机。')
      await request(`/instances/${encodeURIComponent(id)}/sync-time`, { method: 'POST', body: { enabled } })
      return clone(currentPayload)
    },
    async openVnc(kind = 'console') {
      const id = getInstanceId()
      if (!id || !sameOpenQzId(currentPayload?.host?.id, id)) throw new Error('请先加载当前云主机。')
      if (currentPayload.host.webRemote) {
        const result = await request(`/instances/${encodeURIComponent(id)}/remote/${kind === 'desktop' ? 'desktop' : 'console'}`, { method: 'POST', body: {} })
        const page = { vnc: 'vnc', vmconnect: 'rdp', rdp: 'rdp', ssh: 'ssh' }[result.protocol]
        if (!page || !/^[\w-]{43}$/.test(result.ticket)) throw new Error('连接票据无效。')
        return `/remote/${page}/index.html#${result.ticket}`
      }
      if (currentPayload.host.controllerVersion === '新的' && currentPayload.host.virtualType === 'hyperv') {
        throw new Error('当前控制器暂无 VNC。')
      }
      if (mode !== 'admin' && currentPayload.host.virtualType === 'kvm') return `/openqz-vnc.html#${encodeURIComponent(id)}`
      const result = await request(`/instances/${encodeURIComponent(id)}/vnc`)
      if (mode === 'admin' && currentPayload.host.virtualType === 'kvm') {
        if (!result.host || !result.token) throw new Error('节点未返回 VNC 地址。')
        return { host: result.host, token: result.token, password: result.password }
      }
      if (!result.url) throw new Error('节点未返回 VNC 地址。')
      return result.url
    },
    getNetworkRules,
    createNetworkRule,
    deleteNetworkRule,
    getNetworkRuleMeta,
    refreshPortMappings: () => refreshNetworkRules('port'),
    createPortMapping: (input) => addNetworkRule(portDefinition(input)),
    updatePortMapping: (id, input) => updateNetworkRule('port', id, input),
    deletePortMappings: (ids) => removeNetworkRules('port', ids),
    generatePortMappingCandidate: async (keywords = '') => (await findPortMappingCandidates(keywords))[0],
    findPortMappingCandidates,
    refreshSnapshots: () => refreshRecoveryPoints('snapshot'),
    createSnapshot: () => recoveryAction('snapshot', 'create'),
    restoreSnapshot: (id) => recoveryAction('snapshot', 'restore', id),
    deleteSnapshot: (id) => recoveryAction('snapshot', 'remove', id),
    deleteSnapshots: (ids) => deleteRecoveryPoints('snapshot', ids),
    refreshBackups: () => refreshRecoveryPoints('backup'),
    createBackup: () => recoveryAction('backup', 'create'),
    restoreBackup: (id) => recoveryAction('backup', 'restore', id),
    deleteBackup: (id) => recoveryAction('backup', 'remove', id),
    deleteBackups: (ids) => deleteRecoveryPoints('backup', ids),
    refreshFirewallRules: () => refreshNetworkRules('firewall'),
    createFirewallRule: (input) => addNetworkRule(firewallDefinition(input)),
    updateFirewallRule: (id, input) => updateNetworkRule('firewall', id, input),
    deleteFirewallRule: (id) => removeNetworkRules('firewall', [id]),
    deleteFirewallRules: (ids) => removeNetworkRules('firewall', ids),
    refreshDomainWhitelist: () => refreshNetworkRules('domain'),
    createDomainWhitelist: (input) => addNetworkRule(domainDefinition(input)),
    updateDomainWhitelist: (id, input) => updateNetworkRule('domain', id, input),
    deleteDomainWhitelist: (id) => removeNetworkRules('domain', [id]),
    deleteDomainWhitelists: (ids) => removeNetworkRules('domain', ids),
  },
}
}

export const openqzAdapter = createOpenQzAdapter()
export { selectedKey as openqzSelectedInstanceKey }

