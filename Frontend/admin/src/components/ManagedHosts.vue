<script setup>
import { Link2, MapPin, Monitor, Pencil, Server, Unlink } from 'lucide-vue-next'
import { computed, onScopeDispose, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import Feedback from './Feedback.vue'
import HostAvailability from './HostAvailability.vue'
import Badge from './ui/Badge.vue'
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'
import Input from './ui/Input.vue'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean, canWrite: Boolean, canCatalog: Boolean })
const emit = defineEmits(['openConsole', 'instances', 'hostRenamed'])
const rows = ref([])
const areas = ref([])
const lines = ref([])
const available = ref(false)
const listError = ref('')
const pairNotice = ref('')
const pairOpen = ref(false)
const code = ref('')
const working = ref(false)
const error = ref('')
const resources = ref([])
const nodeId = ref('')
const target = ref(null)
const dialog = ref('')
const dialogTitles = { rename: '修改节点名称', availability: '在线统计', placement: '地区与线路', unbind: '解绑宿主机' }
const displayName = ref('')
const area = ref('')
const line = ref('')
const eligible = computed(() => resources.value.filter(n => String(n.options?.line_id) === line.value && (pairOpen.value || n.type === target.value?.platform) && !rows.value.some(h => String(h.nodeId) === String(n.id) && h.id !== target.value?.id)))
const currentLines = computed(() => lines.value.filter(row => !row.disabled && String(row.areaId) === area.value))
let timer
let pairingId
let dialogVersion = 0

function close() {
  dialogVersion++
  dialog.value = ''
  working.value = false
}

async function refresh() {
  try {
    rows.value = await props.api.managedHosts()
    available.value = true
    listError.value = ''
  }
  catch (e) {
    if (e.status !== 404) {
      listError.value = e.message
    }
    else {
      available.value = false
    }
    return
  }
  const pending = pairingId
  if (pending) {
    try {
      const result = await props.api.hostPairing(pending)
      if (result.online && pairingId === pending) {
        pairingId = null
        pairNotice.value = ''
      }
    }
    catch (e) {
      if (e.status === 404 && pairingId === pending) {
        pairingId = null
        pairNotice.value = ''
        listError.value = e.message
      }
    }
  }
}
watch(() => props.active, (active) => {
  clearInterval(timer)
  if (active) {
    refresh()
    timer = setInterval(refresh, 8000)
  }
}, { immediate: true })
onScopeDispose(() => clearInterval(timer))

async function startPairing() {
  code.value = ''
  target.value = null
  area.value = line.value = nodeId.value = error.value = ''
  pairOpen.value = true
  if (!props.canCatalog)
    return
  working.value = true
  try {
    const data = await Promise.all([props.api.listResources('areas'), props.api.listResources('lines'), props.api.nodes()])
    areas.value = data[0]
    lines.value = data[1]
    resources.value = data[2]
  }
  catch (e) { error.value = e.message }
  finally { working.value = false }
}

async function pair() {
  if (working.value || (props.canCatalog && (!area.value || !line.value)))
    return
  working.value = true
  error.value = ''
  try {
    const claim = await props.api.pairHost(code.value, { areaId: Number(area.value), lineId: Number(line.value), nodeId: Number(nodeId.value) })
    pairingId = null
    pairNotice.value = ''
    const deadline = Date.now() + 24_000
    while (Date.now() < deadline) {
      const { online } = await props.api.hostPairing(claim.pairingId)
      if (online) {
        pairOpen.value = false
        await refresh()
        return
      }
      await new Promise(resolve => setTimeout(resolve, 1200))
    }
    pairingId = claim.pairingId
    pairNotice.value = '已认领配对码，等待宿主机上线'
    pairOpen.value = false
    await refresh()
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    working.value = false
  }
}

