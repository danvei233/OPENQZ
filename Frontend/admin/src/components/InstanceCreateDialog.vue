<script setup>
import { ArrowLeft, ArrowRight, Box, CalendarDays, Check, ChevronRight, Coins, Cpu, Eye, EyeOff, Globe2, HardDrive, Layers, List, LockKeyhole, MapPin, MemoryStick, Monitor, Network, Plus, RefreshCw, Server, Settings2, ShieldCheck, StickyNote, TrendingUp } from 'lucide-vue-next'
import { computed, nextTick, onMounted, ref, watch } from 'vue'

import centosLogo from '@/assets/os/centos.svg?raw'
import debianLogo from '@/assets/os/debian.svg?raw'
import ubuntuLogo from '@/assets/os/ubuntu.svg?raw'
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from '@/components/ui/accordion'
import { NativeSelect } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'

import { businessId } from '../lib/businessId.mjs'
import { productPrice } from '../lib/display.js'
import { capacityShare, nodeCapacity, startupMemory, systemPools } from '../lib/provisioningCapacity.mjs'
import InstanceConfigurationFields from '../pages/InstanceConfigurationFields.vue'
import Feedback from './Feedback.vue'
import ProvisioningNumber from './ProvisioningNumber.vue'
import ProvisioningResourceInput from './ProvisioningResourceInput.vue'
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'
import Input from './ui/Input.vue'

const props = defineProps({ api: { type: Object, required: true }, canManageHosts: Boolean, initialNode: [Number, String] })
const emit = defineEmits(['close', 'submitted'])
const chooseAddress = '__choose-address__'
const lines = ref([])
const nodes = ref([])
const images = ref([])
const products = ref([])
const lineId = ref('')
const nodeId = ref('')
const controllers = ref([])
const controllerId = ref('')
const poolId = ref('')
const networkId = ref('')
const managedMedia = ref([])
const managedPools = ref([])
const managedNetworks = ref([])
const loadingHost = ref(false)
const hostError = ref('')
const mode = ref('nat')
const matchingNetworks = computed(() => managedNetworks.value.filter(entry => entry.role === mode.value))
const imageId = ref('')
const imageFamily = ref('')
const productId = ref('')
const addressId = ref('')
const layout = ref(localStorage.getItem('openqz.provision-layout') === 'full' ? 'full' : 'steps')
const step = ref(0)
const completed = ref(new Set())
const body = ref(null)
const advanced = ref([])
const steps = ['线路与节点', '基础配置', '操作系统', '设置密码', '高级选项']
const durations = [{ months: 1, label: '1 个月' }, { months: 2, label: '2 个月' }, { months: 3, label: '3 个月' }, { months: 6, label: '半年' }, { months: 12, label: '1 年' }]
const showCustomDate = ref(false)
const templateMode = ref('presets')
const monitor = ref(null)
const osFamilies = {
  windows: { name: 'Windows' },
  ubuntu: { name: 'Ubuntu', path: logoPath(ubuntuLogo) },
  debian: { name: 'Debian', path: logoPath(debianLogo) },
  centos: { name: 'CentOS', path: logoPath(centosLogo) },
}
const loadingCatalog = ref(true)
const loadingAddresses = ref(false)
const catalogError = ref('')
const addressError = ref('')
const saveError = ref('')
const saving = ref(false)
const candidates = ref(null)
const showPanel = ref(false)
const showOS = ref(false)
let networkRequest = 0

function logoPath(svg) {
  return svg.match(/<path d="([^"]+)"/)?.[1]
}

function randomNumber(limit) {
  const byte = new Uint8Array(1)
  const cutoff = 256 - (256 % limit)
  do {
    crypto.getRandomValues(byte)
  } while (byte[0] >= cutoff)
  return byte[0] % limit
}

function randomChars(alphabet, length) {
  return Array.from({ length }, () => alphabet[randomNumber(alphabet.length)]).join('')
}

function randomPassword(length) {
  const groups = ['ABCDEFGHJKLMNPQRSTUVWXYZ', 'abcdefghjkmnpqrstuvwxyz', '23456789', '!@#%+=_-']
  const chars = [...groups.map(group => randomChars(group, 1)), ...randomChars(groups.join(''), length - groups.length)]
  for (let index = length - 1; index > 0; index--) {
    const swapIndex = randomNumber(index + 1)
    const previous = chars[index]
    chars[index] = chars[swapIndex]
    chars[swapIndex] = previous
  }
  return chars.join('')
}

function expiryDate(months) {
  const now = new Date(Date.now() + 8 * 60 * 60 * 1000)
  const last = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + months + 1, 0))
  last.setUTCDate(Math.min(now.getUTCDate(), last.getUTCDate()))
  return last.toISOString().slice(0, 10)
}

const form = ref({
  name: '',
  panelPassword: randomPassword(8),
  osPassword: randomPassword(10),
  cpu: 4,
  memoryGB: 4,
  diskGB: 30,
  backupLimit: 0,
  snapshotLimit: 0,
  portLimit: 0,
  domainLimit: 0,
  reinstallLimit: 0,
  firewallEnabled: false,
  expiresAt: expiryDate(1),
  remark: '',
  configuration: { cpu_limit: 80, bandwidth: 10 },
})

const activeLines = computed(() => lines.value.filter(line => !line.disabled))
const matchId = (item, id) => businessId(item.id) === id
const enabledNodes = computed(() => nodes.value.filter(item => !['0', '2'].includes(String(item.options?.state))))
const nodesOnLine = id => enabledNodes.value.filter(item => businessId(item.options?.line_id) === id)
const availableLines = computed(() => activeLines.value.filter(item => nodesOnLine(businessId(item.id)).length))
const availableNodes = computed(() => nodesOnLine(lineId.value))
const node = computed(() => availableNodes.value.find(item => matchId(item, nodeId.value)))
const line = computed(() => availableLines.value.find(item => matchId(item, lineId.value)))
const choices = computed(() => availableNodes.value.flatMap(n => [
  ...controllers.value.filter(h => props.canManageHosts && businessId(h.nodeId) === businessId(n.id) && businessId(h.lineId) === lineId.value && h.platform === n.type).map(host => ({ ...n, host })),
  { ...n, host: null },
]).sort((a, b) => Number(!!b.host) - Number(!!a.host)))
const selectedHost = computed(() => controllers.value.find(h => String(h.id) === controllerId.value))
const availableImages = computed(() => {
  if (controllerId.value)
    return managedMedia.value
  const ids = new Set((line.value?.imageIds || []).map(businessId))
  return images.value.filter(image =>
    ids.has(businessId(image.id)) && !image.disabled && /^[a-z0-9][\w.-]{0,159}$/i.test(image.fileName || '')
    && Object.hasOwn(osFamilies, image.osType))
    .sort((a, b) => Number(a.sort ?? 0) - Number(b.sort ?? 0))
})
const image = computed(() => availableImages.value.find(item => matchId(item, businessId(imageId.value))))
const imageGroups = computed(() => {
  const groups = new Map()
  for (const item of availableImages.value) {
    const name = (controllerId.value && item.family) || osFamilies[item.osType]?.name || 'Linux'
    const key = name.toLowerCase()
    if (!groups.has(key))
      groups.set(key, { key, name, path: osFamilies[key]?.path, images: [] })
    groups.get(key).images.push(item)
  }
  return [...groups.values()].sort((a, b) => a.name.localeCompare(b.name))
})
const activeImageGroup = computed(() => imageGroups.value.find(group => group.key === imageFamily.value) || imageGroups.value[0])
const templates = computed(() => [...products.value].sort((a, b) => Number(Boolean(b.provisioningDefault)) - Number(Boolean(a.provisioningDefault))))
const product = computed(() => products.value.find(item => matchId(item, productId.value)))
const effectiveDuration = computed(() => durations.find(duration => form.value.expiresAt === expiryDate(duration.months)))
const productMatches = computed(() => Boolean(product.value
  && Number(product.value.cpu) === form.value.cpu
  && Number(product.value.memoryGB) === form.value.memoryGB
  && Number(product.value.dataDiskGB ?? 0) === form.value.diskGB
  && Number(product.value.bandwidth ?? 2) === form.value.configuration.bandwidth))
