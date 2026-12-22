<script setup>
import { HardDrive, Plus, Trash2 } from 'lucide-vue-next'
import { computed, reactive, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import CatalogTools from '../components/CatalogTools.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { displayTime, productPrice } from '../lib/display.js'
import { useCollection } from '../lib/useCollection.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean, kind: { type: String, required: true }, permissions: { type: Array, default: () => [] } })
const canWrite = computed(() => props.permissions.includes('resources.write'))
const isImage = computed(() => props.kind === 'images')
const title = computed(() => isImage.value ? '系统镜像（仅轻舟）' : '云主机套餐')
const { rows, loading, error, refresh } = useCollection(() => props.api.listResources(props.kind), () => props.active)
const query = ref('')
const filtered = computed(() => rows.value.filter(row => `${row.id || ''} ${row.name || ''} ${row.fileName || ''} ${row.remark || ''}`.toLowerCase().includes(query.value.trim().toLowerCase())))
const open = ref(false)
const saving = ref(false)
const formError = ref('')
const actionError = ref('')
const deleteOpen = ref(false)
const deleteTargets = ref([])
const selected = ref([])
const deleting = ref(false)
const success = ref('')
const form = reactive({})
const imageFields = [
  { key: 'name', label: '系统显示名', required: true },
  { key: 'fileName', label: '系统文件名', required: true },
  { key: 'osType', label: '系统类型', type: 'osType', required: true },
  { key: 'limitCpu', label: '最低 CPU 核数', type: 'number', max: 256 },
  { key: 'limitMemory', label: '最低内存（GB）', type: 'number', max: 2048, step: 0.125 },
  { key: 'sort', label: '排序', type: 'number', min: -2147483648 },
  { key: 'remark', label: '备注' },
]
const productFields = [
  { key: 'name', label: '套餐名称', required: true },
  { key: 'price', label: '月价（元）', type: 'price', default: '0' },
  { key: 'cpu', label: 'CPU 核数', type: 'number', required: true, min: 1, max: 256, default: 1 },
  { key: 'memoryGB', label: '内存（GB）', type: 'number', required: true, min: 0.125, max: 2048, step: 0.125, default: 1 },
  { key: 'dataDiskGB', label: '数据盘（GB）', type: 'number', max: 131072 },
  { key: 'cpuLimit', label: 'CPU 使用率（%）', type: 'number', min: 1, max: 100, default: 100 },
  { key: 'bandwidth', label: '带宽（Mbps）', type: 'number' },
  { key: 'trafficGB', label: '流量（GB）', type: 'number' },
  { key: 'gpuCapacity', label: '显卡内存（MB）', type: 'number', max: 1024 },
  { key: 'gpuResolution', label: '分辨率', type: 'resolution' },
  { key: 'backupNum', label: '备份数量', type: 'number', max: 1000 },
  { key: 'snapshotNum', label: '快照数量', type: 'number', max: 1000 },
  { key: 'ipNum', label: '独立 IP 数量', type: 'number' },
  { key: 'portNum', label: '端口映射数', type: 'number' },
  { key: 'domainNum', label: '域名数量', type: 'number' },
]
const fields = computed(() => isImage.value ? imageFields : productFields)
const selectedRows = computed(() => filtered.value.filter(row => selected.value.includes(row.id)))
const allSelected = computed(() => filtered.value.length > 0 && filtered.value.every(row => selected.value.includes(row.id)))
watch(query, () => {
  selected.value = []
})
watch(rows, () => {
  selected.value = selected.value.filter(id => rows.value.some(row => row.id === id))
})

function selectAll(checked) {
  selected.value = checked ? filtered.value.map(row => row.id) : []
}

function confirmRemove(targets) {
  actionError.value = ''
  deleteTargets.value = targets
  deleteOpen.value = true
}

function edit(row) {
  for (const key of Object.keys(form)) delete form[key]
  for (const field of fields.value) form[field.key] = field.default ?? (['number', 'resolution'].includes(field.type) ? 0 : '')
  Object.assign(form, { id: '', isNat: false }, row || {})
  if (!isImage.value)
    form.price = String(form.price ?? 0)
  formError.value = ''
  open.value = true
}

async function save() {
  saving.value = true
  formError.value = ''
  try {
    const payload = { ...form }
    delete payload.id
    for (const field of fields.value) {
      if (['number', 'resolution'].includes(field.type))
        payload[field.key] = Number(payload[field.key])
    }
    if (form.id)
      await props.api.updateResource(props.kind, form.id, payload)
    else await props.api.createResource(props.kind, payload)
    success.value = '保存成功'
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

async function remove() {
  if (deleting.value)
    return
  deleting.value = true
  actionError.value = ''
  const remaining = []
  const failures = []
  let removed = 0
  try {
    for (const row of deleteTargets.value) {
      try {
        await props.api.deleteResource(props.kind, row.id)
        selected.value = selected.value.filter(id => id !== row.id)
        removed++
      }
      catch (failure) {
        failures.push(`${row.name}：${failure.message}`)
        remaining.push(row)
      }
    }
    success.value = removed ? `已删除 ${removed} 项` : ''
    deleteTargets.value = remaining
    actionError.value = failures.join('；')
    deleteOpen.value = remaining.length > 0
    await refresh()
  }
  finally { deleting.value = false }
}

watch(() => props.kind, () => {
  query.value = ''
  selected.value = []
  if (props.active)
    refresh()
})
</script>

<template>
  <PageHeader :icon="HardDrive" :title="title" :busy="loading" @refresh="refresh" />
  <section class="surface">
    <CatalogTools :busy="loading" @search="refresh" @reset="query = ''; selected = []">
      <Input v-model="query" :placeholder="`${title}名称`" :aria-label="`搜索${title}`" />
      <template v-if="canWrite" #actions>
        <Button @click="edit()">
          <Plus />新增
        </Button>
        <Button variant="outline" :disabled="!selectedRows.length || deleting" @click="confirmRemove(selectedRows)">
          <Trash2 />批量删除
        </Button>
      </template>
    </CatalogTools>
    <Feedback :loading="loading && !rows.length" :error="error || actionError" :success="success" :empty="!filtered.length" :empty-title="`暂无${title}`" />
    <div v-if="filtered.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead v-if="canWrite">
              <input type="checkbox" :checked="allSelected" aria-label="选择全部" @change="selectAll($event.target.checked)">
            </TableHead>
            <TableHead>ID</TableHead><TableHead>{{ isImage ? '系统名称' : '产品名称' }}</TableHead><TableHead>{{ isImage ? '文件名' : '配置' }}</TableHead>
            <template v-if="isImage">
              <TableHead>系统类型</TableHead><TableHead>排序</TableHead><TableHead>备注</TableHead>
            </template>
            <TableHead v-else>
              月价
            </TableHead>
            <TableHead>创建时间</TableHead><TableHead v-if="isImage">
              更新时间
            </TableHead>
            <TableHead v-if="canWrite" pinned-action>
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
            <TableCell>
              {{ row.name }}
              <span v-if="!isImage && row.provisioningDefault" class="ml-2 rounded-md bg-muted px-2 py-1 text-xs text-muted-foreground">默认开通</span>
            </TableCell>
            <TableCell>{{ isImage ? row.fileName : `${row.cpu} 核 / ${row.memoryGB} GB / ${row.dataDiskGB ?? 0} GB / ${row.bandwidth || 0} Mbps` }}</TableCell>
            <template v-if="isImage">
              <TableCell>{{ row.osType }}</TableCell><TableCell>{{ row.sort ?? '—' }}</TableCell><TableCell>{{ row.remark || '—' }}</TableCell>
            </template>
            <TableCell v-else class="whitespace-nowrap tabular-nums">
              {{ productPrice(row.price) }}
              <span v-if="Number(row.price ?? 0) === 0" class="ml-2 text-xs text-muted-foreground">仅本地</span>
            </TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(row.createdAt) }}
            </TableCell>
            <TableCell v-if="isImage" class="whitespace-nowrap">
              {{ displayTime(row.updatedAt) }}
            </TableCell>
            <TableCell v-if="canWrite" pinned-action>
              <div class="flex gap-2">
                <Button variant="outline" size="sm" @click="edit(row)">
                  编辑
                </Button><Button variant="destructive" size="sm" @click="confirmRemove([row])">
                  删除
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </section>
  <Dialog v-if="canWrite" v-model:open="open" :title="`${form.id ? '编辑' : '新增'}${title}`" :busy="saving" wide>
    <form class="dialog-form" @submit.prevent="save">
      <div class="form-grid">
        <label v-for="field in fields" :key="field.key" class="field">{{ field.label }}
          <NativeSelect v-if="field.type === 'osType'" v-model="form[field.key]" required>
            <option disabled value="">请选择系统类型</option>
            <option value="windows">Windows</option>
            <option value="centos">CentOS</option>
            <option value="ubuntu">Ubuntu</option>
            <option value="debian">Debian</option>
          </NativeSelect>
          <NativeSelect v-else-if="field.type === 'resolution'" v-model.number="form[field.key]">
            <option value="0">关闭 GPU</option>
            <option value="1">1024 × 768</option>
            <option value="2">1280 × 1024</option>
            <option value="3">1600 × 1200</option>
            <option value="4">1920 × 1200</option>
          </NativeSelect>
          <template v-else-if="field.type === 'price'">
            <Input v-model="form.price" inputmode="decimal" required pattern="[0-9]{1,14}([.][0-9]{1,2})?" title="请输入非负金额，整数最多 14 位，小数最多 2 位" />
            <span class="text-xs text-muted-foreground">最多两位小数。填 0 仅供本地开通，正价套餐才会同步给财务系统。</span>
          </template>
          <Input v-else v-model="form[field.key]" :type="field.type || 'text'" :required="field.required" :min="field.type === 'number' ? (field.min ?? 0) : undefined" :max="field.max" :step="field.type === 'number' ? (field.step ?? 1) : undefined" />
        </label>
      </div>
      <label v-if="!isImage" class="flex items-center gap-2"><input v-model="form.isNat" type="checkbox">共享 IP</label>
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button variant="outline" :disabled="saving" @click="open = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          {{ saving ? '保存中…' : '保存' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <ConfirmDialog v-if="canWrite" v-model:open="deleteOpen" :title="`删除${title}`" :description="`确认删除选中的 ${deleteTargets.length} 项配置？`" :busy="deleting" :error="actionError" @confirm="remove" />
</template>
