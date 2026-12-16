<script setup>
import { Activity, Pencil, Plus, Server, Trash2 } from 'lucide-vue-next'
import { computed, onDeactivated, reactive, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import CatalogTools from '../components/CatalogTools.vue'
import Feedback from '../components/Feedback.vue'
import ManagedHosts from '../components/ManagedHosts.vue'
import PageHeader from '../components/PageHeader.vue'
import Badge from '../components/ui/Badge.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { businessId } from '../lib/businessId.mjs'
import { displayTime, taskStateLabels } from '../lib/display.js'
import { useCollection } from '../lib/useCollection.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean, permissions: { type: Array, default: () => [] } })
const emit = defineEmits(['openSection', 'openNodeMonitor', 'openNodeNetworkMonitor', 'openHostConsole', 'hostRenamed'])
const canWrite = computed(() => props.permissions.includes('nodes.write'))
const canListInstances = computed(() => props.permissions.includes('instances.read'))
const { rows, loading, error, refresh } = useCollection(props.api.nodes, () => props.active)
const hostTarget = ref(null)
const { rows: instances, loading: hostsLoading, error: hostsError } = useCollection(() => props.api.instances(), () => props.active && Boolean(hostTarget.value))
const hostRows = computed(() => instances.value.filter(instance => !instance.controllerHostId && businessId(instance.nodeId) === businessId(hostTarget.value?.id)))
const query = ref('')
const typeFilter = ref('')
const stateFilter = ref('')
const lineFilter = ref('')
const poolFilter = ref('')
const selected = ref([])
const isDisabled = row => ['0', '2'].includes(String(row.options?.state ?? 1))
const lineNames = computed(() => [...new Set(rows.value.map(row => row.options?.line_name).filter(Boolean))])
const poolNames = computed(() => [...new Set(rows.value.map(row => row.options?.ip_pool_name).filter(Boolean))])
const filtered = computed(() => rows.value.filter((row) => {
  const matchesQuery = `${row.name} ${row.id} ${row.url || ''} ${row.options?.line_name || ''} ${row.options?.ip_pool_name || ''}`.toLowerCase().includes(query.value.trim().toLowerCase())
  const matchesState = !stateFilter.value || (stateFilter.value === 'disabled') === isDisabled(row)
  return matchesQuery && (!typeFilter.value || row.type === typeFilter.value) && matchesState
    && (!lineFilter.value || row.options?.line_name === lineFilter.value)
    && (!poolFilter.value || row.options?.ip_pool_name === poolFilter.value)
}))
const selectedRows = computed(() => rows.value.filter(row => selected.value.includes(row.id)))
const allSelected = computed(() => filtered.value.length > 0 && filtered.value.every(row => selected.value.includes(row.id)))
watch([query, typeFilter, stateFilter, lineFilter, poolFilter], () => {
  selected.value = []
})
watch(rows, () => {
  selected.value = selected.value.filter(id => rows.value.some(row => row.id === id))
})
function selectAll(checked) {
  selected.value = checked ? filtered.value.map(row => row.id) : []
}

function reset() {
  query.value = ''
  typeFilter.value = ''
  stateFilter.value = ''
  lineFilter.value = ''
  poolFilter.value = ''
  selected.value = []
}

function baseOptions() {
  return {
    line_id: '',
    line_name: '',
    ip_pool_id: '',
    ip_pool_name: '',
    cpu_limit: 60,
    max_vm_number: 0,
    max_vm_memory: 0,
    max_vm_os_disk: 0,
    max_vm_data_disk: 0,
    host_cpu_cores: 0,
    host_memory_gb: 0,
    host_disk_gb: 0,
    host_bandwidth_mbps: 0,
    os_iops_min: 0,
    os_iops_max: 0,
    data_iops_min: 0,
    data_iops_max: 0,
    os_read: 0,
    os_write: 0,
    data_read: 0,
    data_write: 0,
    bandwidth_in: 0,
    template_path: '',
    os_path: '',
    data_path: '',
    iso_path: '',
    backup_path: '',
    dns1: '114.114.114.114',
    dns2: '8.8.8.8',
    switch1: '',
    switch2: '',
    switch3: '',
    forward_url: '',
    port_pool: '',
    min_port: 10000,
    max_port: 50000,
    no_port: '',
    is_vnc: 1,
    mdevid: 0,
    memory_dynamic: 0,
    ram_start: 512,
    diff_disk: 0,
    vlan_id1: 0,
    vlan_id2: 0,
    mscluster_node_name: '',
    mscluster_name: '',
    migrate_node: '',
    vnc_url: '',
    weight: 10,
    remark: '',
    state: 1,
  }
}
const defaults = () => ({ name: '', type: 'kvm', url: '', apiKey: '', options: baseOptions() })
const form = reactive(defaults())
const editingId = ref('')
const open = ref(false)
const keyVisible = ref(false)
const keyLoading = ref(false)
const keyReadError = ref('')
const keyReadAttempt = ref(0)
let loadedKey = ''
watch([open, editingId, canWrite, keyReadAttempt], async ([isOpen, id, allowed], _, onCleanup) => {
  if (!isOpen || !allowed) {
    form.apiKey = ''
    loadedKey = ''
    keyVisible.value = false
    keyLoading.value = false
    keyReadError.value = ''
    return
  }
  if (!id)
    return
  let current = true
  onCleanup(() => {
    current = false
  })
  keyLoading.value = true
  keyReadError.value = ''
  try {
    const { apiKey } = await props.api.nodeCredentials(id)
    if (current) {
      loadedKey = apiKey
      if (!form.apiKey)
        form.apiKey = loadedKey
    }
  }
  catch {
    if (current)
      keyReadError.value = '密钥读取失败'
  }
  finally {
    if (current)
      keyLoading.value = false
  }
}, { flush: 'sync' })
onDeactivated(() => {
  keyVisible.value = false
})
const saving = ref(false)
const deleting = ref(false)
const changingState = ref('')
const deleteTargets = ref([])
const formError = ref('')
const deleteError = ref('')
const success = ref('')
const lines = ref([])
const pools = ref([])
const catalogError = ref('')
const loadingCatalog = ref(false)
const reapplyTargets = ref([])
const reapplyLoading = ref(false)
const reapplyResults = ref(null)
const reapplyError = ref('')

function showReapply(rows) {
  reapplyTargets.value = rows
  reapplyResults.value = null
  reapplyError.value = ''
}

async function reapplyRules() {
  if (reapplyLoading.value)
    return
  reapplyLoading.value = true
  reapplyError.value = ''
  const results = []
  const failures = []
  let byInstanceId = new Map()
  if (canListInstances.value) {
    try {
      const items = await props.api.instances()
      byInstanceId = new Map(items.map(instance => [businessId(instance.id), instance.name]))
    }
    catch {}
  }
  for (const node of reapplyTargets.value) {
    try {
      const items = await props.api.reapplyNodeNetworkRules(node.id)
      results.push(...items.map(item => ({ ...item, nodeId: node.id, nodeName: node.name, instanceName: byInstanceId.get(businessId(item.instanceId)) })))
    }
    catch (failure) {
      failures.push(`${node.name}：${failure.message}`)
    }
  }
  reapplyError.value = failures.join('；')
  reapplyResults.value = !failures.length || results.length ? results : null
  reapplyLoading.value = false
}

const allocationFields = [
  { key: 'cpu_limit', label: 'CPU 使用率限制（%）', max: 100 },
  { key: 'max_vm_number', label: '最大云主机数量' },
  { key: 'max_vm_memory', label: '内存阈值（GB）' },
  { key: 'max_vm_os_disk', label: '系统盘阈值（GB）' },
  { key: 'max_vm_data_disk', label: '数据盘阈值（GB）' },
]
const capacityFields = [
  { key: 'host_cpu_cores', label: 'CPU 总核数' },
  { key: 'host_memory_gb', label: '内存总量（GB）' },
  { key: 'host_disk_gb', label: '数据卷容量（GB）' },
  { key: 'host_bandwidth_mbps', label: '带宽上限（Mbps）' },
]
const diskFields = [
  { key: 'os_iops_min', label: '系统盘最小 IOPS' },
  { key: 'os_iops_max', label: '系统盘最大 IOPS' },
  { key: 'data_iops_min', label: '数据盘最小 IOPS' },
  { key: 'data_iops_max', label: '数据盘最大 IOPS' },
]
const throughputFields = [
  { key: 'os_read', label: '系统盘读取（MB/s）' },
  { key: 'os_write', label: '系统盘写入（MB/s）' },
  { key: 'data_read', label: '数据盘读取（MB/s）' },
  { key: 'data_write', label: '数据盘写入（MB/s）' },
]
const pathFields = [
  { key: 'template_path', label: '系统母模板目录' },
  { key: 'os_path', label: '用户系统盘目录' },
  { key: 'data_path', label: '用户数据盘目录' },
  { key: 'iso_path', label: 'ISO 文件目录' },
  { key: 'backup_path', label: '云主机备份目录' },
]
const networkFields = [
  { key: 'dns1', label: 'DNS 1' },
  { key: 'dns2', label: 'DNS 2' },
  { key: 'switch1', label: '公网交换机' },
  { key: 'switch2', label: '内网交换机' },
  { key: 'switch3', label: 'NAT 交换机' },
  { key: 'vnc_url', label: 'VNC 地址' },
]

async function loadCatalog() {
  loadingCatalog.value = true
  catalogError.value = ''
  try {
    const [lineRows, poolRows] = await Promise.all([
      props.api.listResources('lines'),
      props.api.listResources('ip-pools'),
    ])
    lines.value = lineRows || []
    pools.value = poolRows || []
    if (!form.options.line_id && form.options.line_name) {
      const matches = lines.value.filter(line => line.name === form.options.line_name)
      if (matches.length === 1)
        form.options.line_id = businessId(matches[0].id)
    }
    if (!form.options.ip_pool_id && form.options.ip_pool_name) {
      const matches = pools.value.filter(pool => pool.name === form.options.ip_pool_name)
      if (matches.length === 1)
        form.options.ip_pool_id = businessId(matches[0].id)
    }
  }
  catch (failure) {
    catalogError.value = failure.message
  }
  finally {
    loadingCatalog.value = false
  }
}

function chooseCatalog(key, items, value) {
  if (value === '__legacy__')
    return
  const id = businessId(value)
  const selected = items.find(item => businessId(item.id) === id)
  form.options[`${key}_id`] = id
  form.options[`${key}_name`] = selected?.name || ''
}

function add() {
  Object.assign(form, defaults())
  editingId.value = ''
  formError.value = ''
  open.value = true
  loadCatalog()
}

function edit(row) {
  const existing = row.options || {}
  Object.assign(form, {
    name: row.name,
    type: row.type,
    url: row.url || '',
    apiKey: '',
    options: {
      ...baseOptions(),
      ...existing,
      line_id: businessId(existing.line_id),
      ip_pool_id: businessId(existing.ip_pool_id),
      state: isDisabled(row) ? 2 : 1,
      os_iops_max: existing.os_iops_max ?? existing.os_disk_maxiops ?? 0,
      data_iops_max: existing.data_iops_max ?? existing.data_disk_maxiops ?? 0,
      vlan_id1: existing.vlan_id1 ?? existing.vlanid1 ?? 0,
      vlan_id2: existing.vlan_id2 ?? existing.vlanid2 ?? 0,
      mscluster_node_name: existing.mscluster_node_name ?? existing.node_name ?? '',
    },
  })
  editingId.value = row.id
  formError.value = ''
  open.value = true
  loadCatalog()
}

async function save() {
  formError.value = ''
  const numericKeys = [
    ...allocationFields.map(field => field.key),
    ...capacityFields.map(field => field.key),
    ...diskFields.map(field => field.key),
    ...throughputFields.map(field => field.key),
    'bandwidth_in',
    'min_port',
    'max_port',
    'mdevid',
    'ram_start',
    'vlan_id1',
    'vlan_id2',
    'weight',
  ]
  const numbers = Object.fromEntries(numericKeys.map(key => [key, Number(form.options[key])]))
  if (capacityFields.some(({ key }) => !Number.isFinite(numbers[key]) || numbers[key] < 0) || !Number.isInteger(numbers.host_cpu_cores)) {
    formError.value = '请填写有效的宿主机容量。'
    return
  }
  if ((numbers.os_iops_min > numbers.os_iops_max && numbers.os_iops_max > 0)
    || (numbers.data_iops_min > numbers.data_iops_max && numbers.data_iops_max > 0)) {
    formError.value = '最小 IOPS 应小于或等于最大 IOPS。'
    return
  }
  if (numbers.min_port > numbers.max_port) {
    formError.value = '最小端口应小于或等于最大端口。'
    return
  }
  saving.value = true
  success.value = ''
  const options = {
    ...form.options,
    ...numbers,
    os_disk_maxiops: numbers.os_iops_max,
    data_disk_maxiops: numbers.data_iops_max,
    vlanid1: numbers.vlan_id1,
    vlanid2: numbers.vlan_id2,
    node_name: form.options.mscluster_node_name,
  }
  if (!options.line_id)
    delete options.line_id
  if (!options.ip_pool_id)
    delete options.ip_pool_id
  const apiKey = editingId.value && form.apiKey === loadedKey ? '' : form.apiKey
  const payload = { name: form.name.trim(), type: form.type, url: form.url.trim(), apiKey, options }
  try {
    if (editingId.value)
      await props.api.updateNode(editingId.value, payload)
    else await props.api.createNode(payload)
    success.value = `已${editingId.value ? '更新' : '添加'}节点 ${payload.name}`
    open.value = false
    await refresh()
  }
  catch (failure) {
    formError.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function toggleState(row) {
  changingState.value = row.id
  success.value = ''
  try {
    await props.api.updateNode(row.id, { name: row.name, type: row.type, url: row.url, apiKey: '', options: { ...row.options, state: isDisabled(row) ? 1 : 2 } })
    success.value = `已${isDisabled(row) ? '启用' : '停用'}节点 ${row.name}`
    await refresh()
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    changingState.value = ''
  }
}

async function remove() {
  if (deleting.value)
    return
  deleting.value = true
  deleteError.value = ''
  const failures = []
  const remaining = []
  let removed = 0
  for (const row of deleteTargets.value) {
    try {
      await props.api.deleteNode(row.id)
      selected.value = selected.value.filter(id => id !== row.id)
      removed++
    }
    catch (failure) {
      failures.push(`${row.name}：${failure.message}`)
      remaining.push(row)
    }
  }
  success.value = removed ? `已删除 ${removed} 个节点` : ''
  deleteError.value = failures.join('；')
  deleteTargets.value = remaining
  await refresh()
  deleting.value = false
}
</script>

<template>
  <PageHeader :icon="Server" title="节点管理" :busy="loading" @refresh="refresh" />
  <ManagedHosts :api="api" :active="active" :can-write="canWrite" :can-catalog="permissions.includes('resources.read')" @instances="id => emit('openSection', 'instances', { node: `host-${id}` })" @open-console="(id, name) => emit('openHostConsole', id, name)" @host-renamed="(id, name) => emit('hostRenamed', id, name)" />
  <section class="surface">
    <CatalogTools :busy="loading" @search="refresh" @reset="reset">
      <Input v-model="query" placeholder="节点名称 / 地址" aria-label="搜索节点" />
      <NativeSelect v-model="lineFilter" aria-label="筛选线路">
        <option value="">
          全部线路
        </option>
        <option v-for="line in lineNames" :key="line">
          {{ line }}
        </option>
      </NativeSelect>
      <NativeSelect v-model="poolFilter" aria-label="筛选 IP 池">
        <option value="">
          全部 IP 池
        </option>
        <option v-for="pool in poolNames" :key="pool">
          {{ pool }}
        </option>
      </NativeSelect>
      <NativeSelect v-model="stateFilter" aria-label="节点状态">
        <option value="">
          全部状态
        </option>
        <option value="enabled">
          启用
        </option>
        <option value="disabled">
          停用
        </option>
      </NativeSelect>
      <NativeSelect v-model="typeFilter" aria-label="虚拟化类型">
        <option value="">
          全部类型
        </option>
        <option value="kvm">
          KVM / PVE
        </option>
        <option value="hyperv">
          Hyper-V
        </option>
      </NativeSelect>
      <template v-if="canWrite" #actions>
        <Button @click="add">
          <Plus />添加钦州宿主机（Legacy）
        </Button>
        <Button variant="outline" :disabled="!selectedRows.length" @click="deleteError = ''; deleteTargets = selectedRows">
          <Trash2 />批量删除
        </Button>
        <Button variant="outline" :disabled="!selectedRows.length" @click="showReapply(selectedRows)">
          批量下发转发规则
        </Button>
      </template>
    </CatalogTools>
    <Feedback :loading="loading && !rows.length" :error="error" :empty="!filtered.length" :success="success" :empty-title="rows.length ? '没有匹配的节点' : '暂无节点'" />
    <div v-if="filtered.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead v-if="canWrite" scope="col">
              <input type="checkbox" :checked="allSelected" aria-label="选择全部节点" @change="selectAll($event.target.checked)">
            </TableHead>
            <TableHead scope="col">
              ID
            </TableHead><TableHead scope="col">
              节点名称
            </TableHead><TableHead scope="col">
              节点地址
            </TableHead><TableHead scope="col">
              线路
            </TableHead><TableHead scope="col">
              IP 池
            </TableHead><TableHead scope="col">
              当前主机数
            </TableHead><TableHead scope="col">
              允许主机数
            </TableHead><TableHead scope="col">
              状态
            </TableHead><TableHead scope="col">
              创建时间
            </TableHead><TableHead scope="col">
              更新时间
            </TableHead><TableHead scope="col" pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="row in filtered" :key="row.id">
            <TableCell v-if="canWrite">
              <input v-model="selected" type="checkbox" :value="row.id" :aria-label="`选择 ${row.name}`">
            </TableCell>
            <TableCell class="identifier">
              {{ row.id }}
            </TableCell>
            <TableCell class="font-semibold">
              {{ row.name }}
            </TableCell>
            <TableCell class="muted break-all">
              {{ row.url || '—' }}
            </TableCell>
            <TableCell>{{ row.options?.line_name || '—' }}</TableCell>
            <TableCell>{{ row.options?.ip_pool_name || '—' }}</TableCell>
            <TableCell>
              <Button v-if="canListInstances && row.instanceCount != null" size="sm" variant="link" :aria-label="`查看${row.name} 的云主机`" @click="hostTarget = row">
                {{ row.instanceCount }}
              </Button>
              <span v-else>{{ row.instanceCount ?? '—' }}</span>
            </TableCell>
            <TableCell>{{ row.options?.max_vm_number ?? '—' }}</TableCell>
            <TableCell>
              <Badge :tone="isDisabled(row) ? 'neutral' : 'positive'">
                {{ isDisabled(row) ? '已停用' : '已启用' }}
              </Badge>
            </TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(row.createdAt) }}
            </TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(row.updatedAt) }}
            </TableCell>
            <TableCell pinned-action>
              <div class="node-actions">
                <Button v-if="canWrite" size="sm" variant="outline" @click="edit(row)">
                  <Pencil />编辑
                </Button><Button v-if="canWrite" size="sm" variant="outline" @click="deleteError = ''; deleteTargets = [row]">
                  <Trash2 />删除
                </Button><Button size="sm" variant="outline" @click="emit('openNodeMonitor', row.id, row.name)">
                  <Activity />监控
                </Button><Button size="sm" variant="outline" @click="emit('openNodeNetworkMonitor', row.id, row.name)">
                  云主机
                </Button><Button v-if="canWrite" size="sm" variant="outline" @click="showReapply([row])">
                  重新下发转发规则
                </Button><Button v-if="canWrite" size="sm" variant="outline" :disabled="!!changingState" @click="toggleState(row)">
                  {{ isDisabled(row) ? '启用' : '停用' }}
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </section>
  <Dialog v-if="canWrite" :open="!!reapplyTargets.length" title="重新下发节点规则" :description="reapplyTargets.map((node) => node.name).join('、')" :busy="reapplyLoading" @update:open="!$event && (reapplyTargets = [])">
    <div class="dialog-form">
      <p>重新下发所选节点的端口转发规则，并重试迁移后的待处理规则。</p>
      <Feedback :error="reapplyError" />
      <div v-if="reapplyResults" class="table-wrap">
        <Table>
          <TableHeader><TableRow><TableHead>节点</TableHead><TableHead>实例</TableHead><TableHead>规则</TableHead><TableHead>结果</TableHead><TableHead>反馈</TableHead></TableRow></TableHeader>
          <TableBody>
            <TableRow v-for="item in reapplyResults" :key="`${item.nodeId}-${item.instanceId}-${item.ruleId}`">
              <TableCell>{{ item.nodeName }}</TableCell>
              <TableCell>
                {{ item.instanceName || '—' }}
              </TableCell><TableCell class="identifier">
                {{ item.ruleId }}
              </TableCell><TableCell>{{ item.error ? '待处理' : taskStateLabels[item.task?.state] || item.task?.state }}</TableCell><TableCell>{{ item.error || item.task?.message || '已完成' }}</TableCell>
            </TableRow>
            <TableRow v-if="!reapplyResults.length">
              <TableCell colspan="5">
                暂无需要重新下发的规则
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <p v-if="reapplyResults" class="muted">
        端口冲突可在实例详情中指定新的公网端口后重试。
      </p>
      <div class="dialog-actions">
        <Button variant="outline" :disabled="reapplyLoading" @click="reapplyTargets = []">
          关闭
        </Button>
        <Button :disabled="reapplyLoading" @click="reapplyRules">
          {{ reapplyLoading ? '逐条处理中…' : reapplyResults ? '重新执行' : '开始下发' }}
        </Button>
      </div>
    </div>
  </Dialog>
  <Dialog v-if="canListInstances" :open="!!hostTarget" title="云主机" wide @update:open="!$event && (hostTarget = null)">
    <Feedback :loading="hostsLoading" :error="hostsError" :empty="!hostRows.length" empty-title="暂无云主机" />
    <div v-if="hostRows.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow><TableHead>主机名</TableHead><TableHead>物理节点</TableHead><TableHead>配置</TableHead><TableHead>分配 IP</TableHead><TableHead>操作系统</TableHead><TableHead>开通日期</TableHead><TableHead>到期日期</TableHead></TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="instance in hostRows" :key="instance.id">
            <TableCell>{{ instance.name }}</TableCell><TableCell>{{ hostTarget?.name }}</TableCell>
            <TableCell>{{ instance.cpu }} 核 · {{ instance.memoryMB }} MB · {{ instance.diskGB }} GB</TableCell>
            <TableCell>{{ instance.ipAddresses?.join('、') || '—' }}</TableCell>
            <TableCell>{{ instance.os || '—' }}</TableCell>
            <TableCell>{{ displayTime(instance.openedAt) }}</TableCell><TableCell>{{ displayTime(instance.expiresAt) }}</TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </Dialog>
  <Dialog v-if="canWrite" v-model:open="open" :title="editingId ? '修改物理宿主机' : '添加钦州宿主机（Legacy）'" :busy="saving" wide>
    <form class="dialog-form node-form" @submit.prevent="save">
      <fieldset class="node-section">
        <legend>基本信息</legend>
        <div class="form-grid">
          <label class="field">节点名称<Input v-model="form.name" required maxlength="80" /></label>
          <label class="field">虚拟化类型<NativeSelect v-model="form.type" required><option value="kvm">KVM / PVE</option><option value="hyperv">Hyper-V</option></NativeSelect></label>
          <label class="field">线路<NativeSelect :model-value="form.options.line_id || (form.options.line_name ? '__legacy__' : '')" @change="chooseCatalog('line', lines, $event.target.value)">
            <option value="">请选择线路</option>
            <option v-if="(form.options.line_id || form.options.line_name) && !lines.some((line) => businessId(line.id) === form.options.line_id)" :value="form.options.line_id || '__legacy__'">{{ form.options.line_name || form.options.line_id }}</option>
            <option v-for="line in lines" :key="line.id" :value="line.id">{{ line.name }}{{ line.disabled ? '（已停用）' : '' }}</option>
          </NativeSelect></label>
          <label class="field">IP 池<NativeSelect :model-value="form.options.ip_pool_id || (form.options.ip_pool_name ? '__legacy__' : '')" @change="chooseCatalog('ip_pool', pools, $event.target.value)">
            <option value="">请选择 IP 池</option>
            <option v-if="(form.options.ip_pool_id || form.options.ip_pool_name) && !pools.some((pool) => businessId(pool.id) === form.options.ip_pool_id)" :value="form.options.ip_pool_id || '__legacy__'">{{ form.options.ip_pool_name || form.options.ip_pool_id }}</option>
            <option v-for="pool in pools" :key="pool.id" :value="pool.id">{{ pool.name }}</option>
          </NativeSelect></label>
          <label class="field">节点状态<NativeSelect v-model.number="form.options.state"><option :value="1">启用</option><option :value="2">停用</option></NativeSelect></label>
        </div>
        <div v-if="catalogError" class="field">
          <Feedback :error="catalogError" /><Button type="button" variant="outline" :disabled="loadingCatalog" @click="loadCatalog">
            重新加载线路和 IP 池
          </Button>
        </div>
        <label class="field">节点服务地址<Input v-model="form.url" required type="url" placeholder="https://node.example.com" /></label>
        <div class="field">
          <label for="node-api-key">节点通信密钥</label>
          <div class="node-key-field">
            <Input id="node-api-key" v-model="form.apiKey" name="apiKey" :required="!editingId" :type="keyVisible ? 'text' : 'password'" autocomplete="new-password" maxlength="512" :disabled="keyLoading || saving" :placeholder="keyLoading ? '正在读取密钥…' : editingId ? '留空保留原密钥' : ''" />
            <Button v-if="editingId" variant="outline" :disabled="keyLoading || saving" @click="keyVisible = !keyVisible">
              {{ keyVisible ? '隐藏密钥' : '显示密钥' }}
            </Button>
          </div>
          <div v-if="keyReadError" class="node-key-field">
            <Feedback :error="keyReadError" />
            <Button variant="outline" size="sm" :disabled="saving" @click="keyReadAttempt++">
              重试
            </Button>
          </div>
        </div>
        <label class="field">备注<Input v-model="form.options.remark" /></label>
      </fieldset>
      <fieldset class="node-section">
        <legend>资源分配</legend>
        <div class="form-grid">
          <label v-for="field in allocationFields" :key="field.key" class="field">{{ field.label }}<Input v-model.number="form.options[field.key]" type="number" min="0" :max="field.max" step="1" /></label>
          <label class="field">节点权重<Input v-model.number="form.options.weight" type="number" min="0" step="1" /></label>
          <label v-for="field in capacityFields" :key="field.key" class="field">{{ field.label }}<Input v-model.number="form.options[field.key]" type="number" min="0" :step="field.key === 'host_cpu_cores' ? '1' : 'any'" placeholder="0 使用节点上报" /></label>
        </div>
      </fieldset>
      <fieldset class="node-section">
        <legend>磁盘性能</legend>
        <div class="form-grid">
          <label v-for="field in diskFields" :key="field.key" class="field">{{ field.label }}<Input v-model.number="form.options[field.key]" type="number" min="0" step="1" /></label>
        </div>
        <div v-if="form.type === 'kvm'" class="form-grid">
          <label v-for="field in throughputFields" :key="field.key" class="field">{{ field.label }}<Input v-model.number="form.options[field.key]" type="number" min="0" step="1" /></label>
        </div>
      </fieldset>
      <fieldset class="node-section">
        <legend>存储路径</legend>
        <div class="form-grid">
          <label v-for="field in pathFields" :key="field.key" class="field">{{ field.label }}<Input v-model="form.options[field.key]" /></label>
        </div>
      </fieldset>
      <fieldset class="node-section">
        <legend>网络配置</legend>
        <div class="form-grid">
          <label v-for="field in networkFields" :key="field.key" class="field">{{ field.label }}<Input v-model="form.options[field.key]" /></label>
          <label class="field">默认下行带宽（MB）<Input v-model.number="form.options.bandwidth_in" type="number" min="0" step="1" /></label>
        </div>
      </fieldset>
      <fieldset class="node-section">
        <legend>转发配置</legend>
        <div class="form-grid">
          <label class="field">转发节点 API<Input v-model="form.options.forward_url" /></label>
          <label class="field">共享端口池名称<Input v-model="form.options.port_pool" placeholder="同一出口有多个域名时，填写相同名称" /></label>
          <label class="field">排除端口<Input v-model="form.options.no_port" placeholder="多个端口以英文逗号分隔" /></label>
          <label class="field">最小端口<Input v-model.number="form.options.min_port" type="number" min="1" max="65535" step="1" /></label>
          <label class="field">最大端口<Input v-model.number="form.options.max_port" type="number" min="1" max="65535" step="1" /></label>
        </div>
      </fieldset>
      <fieldset v-if="form.type === 'kvm'" class="node-section">
        <legend>PVE 配置</legend>
        <div class="form-grid">
          <label class="field">VNC<NativeSelect v-model.number="form.options.is_vnc"><option :value="1">开启</option><option :value="2">关闭</option></NativeSelect></label>
          <label class="field">显卡序号<Input v-model.number="form.options.mdevid" type="number" min="0" step="1" /></label>
        </div>
      </fieldset>
      <fieldset v-else class="node-section">
        <legend>Hyper-V 配置</legend>
        <div class="form-grid">
          <label class="field">动态内存<NativeSelect v-model.number="form.options.memory_dynamic"><option :value="0">关闭</option><option :value="1">开启</option></NativeSelect></label>
          <label class="field">最小内存（MB）<Input v-model.number="form.options.ram_start" type="number" min="0" step="1" /></label>
          <label class="field">快速创建模式<NativeSelect v-model.number="form.options.diff_disk"><option :value="0">关闭</option><option :value="1">开启</option></NativeSelect></label>
          <label class="field">网卡 1 默认 VLAN<Input v-model.number="form.options.vlan_id1" type="number" min="0" max="4094" step="1" /></label>
          <label class="field">网卡 2 默认 VLAN<Input v-model.number="form.options.vlan_id2" type="number" min="0" max="4094" step="1" /></label>
          <label class="field">集群节点名称<Input v-model="form.options.mscluster_node_name" /></label>
          <label class="field">集群名称<Input v-model="form.options.mscluster_name" /></label>
          <label class="field">迁移内网 IP<Input v-model="form.options.migrate_node" /></label>
        </div>
      </fieldset>
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button variant="outline" :disabled="saving" @click="open = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          {{ saving ? '正在保存…' : '保存节点' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <Dialog v-if="canWrite" :open="deleteTargets.length > 0" title="删除节点" :description="`确认删除选中的 ${deleteTargets.length} 个节点？`" :busy="deleting" @update:open="!$event && (deleteTargets = [])">
    <p>节点：{{ deleteTarget?.name }}</p>
    <Feedback :error="deleteError" />
    <div class="dialog-actions">
      <Button variant="outline" :disabled="deleting" @click="deleteTargets = []">
        取消
      </Button><Button variant="destructive" :disabled="deleting" @click="remove">
        {{ deleting ? '正在删除…' : '确认删除' }}
      </Button>
    </div>
  </Dialog>
</template>

<style scoped>
.node-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.node-form {
  padding-top: 4px;
}
.node-section {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin: 0;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.node-section legend {
  padding: 0 6px;
  color: var(--foreground);
  font-weight: 600;
}
.node-section .hint {
  margin: 0;
}
.node-key-field {
  display: flex;
  align-items: center;
  gap: 8px;
}
</style>