const overview = computed(() => [
  ['线路与节点', [line.value?.name, selectedHost.value?.name || node.value?.name].filter(Boolean).join(' · ') || '—'],
  ['规格模板', productMatches.value ? product.value.name : '自定义配置'],
  ['资源配置', `${form.value.cpu ?? '—'} 核 · ${form.value.memoryGB ?? '—'} GB · ${form.value.diskGB ?? '—'} GB · ${form.value.configuration.bandwidth === 0 ? '不限速' : `${form.value.configuration.bandwidth ?? '—'} Mbps`}`],
  ['操作系统', image.value?.name || '待选择'],
  ['到期时间', showCustomDate.value ? form.value.expiresAt || '待填写' : effectiveDuration.value?.label ?? form.value.expiresAt],
])
const hostResources = ref(null)
const availableMemory = computed(() => startupMemory(hostResources.value))
const gib = bytes => Number.isFinite(bytes) ? `${Number((bytes / 2 ** 30).toFixed(2))} GiB` : '—'
const capacity = computed(() => {
  if (!controllerId.value)
    return nodeCapacity(node.value, monitor.value)
  const host = hostResources.value
  return { cpu: host?.logicalCPU, memory: host?.memory / 2 ** 30, disk: null, bandwidth: null }
})
const usage = computed(() => [
  { key: 'cpu', label: 'CPU', value: form.value.cpu, unit: '核' },
  { key: 'memory', label: '内存', value: form.value.memoryGB, unit: 'GB' },
  { key: 'disk', label: '磁盘', value: form.value.diskGB, unit: 'GB' },
  { key: 'bandwidth', label: '带宽', value: form.value.configuration.bandwidth, unit: 'Mbps' },
].map(item => ({ ...item, total: capacity.value[item.key], percent: capacityShare(item.value, capacity.value[item.key]) })))
const reloadHost = ref(0)
const refreshingTemplates = ref(false)
const templateError = ref('')
let templateRequest = 0
async function refreshTemplates() {
  const request = ++templateRequest
  refreshingTemplates.value = true
  templateError.value = imageId.value = imageFamily.value = ''
  managedMedia.value = []
  completed.value.delete(2)
  try {
    const rows = await props.api.hostTemplates(controllerId.value)
    if (request === templateRequest)
      managedMedia.value = rows || []
  }
  catch (error) {
    if (request === templateRequest)
      templateError.value = error.message || '宿主机模板读取失败'
  }
  finally {
    if (request === templateRequest)
      refreshingTemplates.value = false
  }
}
watch([controllerId, reloadHost], async ([id], _, onCleanup) => {
  templateRequest++
  refreshingTemplates.value = false
  templateError.value = ''
  imageId.value = imageFamily.value = networkId.value = poolId.value = hostError.value = ''
  managedMedia.value = managedPools.value = managedNetworks.value = []
  hostResources.value = null
  loadingHost.value = Boolean(id)
  if (!id)
    return
  let current = true
  onCleanup(() => {
    current = false
  })
  try {
    // Capacity is advisory; a slow host sample should never block the catalog.
    props.api.hostQuery(id, { action: 'host' }).then((r) => {
      if (current && r.state === 'succeeded')
        hostResources.value = r.result
    }).catch(() => {})
    const [catalog, storage, networks] = await Promise.all(['templates', 'storage.pools', 'network.catalog'].map(async (action) => {
      if (action === 'templates')
        return props.api.hostTemplates(id)
      const reply = await props.api.hostQuery(id, { action })
      if (reply.state !== 'succeeded')
        throw new Error(reply.error || '读取宿主机配置失败')
      return reply.result
    }))
    if (!current)
      return
    managedMedia.value = catalog || []
    managedPools.value = systemPools(storage)
    poolId.value = String(managedPools.value[0]?.poolId || '')
    managedNetworks.value = networks
    if (!managedPools.value.length)
      throw new Error('当前宿主机暂无可用的系统存储池。')
    if (!networks.some(item => ['nat', 'public'].includes(item.role)))
      throw new Error('请先在宿主机配置共享或独立 IP 网络。')
    if (!matchingNetworks.value.length && networks.some(item => item.role === 'public'))
      selectMode('public')
    networkId.value = String(matchingNetworks.value[0]?.id || '')
  }
  catch (error) {
    if (current)
      hostError.value = error.message
  }
  finally {
    if (current)
      loadingHost.value = false
  }
})
watch(networkId, (id) => {
  if (controllerId.value && id)
    loadAddresses()
})
watch([nodeId, controllerId], async ([id, host], _, onCleanup) => {
  monitor.value = null
  if (!id || host || !props.api.nodeMonitor)
    return
  let current = true
  onCleanup(() => {
    current = false
  })
  try {
    const result = await props.api.nodeMonitor(id)
    if (current)
      monitor.value = result
  }
  catch {
    // Configured host capacities remain available when monitoring is offline.
  }
})
const publicAddresses = computed(() => candidates.value?.public || [])
const poolReady = computed(() => {
  const available = candidates.value
  if (!available || (!controllerId.value && !(available.privateAvailable > 0)))
    return false
  if (mode.value === 'nat')
    return available.natAvailable > 0
  return available.publicAvailable > 0
})
const addressReady = computed(() => poolReady.value && (mode.value === 'nat' || !addressId.value || publicAddresses.value.some(item => matchId(item, addressId.value))))
const addressUnavailable = computed(() => {
  if (!candidates.value)
    return ''
  if (!controllerId.value && !(candidates.value.privateAvailable > 0))
    return '该节点暂无可用内网 IP。'
  if (mode.value === 'public' && !(candidates.value.publicAvailable > 0))
    return '该节点暂无可用独立 IP。'
  if (mode.value === 'nat' && !(candidates.value.natAvailable > 0))
    return '该节点暂无可用共享 IP。'
  return ''
})
const canSubmit = computed(() => Boolean(node.value && !loadingAddresses.value && !loadingCatalog.value))
const visible = index => layout.value === 'full' || step.value === index
const advancedGroups = ['network', 'limits', 'hardware', 'remark']

function scrollWithinBody(target) {
  const container = body.value
  if (!container || !target)
    return
  const top = target.getBoundingClientRect().top - container.getBoundingClientRect().top + container.scrollTop
  container.scrollTo({ top: Math.max(0, top - 16) })
}

function focusStep(index, selector) {
  step.value = index
  nextTick(() => {
    const section = body.value?.querySelector(`[data-step="${index}"]`)
    const target = section?.querySelector(selector || 'h3')
    if (layout.value === 'full' || selector)
      scrollWithinBody(target)
    else
      body.value?.scrollTo({ top: 0 })
    target?.focus({ preventScroll: true })
  })
}

function setLayout(value) {
  layout.value = value
  localStorage.setItem('openqz.provision-layout', value)
  advanced.value = value === 'full' ? [...advancedGroups] : []
  focusStep(step.value)
}
if (layout.value === 'full')
  advanced.value = [...advancedGroups]

async function loadCatalog() {
  loadingCatalog.value = true
  catalogError.value = ''
  try {
    const [lineRows, nodeRows, productRows, hostRows] = await Promise.all([props.api.listResources('lines'), props.api.nodes(), props.api.listResources('products'), props.api.managedHosts && props.api.hostQuery
      ? props.api.managedHosts().catch((e) => {
          if (e.status === 404)
            return []
          throw e
        })
      : []])
    controllers.value = hostRows || []
    lines.value = lineRows || []
    nodes.value = nodeRows || []

    products.value = productRows || []
    if (!productId.value && templates.value.length)
      selectProduct(templates.value[0].id)
    if (props.initialNode && !lineId.value) {
      const host = controllers.value.find(h => `host-${h.id}` === props.initialNode)
      const parent = enabledNodes.value.find(n => matchId(n, businessId(host?.nodeId || props.initialNode)))
      if (parent && (!host || (host.online && props.canManageHosts && host.platform === parent.type && businessId(host.lineId) === businessId(parent.options.line_id)))) {
        lineId.value = businessId(parent.options.line_id)
        selectNode(parent.id, host)
      }
    }
  }
  catch (error) {
    catalogError.value = error.message || '开通配置加载失败，请重试。'
  }
  finally {
    loadingCatalog.value = false
  }
}