async function open(row, mode) {
  const version = ++dialogVersion
  target.value = row
  dialog.value = mode
  error.value = ''
  if (mode === 'rename') {
    displayName.value = row.name
    return
  }
  if (mode === 'unbind' || mode === 'availability')
    return
  working.value = true
  try {
    area.value = row.areaId ? String(row.areaId) : ''
    line.value = row.lineId ? String(row.lineId) : ''
    nodeId.value = row.nodeId ? String(row.nodeId) : ''
    const result = await Promise.all([props.api.listResources('areas'), props.api.listResources('lines'), props.api.nodes()])
    if (version !== dialogVersion)
      return
    areas.value = result[0]
    lines.value = result[1]
    resources.value = result[2]
  }
  catch (e) {
    if (version === dialogVersion)
      error.value = e.message
  }
  finally {
    if (version === dialogVersion)
      working.value = false
  }
}

async function save() {
  if (working.value)
    return
  working.value = true
  error.value = ''
  try {
    if (dialog.value === 'unbind') {
      await props.api.unbindHost(target.value.id)
    }
    else if (dialog.value === 'rename') {
      const host = target.value
      const name = displayName.value.trim()
      await props.api.setHostName(host.id, name === host.reportedName ? '' : name)
      emit('hostRenamed', host.id, name || host.reportedName)
    }
    else {
      await props.api.setHostPlacement(target.value.id, { areaId: Number(area.value), lineId: Number(line.value), nodeId: Number(nodeId.value) })
    }
    dialog.value = ''
    await refresh()
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    working.value = false
  }
}
</script>

