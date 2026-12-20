<script setup>
import { Boxes, Pencil, Plus, Trash2 } from 'lucide-vue-next'
import { computed, onMounted, reactive, ref, shallowRef, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { DEFAULT_PAGE_SIZE, PAGE_SIZES } from '@/constants/app'

import CatalogTools from '../components/CatalogTools.vue'
import Feedback from '../components/Feedback.vue'
import LineImageDialog from '../components/LineImageDialog.vue'
import PageHeader from '../components/PageHeader.vue'
import Badge from '../components/ui/Badge.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { businessId } from '../lib/businessId.mjs'
import { displayTime } from '../lib/display.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean, kind: { type: String, required: true }, permissions: { type: Array, default: () => [] } })
const canWrite = computed(() => props.permissions.includes('resources.write'))
const descriptions = {
  'areas': { title: '地区管理', name: '地区', primary: 'name' },
  'lines': { title: '线路管理', name: '线路', primary: 'name' },
  'ip-pools': { title: 'IP 池管理', name: 'IP 池', primary: 'name' },
  'public-ips': { title: '公网 IP 管理', name: '公网 IP', primary: 'ip' },
  'private-ips': { title: '私网 IP 管理', name: '私网 IP', primary: 'ip' },
  'nat-ips': { title: 'NAT IP 管理', name: 'NAT IP', primary: 'ip' },
}
const info = computed(() => descriptions[props.kind])
const ipKind = computed(() => ['public-ips', 'private-ips', 'nat-ips'].includes(props.kind))
const supportsState = computed(() => ['areas', 'lines'].includes(props.kind))
const rows = shallowRef([])
const areas = ref([])
const pools = ref([])
const images = ref([])
const loading = ref(false)
const error = ref('')
const success = ref('')
const query = ref('')
const areaQuery = ref('')
const instanceQuery = ref('')
const usageFilter = ref('')
const stateFilter = ref('')
const poolFilter = ref('')
const page = ref(1)
const pageSize = ref(DEFAULT_PAGE_SIZE)
const selected = ref([])
const selectedIds = computed(() => new Set(selected.value))
const areaNames = computed(() => new Map(areas.value.map(area => [businessId(area.id), area.name])))
const poolNames = computed(() => new Map(pools.value.map(pool => [businessId(pool.id), pool.name])))
const filters = computed(() => ({
  text: query.value.trim().toLowerCase(),
  area: areaQuery.value.trim().toLowerCase(),
  instance: instanceQuery.value.trim().toLowerCase(),
  usage: usageFilter.value,
  pool: businessId(poolFilter.value),
  state: stateFilter.value,
}))
const hasFilters = computed(() => Object.values(filters.value).some(Boolean))
const filtered = computed(() => {
  if (!hasFilters.value)
    return rows.value
  const { text, area, instance, usage, pool, state } = filters.value
  return rows.value.filter(row =>
    (!usage || (usage === 'used') === Boolean(row.instanceId || row.used))
    && (!pool || businessId(row.poolId) === pool)
    && (!state || (state === 'enabled') === !row.disabled)
    && (!area || (row.areaName || areaNames.value.get(businessId(row.areaId)) || '').toLowerCase().includes(area))
    && (!instance || (row.instanceName || '').toLowerCase().includes(instance))
    && (!text || [row.id, row.name, row.ip, row.netmask, row.gateway, row.remark, row.instanceName, row.areaName, row.poolName].join(' ').toLowerCase().includes(text)),
  )
})
const pageCount = computed(() => Math.max(1, Math.ceil(filtered.value.length / pageSize.value)))
const pageRows = computed(() => filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
const open = ref(false)
const saving = ref(false)
const formError = ref('')
const editingId = ref('')
const deleting = ref(false)
const deleteTargets = ref([])
const deleteError = ref('')
const inspectLine = ref(null)
const defaults = () => ({ controllerPolicy: 'auto', schedulePolicy: 'resources', imagePolicy: 'union', natCidr: '', natGateway: '', name: '', remark: '', disabled: false, areaId: '', snapshotNum: 1, backupNum: 1, portNum: 2, domainNum: 1, reinstallNum: 5, imageIds: [], ip: '', endIp: '', batch: false, netmask: '', gateway: '', poolId: '' })
const form = reactive(defaults())
const lineNumbers = [
  { key: 'snapshotNum', label: '快照数量' },
  { key: 'backupNum', label: '备份数量' },
  { key: 'portNum', label: '共享 IP 端口数' },
  { key: 'domainNum', label: '共享 IP 域名数' },
  { key: 'reinstallNum', label: '每日重装系统次数' },
]

async function refresh() {
  const currentKind = props.kind
  loading.value = true
  error.value = ''
  try {
    const requests = [props.api.listResources(currentKind)]
    if (currentKind === 'lines')
      requests.push(props.api.listResources('areas'), props.api.listResources('images'))
    if (['public-ips', 'private-ips'].includes(currentKind))
      requests.push(props.api.listResources('ip-pools'))
    const result = await Promise.all(requests)
    if (currentKind !== props.kind)
      return
    rows.value = result[0] || []
    if (currentKind === 'lines')
      [areas.value, images.value] = result.slice(1)
    if (['public-ips', 'private-ips'].includes(currentKind))
      pools.value = result[1] || []
    if (selected.value.length) {
      const presentIds = new Set(rows.value.map(row => row.id))
      selected.value = selected.value.filter(id => presentIds.has(id))
    }
  }
  catch (failure) {
    if (currentKind === props.kind)
      error.value = failure.message
  }
  finally {
    if (currentKind === props.kind)
      loading.value = false
  }
}
onMounted(() => {
  if (props.active)
    refresh()
})
watch(() => props.active, (active) => {
  if (active)
    refresh()
})
watch(() => props.kind, () => {
  reset()
  if (props.active)
    refresh()
})
watch([query, areaQuery, instanceQuery, usageFilter, stateFilter, poolFilter], () => {
  page.value = 1
  selected.value = []
})
watch(pageSize, () => {
  page.value = 1
})
watch(pageCount, (count) => {
  page.value = Math.min(page.value, count)
})
function search() {
  page.value = 1
}
function reset() {
  query.value = ''
  areaQuery.value = ''
  instanceQuery.value = ''
  usageFilter.value = ''
  stateFilter.value = ''
  poolFilter.value = ''
  page.value = 1
  selected.value = []
}
function add() {
  Object.assign(form, defaults())
  editingId.value = ''
  formError.value = ''
  open.value = true
}
function edit(row) {
  Object.assign(form, defaults(), row, {
    areaId: businessId(row.areaId),
    poolId: businessId(row.poolId),
    imageIds: (row.imageIds || []).map(businessId).filter(Boolean),
  })
  editingId.value = row.id
  formError.value = ''
  open.value = true
}
function body() {
  if (props.kind === 'areas' || props.kind === 'ip-pools')
    return { name: form.name.trim(), remark: form.remark, ...(supportsState.value ? { disabled: form.disabled } : {}) }
  if (props.kind === 'lines')
    return { controllerPolicy: form.controllerPolicy, schedulePolicy: form.schedulePolicy, imagePolicy: form.imagePolicy, name: form.name.trim(), remark: form.remark, disabled: form.disabled, ...(form.natCidr || form.natGateway || rows.value.some(r => r.id === editingId.value && r.natCidr) ? { natCidr: form.natCidr.trim(), natGateway: form.natGateway.trim() } : {}), areaId: businessId(form.areaId), ...Object.fromEntries(lineNumbers.map(({ key }) => [key, Number(form[key])])), imageIds: form.imageIds.map(businessId).filter(Boolean) }
  return { ip: form.ip.trim(), netmask: form.netmask.trim(), gateway: form.gateway.trim(), remark: form.remark, ...(props.kind !== 'nat-ips' ? { poolId: businessId(form.poolId) } : {}) }
}
async function save() {
  saving.value = true
  formError.value = ''
  success.value = ''
  try {
    const data = body()
    if (editingId.value) {
      await props.api.updateResource(props.kind, editingId.value, data)
    }
    else if (ipKind.value && form.batch) {
      const { ip, ...shared } = data
      await props.api.createResourcesBatch(props.kind, { ...shared, start: ip, end: form.endIp.trim() })
    }
    else {
      await props.api.createResource(props.kind, data)
    }
    success.value = `已${editingId.value ? '更新' : '添加'}${info.value.name}`
    open.value = false
    await refresh()
  }
  catch (failure) { formError.value = failure.message }
  finally { saving.value = false }
}
async function toggle(row) {
  error.value = ''
  try {
    await props.api.updateResource(props.kind, row.id, { ...row, disabled: !row.disabled })
    success.value = `已${row.disabled ? '启用' : '停用'}${info.value.name} ${row.name}`
    await refresh()
  }
  catch (failure) { error.value = failure.message }
}
async function remove() {
  deleting.value = true
  deleteError.value = ''
  const failures = []
  const remaining = []
  let removed = 0
  for (const row of deleteTargets.value) {
    try {
      await props.api.deleteResource(props.kind, row.id)
      removed++
    }
    catch (failure) {
      failures.push(`${row[info.value.primary]}：${failure.message}`)
      remaining.push(row)
    }
  }
  success.value = removed ? `已删除 ${removed} 项${info.value.name}` : ''
  deleteError.value = failures.join('；')
  deleteTargets.value = remaining
  await refresh()
  deleting.value = false
}
const pageSelected = computed(() => pageRows.value.length > 0 && pageRows.value.every(row => selectedIds.value.has(row.id)))
function selectPage(checked) {
  const selection = new Set(selected.value)
  for (const { id } of pageRows.value) {
    if (checked)
      selection.add(id)
    else selection.delete(id)
  }
  selected.value = [...selection]
}
</script>

<template>
  <PageHeader :icon="Boxes" :title="info.title" :busy="loading" @refresh="refresh" />
  <section class="surface">
    <CatalogTools :busy="loading" @search="search" @reset="reset">
      <Input v-if="kind === 'lines'" v-model="areaQuery" placeholder="地区名称" aria-label="搜索所属地区" />
      <Input v-model="query" :placeholder="ipKind ? 'IP 地址' : `${info.name}名称`" :aria-label="`搜索${info.name}`" />
      <NativeSelect v-if="supportsState" v-model="stateFilter" aria-label="状态">
        <option value="">
          全部状态
        </option><option value="enabled">
          已启用
        </option><option value="disabled">
          已停用
        </option>
      </NativeSelect>
      <NativeSelect v-if="ipKind && kind !== 'nat-ips'" v-model="poolFilter" aria-label="IP 池">
        <option value="">
          全部 IP 池
        </option><option v-for="pool in pools" :key="pool.id" :value="pool.id">
          {{ pool.name }}
        </option>
      </NativeSelect>
      <template v-if="ipKind">
        <Input v-model="instanceQuery" placeholder="所属云主机" aria-label="搜索所属云主机" />
        <NativeSelect v-model="usageFilter" aria-label="使用状态">
          <option value="">
            全部状态
          </option>
          <option value="used">
            已使用
          </option>
          <option value="available">
            未使用
          </option>
        </NativeSelect>
      </template>
      <template v-if="canWrite" #actions>
        <Button @click="add">
          <Plus />新增
        </Button>
        <Button variant="outline" :disabled="!selected.length" @click="deleteError = ''; deleteTargets = rows.filter((row) => selectedIds.has(row.id))">
          <Trash2 />批量删除
        </Button>
      </template>
    </CatalogTools>
    <Feedback :loading="loading && !rows.length" :error="error" :success="success" :empty="!filtered.length" :empty-title="hasFilters ? '没有匹配的记录' : `暂无${info.name}`" />
    <div v-if="pageRows.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead v-if="canWrite">
              <input type="checkbox" :checked="pageSelected" aria-label="选择本页" @change="selectPage($event.target.checked)">
            </TableHead>
            <TableHead>ID</TableHead>
            <TableHead>{{ ipKind ? 'IP' : `${info.name}名称` }}</TableHead>
            <template v-if="ipKind">
              <TableHead>掩码</TableHead><TableHead>网关</TableHead><TableHead>MAC 地址</TableHead><TableHead v-if="kind !== 'nat-ips'">
                IP 池
              </TableHead><TableHead>所属云主机</TableHead><TableHead>状态</TableHead>
            </template>
            <TableHead v-if="kind === 'lines'">
              所属地区
            </TableHead><TableHead v-if="!ipKind">
              备注
            </TableHead><TableHead v-if="supportsState">
              状态
            </TableHead><TableHead>创建时间</TableHead><TableHead>更新时间</TableHead><TableHead v-if="canWrite" pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="row in pageRows" :key="row.id">
            <TableCell v-if="canWrite">
              <input v-model="selected" type="checkbox" :value="row.id" :aria-label="`选择${row[info.primary]}`">
            </TableCell>
            <TableCell class="identifier">
              {{ row.id }}
            </TableCell>
            <TableCell class="font-semibold">
              {{ row[info.primary] }}
            </TableCell>
            <template v-if="ipKind">
              <TableCell>{{ row.netmask }}</TableCell><TableCell>{{ row.gateway || '—' }}</TableCell><TableCell>{{ row.mac || '—' }}</TableCell><TableCell v-if="kind !== 'nat-ips'">
                {{ row.poolName || poolNames.get(businessId(row.poolId)) || '—' }}
              </TableCell><TableCell>{{ row.instanceName || '—' }}</TableCell><TableCell>
                <Badge :tone="row.instanceId || row.used ? 'accent' : 'neutral'">
                  {{ row.instanceId || row.used ? '已使用' : '未使用' }}
                </Badge>
              </TableCell>
            </template>
            <TableCell v-if="kind === 'lines'">
              {{ row.areaName || areaNames.get(businessId(row.areaId)) || '—' }}
              <Button v-if="permissions.includes('nodes.read')" class="ml-2" size="sm" variant="outline" @click="inspectLine = row">
                节点镜像
              </Button>
            </TableCell>
            <TableCell v-if="!ipKind">
              {{ row.remark || '—' }}
            </TableCell><TableCell v-if="supportsState">
              <Badge :tone="row.disabled ? 'neutral' : 'positive'">
                {{ row.disabled ? '已停用' : '已启用' }}
              </Badge>
            </TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(row.createdAt) }}
            </TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(row.updatedAt) }}
            </TableCell>
            <TableCell v-if="canWrite" pinned-action>
              <div class="resource-actions">
                <Button v-if="supportsState" size="sm" variant="outline" @click="toggle(row)">
                  {{ row.disabled ? '启用' : '停用' }}
                </Button><Button size="sm" variant="outline" @click="edit(row)">
                  <Pencil />编辑
                </Button><Button size="sm" variant="outline" @click="deleteError = ''; deleteTargets = [row]">
                  <Trash2 />删除
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
    <nav v-if="filtered.length" aria-label="资源列表分页" class="flex flex-wrap items-center justify-between gap-3 border-t p-4">
      <span class="text-sm text-muted-foreground" aria-live="polite">
        共 {{ filtered.length }} 项 · 第 {{ page }} / {{ pageCount }} 页<span v-if="selected.length"> · 已选 {{ selected.length }} 项</span>
      </span>
      <div class="flex flex-wrap items-center gap-2">
        <NativeSelect v-model.number="pageSize" aria-label="每页数量">
          <option v-for="size in PAGE_SIZES" :key="size" :value="size">
            {{ size }} 条 / 页
          </option>
        </NativeSelect>
        <Button variant="outline" :disabled="page <= 1" @click="page--">
          上一页
        </Button>
        <Button variant="outline" :disabled="page >= pageCount" @click="page++">
          下一页
        </Button>
      </div>
    </nav>
  </section>
  <LineImageDialog v-if="kind === 'lines' && inspectLine" :api="api" :line="inspectLine" @close="inspectLine = null" />
  <Dialog v-if="canWrite" v-model:open="open" :title="`${editingId ? '编辑' : '新增'}${info.name}`" :busy="saving" wide>
    <form class="dialog-form" @submit.prevent="save">
      <label v-if="!ipKind" class="field">{{ info.name }}名称<Input v-model="form.name" required maxlength="120" /></label>
      <template v-if="kind === 'lines'">
        <label class="field">所属地区<NativeSelect v-model="form.areaId" required><option value="">请选择地区</option><option v-for="area in areas" :key="area.id" :value="area.id">{{ area.name }}</option></NativeSelect></label>
        <div class="form-grid">
          <label class="field">上游 NAT 网段<Input v-model="form.natCidr" placeholder="默认使用 NAT IP 库存（192.168.9.0/24）" /></label>
          <label class="field">NAT 网关<Input v-model="form.natGateway" placeholder="使用库存网关或新网段首个可用地址" /></label>
          <label v-for="field in lineNumbers" :key="field.key" class="field">{{ field.label }}<Input v-model.number="form[field.key]" type="number" min="0" step="1" required /></label>
        </div>
        <fieldset class="grid gap-3 rounded-lg border p-4">
          <legend class="px-1 text-sm font-semibold">
            财务 API · 新开通
          </legend>
          <div class="form-grid">
            <label class="field">调度策略<NativeSelect v-model="form.schedulePolicy" aria-label="调度策略"><option value="resources">资源充足优先</option><option value="count">实例数最少优先</option></NativeSelect></label>
            <label class="field">控制器选择<NativeSelect v-model="form.controllerPolicy" aria-label="控制器选择"><option value="auto">自动 · 双控优先新被控</option><option value="managed">仅新被控</option><option value="legacy">仅轻舟</option></NativeSelect></label>
            <label class="field">镜像策略<NativeSelect v-model="form.imagePolicy" aria-label="镜像策略"><option value="union">并集 · 任一节点可用</option><option value="intersection">交集 · 所有节点可用</option></NativeSelect></label>
          </div>
          <p class="hint">
            {{ form.controllerPolicy === 'auto' ? '已绑定新被控的线路只用新被控。' : '' }}重装以当前节点支持的镜像为准，不改变存量机器归属。
          </p>
        </fieldset>
        <fieldset class="resource-images">
          <legend>轻舟可用镜像（新控制器使用宿主机模板）</legend><div v-if="!images.length" class="hint">
            暂无镜像
          </div><label v-for="image in images" :key="image.id"><input v-model="form.imageIds" type="checkbox" :value="image.id"> {{ image.name }}</label>
        </fieldset>
      </template>
      <template v-if="ipKind">
        <label v-if="!editingId" class="field">添加方式<NativeSelect v-model="form.batch"><option :value="false">单个地址</option><option :value="true">地址范围</option></NativeSelect></label>
        <label class="field">{{ form.batch && !editingId ? '起始 IP 地址' : 'IP 地址' }}<Input v-model="form.ip" required placeholder="例如 192.0.2.1" /></label>
        <label v-if="form.batch && !editingId" class="field">结束 IP 地址<Input v-model="form.endIp" required placeholder="例如 192.0.2.10" /><span class="hint">范围包含起始和结束地址，一次最多添加 4096 个地址。</span></label>
        <label class="field">掩码<Input v-model="form.netmask" required placeholder="例如 255.255.255.0" /></label>
        <label class="field">网关<Input v-model="form.gateway" :required="kind !== 'private-ips'" /></label>
        <label v-if="kind !== 'nat-ips'" class="field">所属 IP 池<NativeSelect v-model="form.poolId" required><option value="">请选择 IP 池</option><option v-for="pool in pools" :key="pool.id" :value="pool.id">{{ pool.name }}</option></NativeSelect></label>
      </template>
      <label v-if="supportsState" class="field">状态<NativeSelect v-model="form.disabled"><option :value="false">启用</option><option :value="true">停用</option></NativeSelect></label>
      <label class="field">备注<Textarea v-model="form.remark" rows="2" /></label>
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button variant="outline" :disabled="saving" @click="open = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          {{ saving ? '正在保存…' : '保存' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <Dialog v-if="canWrite" :open="deleteTargets.length > 0" :title="`删除${info.name}`" :description="`确认删除选中的 ${deleteTargets.length} 项${info.name}？`" :busy="deleting" @update:open="!$event && (deleteTargets = [])">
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
.resource-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.resource-images {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.resource-images legend {
  padding: 0 6px;
  color: var(--foreground);
  font-size: 11px;
  font-weight: 550;
}
.resource-images label {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
}
</style>