onMounted(loadCatalog)
function configurationDefaults() {
  const type = node.value?.type
  const options = node.value?.options || {}
  const configuration = {
    cpu_limit: Number(product.value?.cpuLimit) || 80,
    bandwidth: product.value ? Number(product.value.bandwidth ?? 2) : 10,
    bandwidth_in: 100,
    metal: 1,
  }
  const setNumber = (key, value, min = 0) => {
    const number = Number(value)
    if (value !== undefined && value !== null && value !== '' && Number.isInteger(number) && number >= min)
      configuration[key] = number
  }
  setNumber('cpu_limit', options.cpu_limit, 1)
  setNumber('bandwidth_in', options.bandwidth_in)
  if (type === 'kvm') {
    for (const key of ['os_iops_max', 'data_iops_max', 'os_read', 'os_write', 'data_read', 'data_write'])
      setNumber(key, options[key])
    setNumber('is_vnc', options.is_vnc, 1)
    if (options.mdevid !== undefined && options.mdevid !== null)
      configuration.mdevid = String(options.mdevid)
  }
  if (type === 'hyperv') {
    setNumber('os_disk_maxiops', options.os_disk_maxiops ?? options.os_iops_max)
    setNumber('data_disk_maxiops', options.data_disk_maxiops ?? options.data_iops_max)
    setNumber('vlanid1', options.vlan_id1 ?? options.vlanid1)
    setNumber('vlanid2', options.vlan_id2 ?? options.vlanid2)
    if (product.value?.gpuResolution) {
      setNumber('resolution', product.value.gpuResolution)
      setNumber('gpu_capacity', product.value.gpuCapacity)
    }
  }
  return configuration
}

async function loadAddresses(keepSelection = false) {
  const request = ++networkRequest
  const id = businessId(node.value?.id)
  candidates.value = null
  if (!keepSelection)
    addressId.value = ''
  addressError.value = ''
  if (controllerId.value && !networkId.value) {
    loadingAddresses.value = false
    return
  }
  loadingAddresses.value = Boolean(id)
  if (!id)
    return
  try {
    const response = controllerId.value ? await props.api.instanceNetworkCandidates(id, controllerId.value, networkId.value) : await props.api.instanceNetworkCandidates(id)
    if (request !== networkRequest)
      return
    candidates.value = response
    if (addressId.value && !publicAddresses.value.some(item => matchId(item, addressId.value))) {
      if (!saveError.value)
        saveError.value = '之前选择的 IP 已不可用，请重新选择。'
      addressId.value = chooseAddress
    }
  }
  catch (error) {
    if (request === networkRequest)
      addressError.value = error.message || 'IP 地址加载失败，请刷新库存。'
  }
  finally {
    if (request === networkRequest)
      loadingAddresses.value = false
  }
}

function applyLineLimits() {
  form.value.snapshotLimit = Number(line.value?.snapshotNum ?? product.value?.snapshotNum ?? 0)
  form.value.backupLimit = Number(line.value?.backupNum ?? product.value?.backupNum ?? 0)
  form.value.reinstallLimit = Number(line.value?.reinstallNum ?? 0)
  applyNetworkLimits()
}

function applyNetworkLimits() {
  form.value.portLimit = mode.value === 'nat' ? Number(line.value?.portNum ?? product.value?.portNum ?? 0) : 0
  form.value.domainLimit = mode.value === 'nat' ? Number(line.value?.domainNum ?? product.value?.domainNum ?? 0) : 0
}

watch([nodeId, controllerId], async ([id, host], _, onCleanup) => {
  if (!id || host || images.value.length)
    return
  let active = true
  onCleanup(() => {
    active = false
  })
  try {
    const rows = await props.api.listResources('images')
    if (active)
      images.value = rows || []
  }
  catch (error) {
    if (active)
      catalogError.value = error.message
  }
})

function selectLine(id) {
  const nextID = businessId(id)
  if (nextID === lineId.value)
    return
  lineId.value = nextID
  imageId.value = ''
  imageFamily.value = ''
  completed.value.delete(2)
  const first = choices.value[0]
  if (first?.host && !first.host.online)
    selectNode('')
  else selectNode(first?.id, first?.host)
}

function selectImageFamily(group) {
  imageFamily.value = group.key
  if (!group.images.includes(image.value))
    imageId.value = businessId(group.images[0]?.id)
}

function selectNode(id, host) {
  const nextID = businessId(id)
  const nextHost = String(host?.id || '')
  if (nextID === nodeId.value && nextHost === controllerId.value)
    return
  nodeId.value = nextID
  controllerId.value = nextHost
  networkId.value = ''
  mode.value = 'nat'
  imageId.value = imageFamily.value = ''
  completed.value.delete(2)
  form.value.configuration = { ...configurationDefaults(), bandwidth: form.value.configuration.bandwidth }
  applyLineLimits()
  saveError.value = ''
  loadAddresses()
}

function selectProduct(id) {
  productId.value = businessId(id)
  const template = product.value
  if (!template)
    return
  form.value.cpu = Number(template.cpu)
  form.value.memoryGB = Number(template.memoryGB)
  form.value.diskGB = Number(template.dataDiskGB ?? 0)
  applyLineLimits()
  form.value.configuration = configurationDefaults()
}

function showAdvanced() {
  try {
    validateStep(1)
    completed.value.add(1)
    saveError.value = ''
    focusStep(4)
  }
  catch (error) {
    saveError.value = error.message
  }
}

function selectMode(value) {
  if (mode.value !== value) {
    addressId.value = ''
    mode.value = value
    networkId.value = String(matchingNetworks.value[0]?.id || '')
    applyNetworkLimits()
  }
  saveError.value = ''
}

function selectAddress(value) {
  addressId.value = businessId(value)
  saveError.value = ''
}

function validatePassword(value, maximum, label) {
  const length = new TextEncoder().encode(value).length
  if (length < 8 || length > maximum || /[\r\n]/.test(value) || value.includes(String.fromCharCode(0)))
    throw new Error(`${label}请输入 8–${maximum} 字节，避免使用换行。`)
}

function validateStep(index) {
  const data = form.value
  if (index === 0 && !node.value)
    throw new Error('请选择节点。')
  if (index === 0 && controllerId.value && (loadingHost.value || hostError.value || !poolId.value || !matchingNetworks.value.some(n => String(n.id) === networkId.value)))
    throw new Error(hostError.value || (loadingHost.value ? '正在读取宿主机配置' : '请选择可用的存储池和宿主机网络。'))
  if (index === 1) {
    if (data.name.trim() && !/^[a-z0-9][\w.-]{0,62}$/i.test(data.name.trim()))
      throw new Error('虚拟机名需以字母或数字开头，可包含字母、数字、下划线、点或短横线。')
    const fields = [
      ['CPU 核数', data.cpu, 1, 256, true],
      ['内存', data.memoryGB, 0.125, 2048, false],
      ['数据盘', data.diskGB, 0, 131072, true],
      ['带宽', data.configuration.bandwidth, 0, 10000000, true],
    ]
    for (const [label, value, min, max, integer] of fields) {
      if (!Number.isFinite(value) || value < min || value > max || (integer && !Number.isInteger(value)))
        throw new Error(`请填写有效的${label}。`)
    }
    const expires = new Date(`${data.expiresAt}T00:00:00+08:00`)
    if (!(expires > new Date()))
      throw new Error('请选择未来的到期日期。')
  }
  if (index === 2) {
    if (!image.value)
      throw new Error('请选择操作系统版本。')
    const minimumMemory = Number(image.value.limitMemoryMB ?? Number(image.value.limitMemory ?? 0) * 1024)
    if (Number(data.cpu) < Number(image.value.limitCpu ?? 0) || Math.round(Number(data.memoryGB) * 1024) < minimumMemory)
      throw new Error('当前 CPU 或内存低于该镜像的最低配置，请调整基础配置。')
  }
  if (index === 3) {
    validatePassword(data.panelPassword, 72, '面板密码')
    validatePassword(data.osPassword, 128, '系统密码')
  }
  if (index === 4) {
    if (!addressReady.value) {
      if (!advanced.value.includes('network'))
        advanced.value = [...advanced.value, 'network']
      throw new Error(addressError.value || addressUnavailable.value || (addressId.value === chooseAddress ? '之前选择的 IP 已不可用，请重新选择。' : '请检查 IP 分配方式和库存。'))
    }
    const limits = [['端口转发配额', data.portLimit, 65535], ['域名转发配额', data.domainLimit, 10000], ['备份数量', data.backupLimit, 1000], ['快照数量', data.snapshotLimit, 1000], ['每日重装次数', data.reinstallLimit, 1000]]
    for (const [label, value, max] of limits) {
      if (!Number.isInteger(value) || value < 0 || value > max) {
        if (!advanced.value.includes('limits'))
          advanced.value = [...advanced.value, 'limits']
        throw new Error(`请填写有效的${label}。`)
      }
    }
    if (node.value?.type === 'hyperv' && [true, 1, '1'].includes(data.configuration.memory_dynamic)) {
      const start = data.configuration.ram_start
      if (!Number.isInteger(start) || start < 128 || start > Math.round(data.memoryGB * 1024)) {
        if (!advanced.value.includes('hardware'))
          advanced.value = [...advanced.value, 'hardware']
        throw new Error('动态内存起始值需为整数，且介于 128 MB 和配置内存之间。')
      }
    }
  }
}

