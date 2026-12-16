<script setup>
import { ArrowUpRight, Layers3, Plus } from 'lucide-vue-next'
import { computed, inject, ref, watch } from 'vue'
import { routeLocationKey, routerKey } from 'vue-router'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import CatalogTools from '../components/CatalogTools.vue'
import Feedback from '../components/Feedback.vue'
import InstanceCreateDialog from '../components/InstanceCreateDialog.vue'
import InstanceEditDialog from '../components/InstanceEditDialog.vue'
import PageHeader from '../components/PageHeader.vue'
import StateBadge from '../components/StateBadge.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { businessId } from '../lib/businessId.mjs'
import { displayTime, instanceStateLabels } from '../lib/display.js'
import { useCollection } from '../lib/useCollection.js'
import InstanceBatchActions from './InstanceBatchActions.vue'
import InstanceNetwork from './InstanceNetwork.vue'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean, permissions: { type: Array, default: () => [] } })
const emit = defineEmits(['openInstance'])
const canWrite = computed(() => props.permissions.includes('instances.write'))
const canListNodes = computed(() => props.permissions.includes('nodes.read'))
const canCreate = computed(() => canWrite.value && canListNodes.value && props.permissions.includes('resources.read'))
const { rows, loading, error, refresh } = useCollection(props.api.instances, () => props.active)
const { rows: nodes } = useCollection(props.api.nodes, () => props.active && canListNodes.value)
const route = inject(routeLocationKey, null)
const router = inject(routerKey, null)
const query = ref('')
const ipQuery = ref('')
const state = ref('')
const { rows: managed } = useCollection(() => props.api.managedHosts(), () => props.active && canListNodes.value && !!props.api.managedHosts)
const { rows: lines } = useCollection(() => props.api.listResources('lines'), () => props.active && props.permissions.includes('resources.read') && !!props.api.listResources)
const hostByKey = computed(() => new Map(managed.value.map(h => [`host-${h.id}`, h])))
const nodeKey = row => Number(row.controllerHostId) > 0 ? `host-${row.controllerHostId}` : businessId(row.nodeId)
const nodeName = row => hostByKey.value.get(nodeKey(row))?.name || (Number(row.controllerHostId) > 0 ? `新控制器 #${row.controllerHostId}` : instanceNode(row)?.name || row.nodeId)
const nodeFilter = ref('')
const expiryFrom = ref('')
const expiryTo = ref('')
const page = ref(1)
const pageSize = ref(20)
const selected = ref([])
const batchActions = ref(null)
const editingRow = ref(null)
const networkRow = ref(null)
const editNotice = ref('')
const creating = ref(false)
const submitted = ref(null)
const nodeById = computed(() => new Map(nodes.value.map(row => [businessId(row.id), row])))
const instanceNode = row => nodeById.value.get(businessId(row.nodeId))
const filtered = computed(() => rows.value.filter((row) => {
  const expiry = row.expiresAt ? new Date(row.expiresAt).getTime() : null
  return (!state.value || row.state === state.value)
    && (!nodeFilter.value || nodeKey(row) === nodeFilter.value)
    && (!expiryFrom.value || (expiry !== null && expiry >= new Date(`${expiryFrom.value}T00:00:00`).getTime()))
    && (!expiryTo.value || (expiry !== null && expiry <= new Date(`${expiryTo.value}T23:59:59.999`).getTime()))
    && (!ipQuery.value.trim() || (row.ipAddresses || []).some(ip => ip.toLowerCase().includes(ipQuery.value.trim().toLowerCase())))
    && `${row.name} ${row.os || ''} ${(row.ipAddresses || []).join(' ')} ${nodeName(row)} ${instanceNode(row)?.name || ''}`.toLowerCase().includes(query.value.trim().toLowerCase())
}))
const pageCount = computed(() => Math.max(1, Math.ceil(filtered.value.length / pageSize.value)))
const pageRows = computed(() => filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
const selectedRows = computed(() => filtered.value.filter(row => selected.value.includes(row.id)))
const pageSelected = computed(() => pageRows.value.length > 0 && pageRows.value.every(row => selected.value.includes(row.id)))
watch([query, ipQuery, state, nodeFilter, expiryFrom, expiryTo, pageSize], () => {
  page.value = 1
  selected.value = []
})
watch(pageCount, (count) => {
  page.value = Math.min(page.value, count)
})
watch(rows, () => {
  selected.value = selected.value.filter(id => rows.value.some(row => row.id === id))
})
watch(() => props.active, (active) => {
  if (!active) {
    editingRow.value = null
    networkRow.value = null
    creating.value = false
  }
})
let lastRoutedNode = ''
watch(() => [route?.meta.section, route?.query.node], ([section, value]) => {
  if (section !== 'instances')
    return
  const node = businessId(value)
  if (node !== lastRoutedNode) {
    lastRoutedNode = node
    nodeFilter.value = node
  }
}, { immediate: true })
function changeNodeFilter(value) {
  const node = businessId(value)
  nodeFilter.value = node
  if (route?.meta.section === 'instances' && route.query.node) {
    const queryParams = { ...route.query, node: node ? String(node) : undefined }
    router?.replace({ path: route.path, query: queryParams })
  }
}
function selectPage(checked) {
  const current = new Set(selected.value)
  for (const row of pageRows.value) {
    if (checked)
      current.add(row.id)
    else current.delete(row.id)
  }
  selected.value = [...current]
}
function resetFilters() {
  query.value = ''
  ipQuery.value = ''
  state.value = ''
  changeNodeFilter('')
  expiryFrom.value = ''
  expiryTo.value = ''
  selected.value = []
}
function editInstance(row) {
  editNotice.value = ''
  editingRow.value = row
}

function finishEdit(notice) {
  editingRow.value = null
  editNotice.value = notice
  refresh()
}

function finishCreate(task) {
  submitted.value = task
  creating.value = false
  refresh()
}
</script>

<template>
  <PageHeader :icon="Layers3" title="实例管理" :busy="loading" @refresh="refresh" />
  <Feedback :success="editNotice" />
  <Feedback v-if="submitted?.state === 'failed'" :error="submitted.message || `${submitted.name} 开通失败。`" />
  <div v-else-if="submitted" class="notice notice-info submitted" role="status">
    <span>{{ submitted.name }} 的开通任务已提交。任务 ID：{{ submitted.id }}<template v-if="submitted.message"> · {{ submitted.message }}</template></span>
    <StateBadge :state="submitted.state" task />
    <Button v-if="submitted.instanceId" variant="outline" size="sm" @click="emit('openInstance', submitted.instanceId, submitted.name)">
      查看实例<ArrowUpRight />
    </Button>
  </div>
  <section class="surface">
    <CatalogTools :busy="loading" @search="refresh" @reset="resetFilters">
      <Input v-model="query" placeholder="主机名称" aria-label="搜索实例" />
      <Input v-model="ipQuery" placeholder="IP 地址" aria-label="搜索 IP 地址" />
      <label class="field">到期开始日期<Input v-model="expiryFrom" type="date" aria-label="到期起始日期" /></label>
      <label class="field">到期结束日期<Input v-model="expiryTo" type="date" :min="expiryFrom" aria-label="到期截止日期" /></label>
      <NativeSelect :model-value="nodeFilter" class="filter-select" aria-label="筛选物理节点" @change="changeNodeFilter($event.target.value)">
        <option value="">
          全部节点
        </option>
        <option v-if="nodeFilter && !nodeById.has(nodeFilter) && !hostByKey.has(nodeFilter)" :value="nodeFilter">
          {{ nodeFilter }}
        </option>
        <optgroup v-if="managed.length" label="新控制器">
          <option v-for="host in managed" :key="host.id" :value="`host-${host.id}`">{{ host.name }} · {{ host.platform === 'hyperv' ? 'Hyper-V' : 'PVE' }}</option>
        </optgroup>
        <optgroup label="钦州 Legacy">
        <option v-for="node in nodes" :key="node.id" :value="node.id">
          {{ node.name }}
        </option>
        </optgroup>
      </NativeSelect>
      <NativeSelect v-model="state" class="filter-select" aria-label="筛选实例状态">
        <option value="">
          全部状态
        </option>
        <option v-for="(label, value) in instanceStateLabels" :key="value" :value="value">
          {{ label }}
        </option>
      </NativeSelect>
      <template v-if="canWrite" #actions>
        <Button v-if="canCreate" @click="creating = true">
          <Plus />开通实例
        </Button>
        <InstanceBatchActions ref="batchActions" :api="api" :instances="selectedRows" :nodes="nodes" @complete="refresh">
          <Button size="sm" variant="outline" :disabled="selectedRows.length !== 1" @click="networkRow = selectedRows[0]">
            设置 IP
          </Button>
        </InstanceBatchActions>
      </template>
    </CatalogTools>
    <Feedback :loading="loading && !rows.length" :error="error" :empty="!filtered.length" :empty-title="rows.length ? '没有匹配的实例' : '暂无实例'" />
    <Table v-if="filtered.length" class="instance-table">
      <TableHeader>
        <TableRow>
          <TableHead v-if="canWrite" scope="col">
            <input type="checkbox" :checked="pageSelected" aria-label="选择当前页全部实例" @change="selectPage($event.target.checked)">
          </TableHead>
          <TableHead scope="col">
            主机名称
          </TableHead><TableHead scope="col">
            状态
          </TableHead><TableHead scope="col">
            线路
          </TableHead><TableHead scope="col">
            物理节点
          </TableHead><TableHead scope="col">
            配置
          </TableHead><TableHead scope="col">
            分配 IP
          </TableHead><TableHead scope="col">
            操作系统
          </TableHead><TableHead scope="col">
            开通日期
          </TableHead><TableHead scope="col">
            到期日期
          </TableHead><TableHead scope="col" pinned-action>
            操作
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        <TableRow v-for="row in pageRows" :key="row.id">
          <TableCell v-if="canWrite">
            <input v-model="selected" type="checkbox" :value="row.id" :aria-label="`选择 ${row.name}`">
          </TableCell>
          <TableCell class="font-semibold">
            {{ row.name }}
          </TableCell>
          <TableCell><StateBadge :state="row.state" /></TableCell>
          <TableCell>{{ row.console?.lineName || lines.find(line => String(line.id) === String(instanceNode(row)?.options?.line_id))?.name || instanceNode(row)?.options?.line_name || '—' }}</TableCell>
          <TableCell>{{ nodeName(row) }}<div class="text-xs text-muted-foreground">{{ Number(row.controllerHostId) > 0 ? `新控制器 · ${instanceNode(row)?.name || row.nodeId}` : '钦州 Legacy' }}</div></TableCell>
          <TableCell class="muted whitespace-nowrap">
            {{ row.cpu }} 核 · {{ row.memoryMB }} MB · {{ row.diskGB }} GB
          </TableCell>
          <TableCell>
            <div v-for="ip in row.ipAddresses || []" :key="ip" class="identifier">
              {{ ip }}
            </div><span v-if="!row.ipAddresses?.length">—</span>
          </TableCell>
          <TableCell>{{ row.os || '—' }}</TableCell>
          <TableCell class="whitespace-nowrap">
            {{ displayTime(row.openedAt) }}
          </TableCell>
          <TableCell class="whitespace-nowrap">
            {{ displayTime(row.expiresAt) }}
          </TableCell>
          <TableCell pinned-action>
            <div class="flex items-center gap-1 sm:gap-2">
              <Button size="sm" class="bg-blue-700 px-2 text-white hover:bg-blue-800 dark:bg-blue-300 dark:text-blue-950 dark:hover:bg-blue-200" :aria-label="`打开 ${row.name} 控制台`" @click="emit('openInstance', row.id, row.name)">
                控制台<ArrowUpRight />
              </Button>
              <Button v-if="canWrite" variant="outline" size="sm" class="border-amber-300 bg-amber-50 px-2 text-amber-900 hover:bg-amber-100 hover:text-amber-950 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-200 dark:hover:bg-amber-900 dark:hover:text-amber-100" :aria-label="`编辑 ${row.name}`" @click="editInstance(row)">
                编辑
              </Button>
              <Button v-if="canWrite" variant="outline" size="sm" class="border-red-300 bg-red-50 px-2 text-red-800 hover:bg-red-100 hover:text-red-950 dark:border-red-900 dark:bg-red-950 dark:text-red-200 dark:hover:bg-red-900 dark:hover:text-red-100" :aria-label="`删除 ${row.name}`" @click="batchActions?.confirm('delete', [row])">
                删除
              </Button>
            </div>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
    <div v-if="filtered.length" class="flex flex-wrap items-center justify-between gap-3 p-4">
      <span class="text-sm text-muted-foreground">匹配 {{ filtered.length }} 台 · 第 {{ page }} / {{ pageCount }} 页</span>
      <div class="flex items-center gap-2">
        <NativeSelect v-model.number="pageSize" aria-label="每页数量">
          <option v-for="size in [10, 20, 30, 40, 50, 60, 80, 90, 100]" :key="size" :value="size">
            {{ size }} 条 / 页
          </option>
        </NativeSelect><Button variant="outline" :disabled="page <= 1" @click="page--">
          上一页
        </Button><Button variant="outline" :disabled="page >= pageCount" @click="page++">
          下一页
        </Button>
      </div>
    </div>
  </section>
  <InstanceEditDialog
    v-if="canWrite && editingRow"
    :key="editingRow.id"
    :api="api"
    :row="editingRow"
    :node="instanceNode(editingRow)"
    @close="editingRow = null"
    @saved="finishEdit"
  />
  <Dialog v-if="canWrite && networkRow" :open="true" title="设置 IP" wide @update:open="!$event && (networkRow = null)">
    <InstanceNetwork :key="networkRow.id" :api="api" :instance-id="networkRow.id" active embedded @updated="refresh" />
  </Dialog>
  <InstanceCreateDialog
    v-if="canCreate && creating"
    :initial-node="nodeFilter"
    :can-manage-hosts="permissions.includes('nodes.write')"
    :api="api"
    @close="creating = false"
    @submitted="finishCreate"
  />
</template>