<template>
  <section v-if="available || listError" class="surface">
    <div class="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
      <h2 class="text-sm font-semibold">
        宿主机
      </h2>
      <div class="flex gap-2">
        <Button v-if="available && canWrite" @click="startPairing">
          <Link2 />添加宿主机
        </Button>
      </div>
    </div>
    <Feedback :error="listError" :success="pairNotice" :empty="available && !rows.length" empty-title="暂无已配对宿主机" />
    <div v-if="rows.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>宿主机</TableHead><TableHead>虚拟化</TableHead><TableHead>连接</TableHead><TableHead pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="row in rows" :key="row.id">
            <TableCell>
              <div class="flex items-center gap-1">
                <span class="max-w-60 truncate" :title="row.name">{{ row.name }}</span>
                <Button v-if="canWrite" variant="ghost" size="icon" class="size-7 shrink-0" title="修改节点名称" :aria-label="`修改节点名称：${row.name}`" @click="open(row, 'rename')">
                  <Pencil class="size-3.5" />
                </Button>
              </div>
              <div v-if="row.reportedName && row.reportedName !== row.name" class="max-w-60 truncate text-xs text-muted-foreground" :title="row.reportedName">
                {{ row.reportedName }}
              </div>
            </TableCell>
            <TableCell>{{ row.platform === 'hyperv' ? 'Hyper-V' : 'KVM / PVE' }}</TableCell>
            <TableCell>
              <button class="inline-flex items-center gap-2 hover:underline" @click="open(row, 'availability')">
                <Badge :tone="row.online ? 'positive' : 'neutral'">
                  {{ row.online ? '在线' : '离线' }}
                </Badge><span class="text-xs text-muted-foreground">在线统计 ›</span>
              </button>
            </TableCell>
            <TableCell pinned-action>
              <div class="flex gap-2">
                <Button v-if="canWrite" size="sm" variant="outline" :disabled="!row.online" @click="emit('openConsole', row.id, row.name)">
                  <Monitor />控制台
                </Button>
                <Button size="sm" variant="outline" @click="emit('instances', row.id)">
                  <Server />云主机
                </Button>
                <Button v-if="canWrite && canCatalog" size="sm" variant="outline" @click="open(row, 'placement')">
                  <MapPin />地区与线路
                </Button>
                <Button v-if="canWrite" size="sm" variant="outline" @click="open(row, 'unbind')">
                  <Unlink />解绑
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
  </section>
  <Dialog v-model:open="pairOpen" title="添加宿主机" :busy="working">
    <form class="dialog-form" @submit.prevent="pair">
      <template v-if="canCatalog">
        <div class="form-grid">
          <label class="field">地区<NativeSelect v-model="area" aria-label="配对地区" required :disabled="working" @change="line = ''; nodeId = ''">
            <option value="">请选择地区</option><option v-for="row in areas.filter(r => !r.disabled)" :key="row.id" :value="String(row.id)">{{ row.name }}</option>
          </NativeSelect></label>
          <label class="field">线路<NativeSelect v-model="line" aria-label="配对线路" required :disabled="!area || working" @change="nodeId = ''">
            <option value="">请选择线路</option><option v-for="row in currentLines" :key="row.id" :value="String(row.id)">{{ row.name }}</option>
          </NativeSelect></label>
        </div>
        <label class="field">资源节点<NativeSelect v-model="nodeId" :disabled="!line || working">
          <option value="">稍后绑定 · 不参与调度</option>
          <option v-for="row in eligible" :key="row.id" :value="String(row.id)">{{ row.name }} · {{ row.type === 'hyperv' ? 'Hyper-V' : 'PVE' }}</option>
        </NativeSelect></label>
        <p v-if="!working && (!areas.length || (area && !currentLines.length))" class="hint">
          请先在资源目录添加并启用地区和线路。
        </p>
      </template>
      <label class="field">配对码<Input v-model="code" inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" maxlength="6" required /></label>
      <Feedback :error="error" />
      <div class="dialog-actions">
        <Button type="button" variant="outline" :disabled="working" @click="pairOpen = false">
          取消
        </Button>
        <Button type="submit" :disabled="working || (canCatalog && (!area || !line)) || !/^[0-9]{6}$/.test(code)">
          {{ working ? '正在配对…' : '配对' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <Dialog :open="!!dialog" :title="dialogTitles[dialog]" :busy="working" @update:open="!$event && close()">
    <div class="dialog-form">
      <Feedback :error="error" />
      <template v-if="dialog === 'rename'">
        <label class="field">节点显示名
          <Input v-model="displayName" maxlength="64" :placeholder="target.reportedName" :disabled="working" @keydown.enter.prevent="!$event.isComposing && save()" />
        </label>
        <div class="flex flex-wrap items-center justify-between gap-2 text-sm">
          <span class="break-all text-muted-foreground">原名：{{ target.reportedName }}</span>
          <Button variant="outline" size="sm" :disabled="working" @click="displayName = target.reportedName">
            恢复原名
          </Button>
        </div>
      </template>
      <HostAvailability v-if="dialog === 'availability'" :api="api" :host="rows.find(h => h.id === target.id) || target" />
      <template v-if="dialog === 'placement'">
        <label class="field">地区<NativeSelect :model-value="area" @change="area = $event.target.value; line = ''; nodeId = ''">
          <option value="">未指定</option>
          <option v-for="row in areas.filter(row => !row.disabled)" :key="row.id" :value="String(row.id)">{{ row.name }}</option>
        </NativeSelect></label>
        <label class="field">线路<NativeSelect v-model="line" :disabled="!area" @change="nodeId = ''">
          <option value="">未指定</option>
          <option v-for="row in currentLines" :key="row.id" :value="String(row.id)">{{ row.name }}</option>
        </NativeSelect></label>
        <label class="field">资源节点 · IP 池与转发出口<NativeSelect v-model="nodeId" :disabled="!line">
          <option value="">未绑定 · 暂停新开通</option>
          <option v-for="row in eligible" :key="row.id" :value="String(row.id)">{{ row.name }}</option>
        </NativeSelect></label>
      </template>
      <p v-if="dialog === 'unbind'">
        确定解除 {{ target?.name }} 的主控绑定？
      </p>
      <div class="dialog-actions">
        <Button variant="outline" :disabled="working" @click="close">
          {{ dialog === 'availability' ? '关闭' : '取消' }}
        </Button>
        <Button v-if="dialog !== 'availability'" :disabled="working" :variant="dialog === 'unbind' ? 'destructive' : 'default'" @click="save">
          {{ dialog === 'unbind' ? '解绑' : '保存' }}
        </Button>
      </div>
    </div>
  </Dialog>
</template>