function moveTo(index) {
  saveError.value = ''
  for (let current = step.value; current < index; current++) {
    try {
      validateStep(current)
      completed.value.add(current)
    }
    catch (error) {
      saveError.value = error.message
      focusStep(current)
      return
    }
  }
  focusStep(index)
}

async function save() {
  if (saving.value)
    return
  if (layout.value === 'steps' && step.value < steps.length - 1) {
    moveTo(step.value + 1)
    return
  }
  if (loadingAddresses.value || loadingCatalog.value)
    return
  saveError.value = ''
  for (let index = 0; index < steps.length; index++) {
    try {
      validateStep(index)
    }
    catch (error) {
      saveError.value = error.message
      focusStep(index)
      return
    }
  }
  const invalidControl = body.value?.querySelector('[data-step="4"] input:invalid, [data-step="4"] select:invalid')
  if (invalidControl) {
    if (!advanced.value.includes('hardware'))
      advanced.value = [...advanced.value, 'hardware']
    saveError.value = `${invalidControl.closest('label')?.textContent.trim() || '高级选项'}填写有误。`
    focusStep(4, '[data-advanced-section="hardware"] input:invalid, [data-advanced-section="hardware"] select:invalid')
    return
  }
  saving.value = true
  try {
    const data = form.value
    const expiresAt = new Date(`${data.expiresAt}T00:00:00+08:00`)
    const cpu = Number(data.cpu)
    const memoryMB = Math.round(Number(data.memoryGB) * 1024)
    const name = data.name.trim() || `vm-${randomChars('0123456789abcdef', 14)}`
    const configuration = Object.fromEntries(Object.entries(data.configuration).filter(([key, value]) => value != null && value !== '' && (!controllerId.value || ['os_size', 'bandwidth', 'cpu_limit'].includes(key))))
    const task = await props.api.createInstance({
      name,
      nodeId: nodeId.value,
      ...(controllerId.value ? { controllerHostId: Number(controllerId.value), storagePoolId: Number(poolId.value), networkId: Number(networkId.value) } : {}),
      os: image.value.fileName,
      osType: image.value.osType,
      panelPassword: data.panelPassword,
      osPassword: data.osPassword,
      cpu,
      memoryMB,
      diskGB: Number(data.diskGB),
      snapshotLimit: Number(data.snapshotLimit),
      backupLimit: Number(data.backupLimit),
      portLimit: Number(data.portLimit),
      domainLimit: Number(data.domainLimit),
      reinstallLimit: Number(data.reinstallLimit),
      firewallEnabled: Boolean(data.firewallEnabled),
      expiresAt: expiresAt.toISOString(),
      remark: data.remark.trim(),
      configuration,
      networkAllocation: {
        mode: mode.value,
        ...(mode.value === 'public' && addressId.value ? { primaryResourceId: addressId.value } : {}),
      },
    })
    emit('submitted', { ...task, name })
  }
  catch (error) {
    saveError.value = error.message || '开通任务提交失败。'
    if (error.status === 409)
      loadAddresses(true)
  }
  finally {
    saving.value = false
  }
}
</script>

<template>
  <Dialog :open="true" title="开通实例" description="选择线路、资源和操作系统，开通云主机。" :busy="saving" provisioning @update:open="!$event && !saving && emit('close')">
    <template #header-icon>
      <Box :size="22" />
    </template>
    <template #header-actions>
      <div role="group" aria-label="开通模式" class="provision-layout">
        <Button size="sm" variant="ghost" :aria-pressed="layout === 'steps'" :disabled="saving" @click="setLayout('steps')">
          <Layers />分步开通
        </Button>
        <Button size="sm" variant="ghost" :aria-pressed="layout === 'full'" :disabled="saving" @click="setLayout('full')">
          <List />完整表单
        </Button>
      </div>
    </template>
    <form class="provision-form dialog-form" novalidate @submit.prevent="save">
      <div class="provision-shell">
        <div v-if="layout === 'steps'" class="provision-progress">
          <nav aria-label="开通步骤" class="provision-steps">
            <Button
              v-for="(title, index) in steps" :key="title" variant="ghost" class="provision-step"
              :aria-current="step === index ? 'step' : undefined" :data-complete="completed.has(index) && step !== index" :disabled="saving" @click="moveTo(index)"
            >
              <span class="step-number"><Check v-if="completed.has(index) && step !== index" class="size-3" /><template v-else>{{ index + 1 }}</template></span>
              {{ title }}
            </Button>
          </nav>
          <div class="provision-steps-compact" aria-hidden="true">
            <span class="step-number">{{ step + 1 }}</span><strong>{{ steps[step] }}</strong><span class="ml-auto text-muted-foreground">{{ step + 1 }} / {{ steps.length }}</span>
          </div>
        </div>
        <div ref="body" class="provision-body" :class="{ 'selection-body': layout === 'steps' && (step === 0 || step === 2) }">
          <div class="provision-workspace" :class="{ 'with-overview': layout === 'full' || step > 0 }">
            <div class="provision-main">
              <div v-if="catalogError" class="mb-4 flex flex-wrap items-center gap-2">
                <Feedback :error="catalogError" />
                <Button variant="outline" size="sm" @click="loadCatalog">
                  重新加载
                </Button>
              </div>
              <section v-if="visible(0)" data-step="0" class="provision-section">
                <h3 tabindex="-1" class="provision-title">
                  <span class="section-icon"><Network /></span>线路与节点
                </h3>
                <Feedback :loading="loadingCatalog" :empty="!loadingCatalog && !catalogError && !availableLines.length" empty-title="暂无可开通的线路" />
                <div v-if="availableLines.length" class="provision-picker">
                  <div class="picker-sidebar" role="group" aria-label="线路">
                    <div class="picker-label">
                      选择线路
                    </div>
                    <button v-for="item in availableLines" :key="item.id" type="button" class="choice-card" :aria-pressed="matchId(item, lineId)" :disabled="saving" @click="selectLine(item.id)">
                      <span class="choice-icon"><MapPin /></span>
                      <strong>{{ item.name }}</strong>
                      <ChevronRight class="choice-arrow" />
                    </button>
                  </div>
                  <div class="picker-main" role="group" aria-label="物理节点">
                    <div class="picker-heading">
                      <span class="picker-label">可用节点</span><strong v-if="line">{{ line.name }}</strong>
                    </div>
                    <p v-if="!line" class="picker-empty">
                      请先选择线路
                    </p>
                    <div v-else class="node-grid">
                      <button v-for="item in choices" :key="`${item.id}-${item.host?.id || 0}`" type="button" class="choice-card" :aria-pressed="matchId(item, nodeId) && String(item.host?.id || '') === controllerId" :disabled="saving || (item.host && !item.host.online)" @click="selectNode(item.id, item.host)">
                        <span class="choice-icon"><Server /></span>
                        <span class="choice-copy"><strong>{{ item.host?.name || item.name }}{{ item.host && !item.host.online ? '（离线）' : '' }}</strong><small>{{ item.host ? '新控制器' : '钦州 Legacy' }} · {{ item.type === 'hyperv' ? 'Hyper-V' : 'KVM / PVE' }}</small></span>
                        <span class="choice-check"><Check /></span>
                      </button>
                    </div>
                    <div v-if="controllerId" class="form-grid mt-4">
                      <Feedback :error="hostError" :loading="loadingHost" />
                      <Button v-if="hostError" variant="outline" size="sm" @click="reloadHost++">
                        重试读取宿主机
                      </Button>
                      <label class="field">系统存储池
                        <NativeSelect v-model="poolId" :disabled="loadingHost || saving">
                          <option v-for="pool in managedPools" :key="pool.poolId" :value="String(pool.poolId)">{{ pool.poolName }}</option>
                        </NativeSelect>
                      </label>
                      <label class="field">网络类型
                        <NativeSelect :model-value="mode" :disabled="saving" @change="selectMode($event.target.value)">
                          <option value="nat" :disabled="!managedNetworks.some(n => n.role === 'nat')">共享 IP</option><option value="public" :disabled="!managedNetworks.some(n => n.role === 'public')">独立 IP</option>
                        </NativeSelect>
                      </label>
                      <label class="field">虚拟网络
                        <NativeSelect v-model="networkId" :disabled="loadingHost || saving">
                          <option v-for="network in matchingNetworks" :key="network.id" :value="String(network.id)">{{ network.name }} · {{ network.switch }}</option>
                        </NativeSelect>
                      </label>
                      <div class="col-span-full text-sm text-muted-foreground" role="status">
                        {{ addressError || addressUnavailable || (loadingAddresses ? '正在获取地址…' : candidates ? (mode === 'nat' ? `${matchingNetworks.find(n => String(n.id) === networkId)?.ipSource === 'line' ? '继承线路' : '自定义'} · ${candidates.cidr} · 可用 ${candidates.natAvailable}` : `可用独立 IP ${candidates.publicAvailable}`) : '') }}
                        <Button v-if="networkId" variant="outline" size="sm" :disabled="loadingAddresses" @click="loadAddresses(true)">
                          刷新 IP
                        </Button>
                      </div>
                    </div>
                  </div>
                </div>
              </section>
              <section v-if="visible(1)" data-step="1" class="provision-section">
                <div class="form-card name-panel">
                  <h3 tabindex="-1" class="provision-title">
                    <Layers /> 基础配置
                  </h3>
                  <label class="field">虚拟机名<Input v-model="form.name" maxlength="63" placeholder="留空自动生成" :disabled="saving" /></label>
                </div>
                <div class="form-card resource-panel">
                  <h4 class="provision-title">
                    <Cpu /> 资源配置
                  </h4>
                  <div v-if="templates.length" role="group" aria-label="资源配置方式" class="resource-modes">
                    <Button variant="ghost" size="sm" :aria-pressed="templateMode === 'presets'" :disabled="saving" @click="templateMode = 'presets'">
                      推荐配置
                    </Button>
                    <Button variant="ghost" size="sm" :aria-pressed="templateMode === 'custom'" :disabled="saving" @click="templateMode = 'custom'; selectProduct('')">
                      自定义配置
                    </Button>
                  </div>
                  <div v-if="templateMode === 'presets' && templates.length" class="template-grid" role="group" aria-label="规格模板">
                    <button v-for="item in templates" :key="item.id" type="button" class="template-option" :aria-pressed="matchId(item, productId) && productMatches" :disabled="saving" @click="selectProduct(item.id)">
                      <span class="template-name"><Box /><strong>{{ item.name }}</strong><Check v-if="matchId(item, productId) && productMatches" class="template-check" /></span>
                      <span class="template-spec">{{ item.cpu }} 核 · {{ item.memoryGB }} GB</span>
                      <span class="text-sm font-medium tabular-nums">{{ productPrice(item.price) }} / 月</span>
                    </button>
                  </div>
                  <div class="spec-grid">
                    <ProvisioningResourceInput v-model="form.cpu" label="CPU（核）" :icon="Cpu" :min="1" :slider-max="32" :max="256" :disabled="saving" />
                    <ProvisioningResourceInput v-model="form.memoryGB" label="内存（GB）" :icon="MemoryStick" :min="0.125" :slider-max="32" :max="2048" :step="0.125" :disabled="saving" />
                    <ProvisioningResourceInput v-model="form.diskGB" label="数据盘（GB）" :icon="HardDrive" :min="0" :slider-max="200" :max="131072" :disabled="saving" />
                    <ProvisioningResourceInput v-model="form.configuration.bandwidth" label="出站带宽（Mbps，0 不限）" :icon="Network" :min="0" :slider-max="32" :max="10000000" :disabled="saving" />
                  </div>
                  <div class="expiry-row">
                    <label for="provision-expiry" class="expiry-label"><CalendarDays /> 到期时间</label>
                    <div class="flex flex-wrap items-center gap-2">
                      <Button v-for="duration in durations" :key="duration.months" size="sm" variant="outline" class="expiry-preset" :aria-pressed="!showCustomDate && effectiveDuration?.months === duration.months" :disabled="saving" @click="form.expiresAt = expiryDate(duration.months); showCustomDate = false">
                        {{ duration.label }}
                      </Button>
                      <Button size="sm" variant="outline" class="expiry-preset" :aria-pressed="showCustomDate" :disabled="saving" @click="showCustomDate = true">
                        自定义
                      </Button>
                      <Input v-show="showCustomDate" id="provision-expiry" v-model="form.expiresAt" class="w-auto" type="date" :disabled="saving" />
                    </div>
                  </div>
                  <Button v-if="layout === 'steps'" variant="ghost" class="advanced-shortcut" :disabled="saving" @click="showAdvanced">
                    <Settings2 /> 高级选项 <ChevronRight class="ml-auto" />
                  </Button>
                </div>
              </section>
              <section v-if="visible(2)" data-step="2" class="provision-section">
                <h3 tabindex="-1" class="provision-title">
                  <span class="section-icon"><Monitor /></span>操作系统
                </h3>
                <div v-if="controllerId" class="picker-heading">
                  <strong>{{ selectedHost?.name }} · 宿主机模板（{{ availableImages.length }}）</strong>
                  <Button type="button" variant="outline" size="sm" :disabled="loadingHost || refreshingTemplates || saving" @click="refreshTemplates">
                    <RefreshCw />刷新模板
                  </Button>
                </div>
                <Feedback v-if="controllerId && (loadingHost || refreshingTemplates || templateError || hostError)" :loading="loadingHost || refreshingTemplates" :error="templateError || hostError" />
                <p v-else-if="!activeImageGroup" class="picker-empty">
                  {{ controllerId ? '当前宿主机暂无可用的 Guest 系统模板。' : node ? '该线路暂无可用镜像。' : '请先选择线路和节点。' }}
                </p>
                <div v-else class="provision-picker image-picker">
                  <div class="picker-sidebar" role="group" aria-label="系统类型">
                    <div class="picker-label">
                      系统类型
                    </div>
                    <button v-for="group in imageGroups" :key="group.key" type="button" class="choice-card" :aria-pressed="activeImageGroup.key === group.key" :disabled="saving" @click="selectImageFamily(group)">
                      <span class="choice-icon os-icon" :data-family="group.key">
                        <HardDrive v-if="!group.path && group.key !== 'windows'" />
                        <svg v-else viewBox="0 0 24 24" aria-hidden="true" fill="currentColor">
                          <path v-if="group.path" :d="group.path" />
                          <template v-else>
                            <rect x="3" y="4" width="8" height="7" rx=".9" /><rect x="13" y="4" width="8" height="7" rx=".9" />
                            <rect x="3" y="13" width="8" height="7" rx=".9" /><rect x="13" y="13" width="8" height="7" rx=".9" />
                          </template>
                        </svg>
                      </span>
                      <span class="choice-copy"><strong>{{ group.name }}</strong><small>{{ group.images.length }} 个镜像</small></span>
                      <ChevronRight class="choice-arrow" />
                    </button>
                  </div>
                  <div class="picker-main" role="group" :aria-label="`${activeImageGroup.name} 具体系统`">
                    <div class="picker-heading">
                      <span class="picker-label">具体系统</span><strong>{{ activeImageGroup.name }}</strong>
                    </div>
                    <button v-for="item in activeImageGroup.images" :key="item.id" type="button" class="choice-card" :aria-pressed="matchId(item, imageId)" :disabled="saving" @click="imageId = businessId(item.id)">
                      <span class="choice-copy"><strong>{{ item.name }}</strong><small v-if="controllerId" class="break-all">{{ item.fileName }}</small><small v-if="item.limitCpu || item.limitMemoryMB || item.limitMemory">最低 {{ item.limitCpu || '—' }} 核 · {{ Number(item.limitMemoryMB ?? Number(item.limitMemory || 0) * 1024) / 1024 || '—' }} GB 内存</small></span>
                      <span class="choice-check"><Check /></span>
                    </button>
                  </div>
                </div>
              </section>
              <section v-if="visible(3)" data-step="3" class="provision-section">
                <h3 tabindex="-1" class="provision-title">
                  <span class="section-icon"><LockKeyhole /></span>设置密码
                </h3>
                <div class="form-card form-grid">
                  <div class="field">
                    <label for="provision-panel-password">面板密码</label>
                    <div class="flex gap-2">
                      <Input id="provision-panel-password" v-model="form.panelPassword" :type="showPanel ? 'text' : 'password'" maxlength="72" autocomplete="new-password" :disabled="saving" />
                      <Button variant="outline" size="icon" :aria-label="showPanel ? '隐藏面板密码' : '显示面板密码'" :aria-pressed="showPanel" @click="showPanel = !showPanel">
                        <EyeOff v-if="showPanel" /><Eye v-else />
                      </Button>
                    </div>
                  </div>
                  <div class="field">
                    <label for="provision-os-password">系统密码</label>
                    <div class="flex gap-2">
                      <Input id="provision-os-password" v-model="form.osPassword" :type="showOS ? 'text' : 'password'" maxlength="128" autocomplete="new-password" :disabled="saving" />
                      <Button variant="outline" size="icon" :aria-label="showOS ? '隐藏系统密码' : '显示系统密码'" :aria-pressed="showOS" @click="showOS = !showOS">
                        <EyeOff v-if="showOS" /><Eye v-else />
                      </Button>
                    </div>
                  </div>
                </div>
              </section>
              <section v-if="visible(4)" data-step="4" class="provision-section">
                <h3 tabindex="-1" class="provision-title">
                  <span class="section-icon"><Settings2 /></span>高级选项
                </h3>
                <Accordion v-model="advanced" type="multiple" class="advanced-stack" :disabled="saving">
                  <AccordionItem value="network" data-advanced-section="network" class="advanced-item">
                    <AccordionTrigger type="button" class="advanced-trigger">
                      <span class="section-icon"><Globe2 /></span><span>网络与 IP</span>
                      <span class="advanced-summary">{{ mode === 'nat' ? '共享 IP' : '独立 IP' }}</span>
                    </AccordionTrigger>
                    <AccordionContent class="advanced-content">
                      <div class="form-grid">
                        <label class="field">IP 类型
                          <NativeSelect :model-value="mode" aria-label="IP 类型" :disabled="saving || !!controllerId" @change="selectMode($event.target.value)">
                            <option value="nat">共享 IP</option><option value="public">独立 IP</option>
                          </NativeSelect>
                        </label>
                        <label v-if="mode === 'public'" class="field">指定 IP
                          <NativeSelect :model-value="addressId" aria-label="指定 IP" :disabled="!node || loadingAddresses || !poolReady || saving" @change="selectAddress($event.target.value)">
                            <option v-if="addressId === chooseAddress" :value="chooseAddress" disabled>请选择分配方式</option>
                            <option value="">{{ loadingAddresses ? '正在加载地址…' : '自动分配' }}</option>
                            <option v-for="item in publicAddresses" :key="item.id" :value="businessId(item.id)">{{ item.ip }}</option>
                          </NativeSelect>
                        </label>
                      </div>
                      <div v-if="node && (addressError || addressUnavailable)" class="mt-2 flex flex-wrap items-center gap-2">
                        <span class="hint" role="status">{{ addressError || addressUnavailable }}</span>
                        <Button variant="outline" size="sm" :disabled="loadingAddresses || saving" @click="loadAddresses(true)">
                          <RefreshCw />刷新 IP
                        </Button>
                      </div>
                    </AccordionContent>
                  </AccordionItem>
                  <AccordionItem value="limits" data-advanced-section="limits" class="advanced-item">
                    <AccordionTrigger type="button" class="advanced-trigger">
                      <span class="section-icon"><ShieldCheck /></span><span>配额与防火墙</span>
                    </AccordionTrigger>
                    <AccordionContent class="advanced-content">
                      <fieldset class="form-grid form-grid-three min-w-0" :disabled="saving">
                        <ProvisioningNumber v-if="mode === 'nat'" v-model="form.portLimit" label="端口转发配额" :max="65535" />
                        <ProvisioningNumber v-if="mode === 'nat'" v-model="form.domainLimit" label="域名转发配额" :max="10000" />
                        <ProvisioningNumber v-model="form.backupLimit" label="备份数量" :max="1000" />
                        <ProvisioningNumber v-model="form.snapshotLimit" label="快照数量" :max="1000" />
                        <ProvisioningNumber v-model="form.reinstallLimit" label="每日重装系统次数" :max="1000" />
                        <label class="flex items-end pb-2"><span><input v-model="form.firewallEnabled" type="checkbox"> 允许配置防火墙</span></label>
                      </fieldset>
                    </AccordionContent>
                  </AccordionItem>
                  <AccordionItem v-if="node" value="hardware" data-advanced-section="hardware" class="advanced-item">
                    <AccordionTrigger type="button" class="advanced-trigger">
                      <span class="section-icon"><HardDrive /></span><span>磁盘、性能与虚拟化</span>
                      <span class="advanced-summary">{{ node.type === 'hyperv' ? 'Hyper-V' : 'KVM / PVE' }}</span>
                    </AccordionTrigger>
                    <AccordionContent force-mount class="advanced-content">
                      <ProvisioningNumber v-if="controllerId" v-model="form.configuration.os_size" label="系统盘大小（GB，留空沿用模板）" :max="131072" />
                      <InstanceConfigurationFields v-else v-model="form.configuration" :node-type="node.type" :disabled="saving" creating hide-legend hide-bandwidth />
                    </AccordionContent>
                  </AccordionItem>
                  <AccordionItem value="remark" class="advanced-item">
                    <AccordionTrigger type="button" class="advanced-trigger">
                      <span class="section-icon"><StickyNote /></span><span>备注</span>
                    </AccordionTrigger>
                    <AccordionContent class="advanced-content">
                      <Textarea v-model="form.remark" aria-label="备注" maxlength="500" rows="3" :disabled="saving" />
                    </AccordionContent>
                  </AccordionItem>
                </Accordion>
              </section>
            </div>
            <aside v-if="layout === 'full' || step > 0" class="provision-overview" aria-label="配置概览">
              <section>
                <h4 class="provision-title">
                  <List /> 配置概览
                </h4>
                <dl class="overview-list">
                  <div v-for="[label, value] in overview" :key="label">
                    <dt>{{ label }}</dt><dd>{{ value }}</dd>
                  </div>
                </dl>
              </section>
              <section>
                <h4 class="provision-title">
                  <TrendingUp /> {{ controllerId ? '本次申请占物理容量' : '资源用量预览' }}
                </h4>
                <dl v-if="controllerId && hostResources" class="overview-list mb-3">
                  <div><dt>物理内存</dt><dd>{{ gib(hostResources.memory) }}</dd></div>
                  <div><dt>{{ node?.type === 'hyperv' ? '启动可用内存' : '当前可用' }}</dt><dd>{{ gib(availableMemory) }}</dd></div>
                  <div><dt>启动内存合计</dt><dd>{{ gib(hostResources.allocatedMemory) }}</dd></div>
                  <div><dt>其中关机预配</dt><dd>{{ gib(hostResources.offMemory) }}</dd></div>
                  <div><dt>申请后合计</dt><dd>{{ gib(hostResources.allocatedMemory + form.memoryGB * 2 ** 30) }}</dd></div>
                </dl>
                <p v-if="controllerId && availableMemory != null && availableMemory < form.memoryGB * 2 ** 30" class="mb-3 text-sm text-amber-600 dark:text-amber-400">
                  当前启动可用内存低于本次申请，请释放内存或选择其他节点。
                </p>
                <div class="usage-grid">
                  <div v-for="item in usage.filter(metric => !controllerId || ['cpu', 'memory'].includes(metric.key))" :key="item.key" :data-metric="item.key" class="usage-item" :title="item.total ? `${item.value} / ${item.total} ${item.unit}` : '宿主机容量暂无数据'">
                    <div class="usage-ring" :style="{ '--share': `${Math.min(item.percent ?? 0, 100)}%` }">
                      {{ item.percent === null ? '—' : `${item.percent}%` }}
                    </div>
                    <span>{{ item.label }}</span>
                  </div>
                </div>
              </section>
              <section>
                <h4 class="provision-title">
                  <Coins /> 套餐月价
                </h4>
                <div class="provision-cost">
                  <strong class="tabular-nums">{{ productMatches ? productPrice(product.price) : '自定义' }}</strong>
                  <span v-if="productMatches && Number(product.price ?? 0) === 0"> · 仅本地</span>
                </div>
              </section>
            </aside>
          </div>
        </div>
      </div>
      <div class="provision-footer">
        <Feedback :error="saveError" />
        <div class="flex flex-wrap items-center justify-between gap-2">
          <Button variant="outline" :disabled="saving" @click="emit('close')">
            取消
          </Button>
          <div class="flex gap-2">
            <Button v-if="layout === 'steps' && step > 0" variant="outline" :disabled="saving" @click="moveTo(step - 1)">
              <ArrowLeft />上一步
            </Button>
            <Button v-if="layout === 'steps' && step < steps.length - 1" class="provision-primary" type="submit" :disabled="loadingCatalog" aria-label="下一步">
              <span>下一步<span v-if="step === 1" class="next-caption">：选择操作系统</span></span><ArrowRight />
            </Button>
            <Button v-else class="provision-primary" type="submit" :disabled="saving || !canSubmit">
              <Plus v-if="!saving" />{{ saving ? '正在提交…' : '提交开通任务' }}
            </Button>
          </div>
        </div>
      </div>
    </form>
  </Dialog>
</template>

<style scoped>
.provision-form {
  --provision-surface: color-mix(in srgb, var(--provision-accent) 4%, var(--card));
  --provision-panel-line: color-mix(in srgb, var(--provision-accent) 9%, var(--border));
  display: flex;
  min-width: 0;
  min-height: 0;
  flex: 1;
  flex-direction: column;
  gap: 0;
}
.provision-shell {
  display: flex;
  flex: 1;
  min-width: 0;
  min-height: 0;
  background: var(--provision-surface);
}
.provision-layout {
  display: inline-flex;
  align-items: center;
  gap: 0.125rem;
  padding: 0.2rem;
  border-radius: 0.55rem;
  background: var(--muted);
}
.provision-layout button {
  gap: 0.375rem;
  color: var(--muted-foreground);
}
.provision-layout button[aria-pressed='true'] {
  color: var(--foreground);
  background: var(--card);
  box-shadow: 0 1px 2px rgb(0 0 0 / 14%);
}
.provision-progress {
  flex: none;
  width: 10.4rem;
  padding: 1.4rem 0.75rem;
  border-inline-end: 1px solid var(--provision-panel-line);
  background: linear-gradient(165deg, var(--provision-tint), var(--provision-surface) 64%);
}
.provision-steps {
  display: grid;
  position: relative;
  gap: 0.5rem;
}
.provision-steps::before {
  position: absolute;
  inset: 1.35rem auto 1.35rem 1.39rem;
  width: 1px;
  background: var(--provision-line);
  content: '';
}
.provision-step {
  position: relative;
  min-width: 0;
  height: 2.65rem;
  justify-content: flex-start !important;
  padding-inline: 0.68rem;
  color: var(--muted-foreground);
}
.provision-step[aria-current='step'] {
  color: var(--provision-accent);
  background: var(--provision-tint);
  font-weight: 650;
}
.provision-step[data-complete='true'] {
  color: var(--foreground);
}
.provision-steps-compact {
  display: none;
}
.step-number {
  display: grid;
  place-items: center;
  flex: none;
  height: 1.45rem;
  width: 1.45rem;
  border-radius: 50%;
  border: 1px solid var(--border);
  background: var(--card);
  font-size: 0.7rem;
}
[aria-current='step'] .step-number,
.provision-steps-compact .step-number {
  border-color: transparent;
  background: var(--provision-action);
  color: white;
}
[data-complete='true'] .step-number {
  border-color: var(--provision-line);
  color: var(--provision-accent);
}
.provision-body {
  min-width: 0;
  min-height: 0;
  flex: 1;
  overflow: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
  padding: 1rem var(--provision-gutter);
  background: var(--provision-surface);
}
.selection-body {
  background: var(--card);
}
.provision-workspace {
  display: grid;
  align-items: start;
  gap: 1rem;
}
.provision-workspace.with-overview {
  grid-template-columns: minmax(0, 2fr) minmax(15rem, 1fr);
}
.provision-main {
  display: grid;
  min-width: 0;
  gap: 1.35rem;
}
.provision-section {
  display: grid;
  min-width: 0;
  flex: 0 0 auto;
  gap: 0.9rem;
  align-content: start;
}
.provision-section + .provision-section {
  border-top: 1px solid var(--border);
  padding-top: 1.5rem;
}
.provision-title {
  display: flex;
  align-items: center;
  gap: 0.65rem;
  margin: 0;
  color: var(--foreground);
  font-size: 1.125rem;
  font-weight: 650;
  outline: none;
}
.section-icon,
.choice-icon {
  display: grid;
  flex: none;
  width: 2rem;
  height: 2rem;
  place-items: center;
  border-radius: 0.5rem;
  color: var(--provision-accent);
  background: var(--provision-tint);
}
.section-icon svg,
.choice-icon svg {
  width: 1rem;
  height: 1rem;
}
.provision-picker {
  display: grid;
  grid-template-columns: minmax(11rem, 1fr) minmax(0, 2fr);
  min-width: 0;
}
.image-picker .choice-card {
  min-height: 4rem;
}
.picker-sidebar,
.picker-main {
  display: grid;
  min-width: 0;
  align-content: start;
  gap: 0.5rem;
}
.picker-sidebar {
  padding-inline-end: 1.1rem;
  border-inline-end: 1px solid var(--border);
}
.picker-main {
  padding-inline-start: 1.1rem;
}
.picker-label {
  display: block;
  padding: 0.2rem 0.45rem 0.45rem;
  color: var(--muted-foreground);
  font-size: 0.8rem;
  font-weight: 600;
}
.picker-heading {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.25rem 0.75rem;
  padding-right: 0.45rem;
  font-size: 0.9rem;
}
.picker-heading strong {
  overflow-wrap: anywhere;
}
.picker-empty {
  padding: 1.75rem 0.5rem;
  text-align: center;
  color: var(--muted-foreground);
  font-size: 0.875rem;
}
.node-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 13rem), 1fr));
  gap: 0.5rem;
}
.choice-card {
  display: flex;
  align-items: center;
  width: 100%;
  min-width: 0;
  min-height: 3.25rem;
  gap: 0.65rem;
  padding: 0.6rem 0.7rem;
  border: 0;
  border-radius: 0.45rem;
  text-align: start;
  background: transparent;
  color: var(--foreground);
  cursor: pointer;
  transition: background-color 120ms;
}
.choice-card:hover {
  background: var(--muted);
}
.choice-card[aria-pressed='true'] {
  background: var(--provision-tint);
}
.choice-card:focus-visible {
  outline: 2px solid var(--provision-accent);
  outline-offset: 1px;
}
.choice-card:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}
.choice-card strong {
  font-size: 0.9rem;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.choice-copy {
  display: grid;
  min-width: 0;
  flex: 1;
  gap: 0.15rem;
}
.choice-copy small {
  color: var(--muted-foreground);
  font-size: 0.75rem;
}
.choice-arrow,
.choice-check {
  width: 1rem;
  height: 1rem;
  flex: none;
  margin-inline-start: auto;
  color: var(--muted-foreground);
}
.choice-check {
  display: grid;
  visibility: hidden;
  place-items: center;
  border-radius: 50%;
  color: white;
  background: var(--provision-action);
}
.choice-check svg {
  width: 0.7rem;
  height: 0.7rem;
  stroke-width: 3;
}
.choice-card[aria-pressed='true'] .choice-check {
  visibility: visible;
}
.choice-card[aria-pressed='true'] .choice-arrow {
  color: var(--provision-accent);
}
.os-icon {
  width: 2.35rem;
  height: 2.35rem;
}
.os-icon[data-family='debian'] {
  color: #df2861;
  background: color-mix(in srgb, currentColor 13%, var(--card));
}
.os-icon[data-family='ubuntu'] {
  color: #e95420;
  background: color-mix(in srgb, currentColor 13%, var(--card));
}
.os-icon[data-family='centos'] {
  color: #a071cb;
  background: color-mix(in srgb, currentColor 15%, var(--card));
}
.os-icon svg {
  width: 1.35rem;
  height: 1.35rem;
}
.form-card {
  display: grid;
  min-width: 0;
  gap: 0.8rem;
  padding: 0.9rem 1rem;
  border: 1px solid var(--provision-panel-line);
  border-radius: 0.7rem;
  background: var(--card);
}
.form-card .provision-title,
.provision-overview .provision-title {
  gap: 0.55rem;
  font-size: 0.96rem;
}
.form-card .provision-title > svg,
.provision-overview .provision-title > svg {
  width: 1.15rem;
  height: 1.15rem;
  color: var(--provision-accent);
}
.name-panel .field {
  max-width: 31rem;
}
.resource-modes {
  display: flex;
  width: fit-content;
  flex-wrap: wrap;
  gap: 0.15rem;
  padding: 0.15rem;
  border-radius: 0.45rem;
  background: var(--provision-surface);
}
.resource-modes button[aria-pressed='true'] {
  color: var(--provision-accent);
  background: var(--provision-tint);
}
.template-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 8.5rem), 1fr));
  gap: 0.45rem;
}
.template-option {
  display: grid;
  min-width: 0;
  gap: 0.45rem;
  padding: 0.65rem;
  border: 1px solid var(--provision-panel-line);
  border-radius: 0.55rem;
  text-align: start;
  background: var(--provision-surface);
  cursor: pointer;
}
.template-option:hover,
.template-option[aria-pressed='true'] {
  border-color: var(--provision-line);
  background: var(--provision-tint);
}
.template-name {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  font-size: 0.8rem;
}
.template-name strong {
  overflow-wrap: anywhere;
}
.template-name svg {
  width: 1.05rem;
  height: 1.05rem;
  flex: none;
  color: var(--provision-accent);
}
.template-check {
  margin-inline-start: auto;
}
.template-spec {
  color: var(--muted-foreground);
  font-size: 0.76rem;
}
.spec-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.45rem;
}
.provision-section :deep(.field) {
  min-width: 0;
  font-size: 0.8125rem;
}
.expiry-row {
  display: grid;
  gap: 0.5rem;
  padding-top: 1rem;
  border-top: 1px solid var(--border);
}
.expiry-label {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  font-size: 0.8125rem;
  font-weight: 550;
}
.expiry-label svg {
  width: 1rem;
  height: 1rem;
  color: var(--provision-accent);
}
.expiry-preset[aria-pressed='true'] {
  border-color: var(--provision-line);
  color: var(--provision-accent);
  background: var(--provision-tint);
}
.advanced-shortcut {
  width: 100%;
  justify-content: flex-start !important;
  border-top: 1px solid var(--provision-panel-line);
  border-radius: 0;
  padding-inline: 0;
}
.advanced-shortcut svg {
  color: var(--provision-accent);
}
.provision-overview {
  position: sticky;
  top: 0;
  display: grid;
  gap: 1rem;
  min-width: 0;
  padding: 1rem;
  border: 1px solid var(--provision-panel-line);
  border-radius: 0.7rem;
  background: linear-gradient(150deg, var(--provision-surface), var(--card) 65%);
}
.provision-overview > section + section {
  padding-top: 1rem;
  border-top: 1px solid var(--provision-panel-line);
}
.overview-list {
  margin-top: 0.6rem;
  font-size: 0.78rem;
}
.overview-list > div {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 0.5rem;
  padding-block: 0.48rem;
  border-bottom: 1px solid var(--provision-panel-line);
}
.overview-list > div:last-child {
  border-bottom: 0;
}
.overview-list dt {
  color: var(--muted-foreground);
}
.overview-list dd {
  margin: 0;
  text-align: end;
  overflow-wrap: anywhere;
  font-weight: 550;
}
.usage-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 0.24rem;
  margin-top: 0.9rem;
}
.usage-item {
  --metric-color: #2199da;
  display: grid;
  justify-items: center;
  gap: 0.4rem;
  color: var(--muted-foreground);
  font-size: 0.76rem;
}
.usage-item[data-metric='memory'] {
  --metric-color: #7774df;
}
.usage-item[data-metric='disk'] {
  --metric-color: #37a988;
}
.usage-item[data-metric='bandwidth'] {
  --metric-color: #208dca;
}
.usage-ring {
  position: relative;
  display: grid;
  width: min(100%, 3.5rem);
  aspect-ratio: 1;
  place-items: center;
  isolation: isolate;
  border-radius: 50%;
  background: conic-gradient(var(--metric-color) var(--share), var(--provision-panel-line) 0);
  color: var(--foreground);
  font-size: clamp(0.65rem, 1vw, 0.85rem);
  font-weight: 650;
}
.usage-ring::before {
  position: absolute;
  z-index: -1;
  inset: 0.27rem;
  border-radius: 50%;
  background: var(--card);
  content: '';
}
.provision-cost {
  padding-top: 0.65rem;
}
.provision-cost strong {
  color: var(--provision-accent);
  font-size: 1.55rem;
}
.provision-cost span {
  color: var(--muted-foreground);
  font-size: 0.82rem;
}
.advanced-stack {
  display: grid;
  min-width: 0;
  gap: 0.6rem;
}
.advanced-item {
  min-width: 0;
  border: 0;
  border-bottom: 1px solid var(--provision-panel-line);
}
.advanced-item:last-child {
  border-bottom: 0;
}
.advanced-item :deep([data-slot='accordion-trigger']) {
  min-width: 0;
  align-items: center;
  justify-content: flex-start !important;
  gap: 0.65rem;
  padding: 0.65rem 0.8rem;
  color: var(--foreground);
}
.advanced-item :deep([data-slot='accordion-trigger']:hover) {
  background: var(--muted);
  text-decoration: none;
}
.advanced-item :deep([data-slot='accordion-trigger'] > svg:last-child) {
  margin-inline-start: auto;
}
.advanced-summary {
  padding: 0.12rem 0.4rem;
  border-radius: 0.35rem;
  color: var(--muted-foreground);
  background: var(--muted);
  font-size: 0.75rem;
  font-weight: 400;
}
.advanced-item :deep([data-slot='accordion-content']) {
  animation: none;
}
.advanced-item :deep([data-slot='accordion-content'][data-state='closed']) {
  display: none;
}
.advanced-item :deep(.advanced-content) {
  margin: 0 0.8rem;
  padding: 0.9rem 0 1rem;
  border-top: 1px solid var(--border);
}
.provision-footer {
  flex: none;
  padding: 0.8rem var(--provision-gutter);
  border-top: 1px solid var(--border);
  background: var(--card);
}
.provision-footer button {
  min-height: 2.25rem;
}
.provision-footer :deep(.notice) {
  margin: 0 0 0.55rem;
}
.provision-primary {
  color: white;
  background: var(--provision-action);
}
.provision-primary:hover {
  background: var(--provision-action-hover);
}
@media (max-width: 1050px) {
  .provision-workspace.with-overview {
    grid-template-columns: minmax(0, 1fr);
  }
  .provision-overview {
    position: static;
  }
}
@media (max-width: 700px) {
  .provision-shell {
    flex-direction: column;
  }
  .provision-progress {
    width: auto;
    padding: 0.6rem var(--provision-gutter);
    border-inline-end: 0;
    border-bottom: 1px solid var(--provision-panel-line);
  }
  .provision-steps {
    display: none;
  }
  .provision-steps-compact {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.8rem;
  }
}
@media (max-width: 590px) {
  .provision-picker {
    grid-template-columns: minmax(0, 1fr);
  }

  .picker-sidebar {
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 8rem), 1fr));
    padding: 0 0 0.75rem;
    border-inline-end: 0;
    border-bottom: 1px solid var(--border);
  }

  .picker-main {
    padding: 0.75rem 0 0;
  }

  .picker-sidebar > .picker-label {
    grid-column: 1 / -1;
  }

  .picker-sidebar .choice-card {
    padding-inline: 0.38rem;
    gap: 0.4rem;
  }

  .picker-sidebar .choice-arrow {
    display: none;
  }

  .provision-form :deep(.form-grid) {
    grid-template-columns: minmax(0, 1fr);
  }

  .provision-body {
    scrollbar-gutter: auto;
  }
}
@media (max-width: 505px) {
  .spec-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .next-caption {
    display: none;
  }
}
</style>
