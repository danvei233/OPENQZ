<script setup>
import { CirclePause, Disc3, ListStart, Pencil, Play, Plus, RefreshCw, RotateCw, Square, Trash2 } from 'lucide-vue-next'
import { computed, onActivated, onDeactivated, onMounted, onScopeDispose, ref } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import Feedback from './Feedback.vue'
import ManagedProvision from './ManagedProvision.vue'
import Badge from './ui/Badge.vue'
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'
import Input from './ui/Input.vue'

const props = defineProps({ api: { type: Object, required: true }, host: { type: Object, required: true }, canWrite: Boolean })
const instances = ref([])
const records = ref([])
const provisioning = ref(false)
const deleting = ref(null)
const media = ref([])
const tasks = ref([])
const tab = ref('instances')
const error = ref('')
const loading = ref(false)
const olderLoading = ref(false)
const hasOlderTasks = ref(false)
const submitting = ref(false)
const editor = ref('')
const selected = ref(null)
const form = ref({})
const editError = ref('')
const editLoading = ref(false)
const detailReady = ref(false)
const before = computed(() => tasks.value.at(-1)?.id || 0)
const iso = computed(() => media.value.filter(item => item.id > 0 && item.kind === 'iso'))
const stateNames = { Running: '运行中', Off: '已关闭', Paused: '已暂停', Saved: '已保存', Starting: '启动中', Stopping: '停止中' }
const taskNames = { queued: '排队中', running: '执行中', succeeded: '已完成', failed: '失败' }
const powerNames = { start: '开机', shutdown: '关机', reboot: '重启', force_off: '强制关闭', force_reset: '强制重启', pause: '暂停', resume: '恢复' }
const actionNames = {
  'instance.create': '创建虚拟机',
  'instance.delete': '删除虚拟机',
  'power': '电源操作',
  'update': '修改规格',
  'dvd': '挂载或弹出 ISO',
  'boot': '修改启动顺序',
  'disk.edit': '修改磁盘',
  'disk.reinstall': '重装系统盘',
  'network.enabled': '修改网卡',
  'network.apply': '配置网络',
  'guest.password': '修改系统密码',
  'guest.grow-root': '扩展系统分区',
  'guest.failover.set': '设置网络灾备',
  'nat.create': '添加端口映射',
  'nat.delete': '删除端口映射',
  'firewall.create': '添加防火墙规则',
  'firewall.delete': '删除防火墙规则',
  'snapshot.create': '创建快照',
  'snapshot.restore': '恢复快照',
  'snapshot.delete': '删除快照',
  'backup.verify': '校验备份',
  'web.create': '添加网站转发',
  'web.delete': '删除网站转发',
  'nat.rescue': '启用灾备转发',
  'nat.normal': '恢复常规转发',
  'nat.update': '修改端口映射',
  'sync-time': '时间同步',
  'backup.create': '创建备份',
  'backup.restore': '恢复备份',
  'backup.delete': '删除备份',
}
const bootNames = { IDE: '硬盘', CD: '光驱', LegacyNetworkAdapter: '网络', Floppy: '软盘', Drive: '磁盘或光驱', Network: '网络', File: '固件文件' }
let timer
let disposed = false
let refreshing = false
let editorVersion = 0
const pendingSubmissions = new Map()

function gib(bytes) {
  return `${Number((Number(bytes || 0) / 1024 ** 3).toFixed(2))} GiB`
}

async function openRemote(vm, kind) {
  const popup = window.open('', '_blank')
  if (!popup) {
    error.value = '请允许浏览器打开远程连接窗口'
    return
  }
  popup.opener = null
  try {
    const { protocol, ticket } = await props.api.hostRemote(props.host.id, vm.id, kind)
    const page = { vmconnect: 'rdp', vnc: 'vnc', rdp: 'rdp', ssh: 'ssh' }[protocol]
    if (!page || !/^[\w-]{43}$/.test(ticket)) throw new Error('连接授权无效')
    popup.location.replace(`/remote/${page}/index.html#${ticket}`)
  }
  catch (e) {
    popup.close()
    error.value = e.message
  }
}

async function query(action, instanceId) {
  const outcome = await props.api.hostQuery(props.host.id, { action, ...(instanceId ? { instanceId } : {}) })
  if (outcome.state !== 'succeeded')
    throw new Error(outcome.error || `宿主机查询${taskNames[outcome.state] || '未完成'}`)
  return outcome.result
}

async function refresh() {
  if (refreshing || disposed)
    return
  refreshing = true
  loading.value = true
  try {
    const results = await Promise.allSettled([query('list'), query('media.list'), props.api.hostTasks(props.host.id), query('instance.records')])
    if (disposed)
      return
    if (results[0].status === 'fulfilled')
      instances.value = results[0].value || []
    if (results[1].status === 'fulfilled')
      media.value = results[1].value?.items || []
    if (results[3].status === 'fulfilled')
      records.value = Array.isArray(results[3].value) ? results[3].value : []
    if (results[2].status === 'fulfilled') {
      const rows = results[2].value || []
      const newest = new Set(rows.map(row => row.id))
      const pending = tasks.value.filter(row => ['queued', 'running'].includes(row.state) && !newest.has(row.id))
      const updates = await Promise.allSettled(pending.map(row => props.api.hostTask(props.host.id, row.id)))
      if (disposed)
        return
      mergeTasks([...rows, ...updates.filter(result => result.status === 'fulfilled').map(result => result.value)])
      if (!before.value || tasks.value.length <= 50)
        hasOlderTasks.value = rows.length === 50
      results.push(...updates)
    }
    error.value = results.filter(result => result.status === 'rejected').map(result => result.reason.message).join('\n')
  }
  finally {
    refreshing = false
    loading.value = false
  }
}

function mergeTasks(rows) {
  const byId = new Map(tasks.value.map(row => [row.id, row]))
  for (const row of rows)
    byId.set(row.id, row)
  tasks.value = [...byId.values()].sort((a, b) => b.id - a.id)
}

async function olderTasks() {
  if (olderLoading.value)
    return
  olderLoading.value = true
  try {
    const rows = await props.api.hostTasks(props.host.id, before.value)
    if (!disposed) {
      mergeTasks(rows)
      hasOlderTasks.value = rows.length === 50
    }
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    olderLoading.value = false
  }
}

function requestKey() {
  const bytes = crypto.getRandomValues(new Uint8Array(32))
  return btoa(String.fromCharCode(...bytes)).replaceAll('+', '-').replaceAll('/', '_').replaceAll('=', '')
}

async function submit(operation) {
  const serialized = JSON.stringify(operation)
  if (!pendingSubmissions.has(serialized))
    pendingSubmissions.set(serialized, { key: requestKey(), operation })
  const task = await props.api.submitHostTask(props.host.id, pendingSubmissions.get(serialized))
  pendingSubmissions.delete(serialized)
  if (!disposed) {
    mergeTasks([task])
    tab.value = 'tasks'
  }
}

async function power(vm, action) {
  submitting.value = true
  error.value = ''
  try {
    await submit({ action: 'power', instanceId: vm.id, params: { action } })
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    submitting.value = false
  }
}

async function openEditor(vm, mode) {
  const version = ++editorVersion
  selected.value = vm
  editor.value = mode
  editError.value = ''
  detailReady.value = false
  editLoading.value = true
  try {
    const detail = await query('get', vm.id)
    if (disposed || version !== editorVersion)
      return
    selected.value = detail
    form.value = { name: detail.name, cpu: detail.cpu, memory: detail.memory / 1024 ** 3, mediaId: '', volumeId: '', size: '', maximumIOPS: 0, attachmentId: '', enabled: true, egress: 0, bootDevice: '' }
    detailReady.value = true
  }
  catch (e) {
    if (version === editorVersion)
      editError.value = e.message
  }
  finally {
    if (version === editorVersion)
      editLoading.value = false
  }
}

function closeEditor() {
  editorVersion++
  editor.value = ''
}

function selectDisk() {
  const disk = selected.value.disks.find(row => row.id === Number(form.value.volumeId))
  form.value.size = disk ? disk.size / 1024 ** 3 : ''
  form.value.maximumIOPS = disk?.maximumIops || 0
}

function selectNIC() {
  const nic = selected.value.nics.find(row => row.id === Number(form.value.attachmentId))
  form.value.enabled = !!nic?.switch
  form.value.egress = (nic?.egress || 0) / 1_000_000
}

async function save() {
  editError.value = ''
  submitting.value = true
  try {
    let action = editor.value
    let params
    const value = form.value
    if (action === 'update') {
      params = {}
      if (value.name !== selected.value.name)
        params.name = value.name
      if (Number(value.cpu) !== selected.value.cpu)
        params.cpu = Number(value.cpu)
      if (Number(value.memory) * 1024 ** 3 !== selected.value.memory)
        params.memoryBytes = Math.round(Number(value.memory) * 1024 ** 3)
      if (!Object.keys(params).length) {
        closeEditor()
        return
      }
    }
    else if (action === 'dvd') {
      params = { mediaId: value.mediaId ? String(value.mediaId) : null }
    }
    else if (action === 'boot') {
      if (!value.bootDevice) {
        closeEditor()
        return
      }
      params = { devices: [value.bootDevice] }
    }
    else if (action === 'disk.edit') {
      params = { volumeId: Number(value.volumeId), maximumIOPS: Number(value.maximumIOPS) }
      const disk = selected.value.disks.find(row => row.id === params.volumeId)
      if (!disk)
        throw new Error('请选择已登记磁盘')
      const size = Math.round(Number(value.size) * 1024 ** 3)
      if (size !== disk.size)
        params.sizeBytes = size
    }
    else {
      action = 'network.enabled'
      params = { attachmentId: Number(value.attachmentId), enabled: value.enabled, egressBitsSec: Math.round(Number(value.egress) * 1_000_000) }
    }
    await submit({ action, instanceId: selected.value.id, params })
    closeEditor()
  }
  catch (e) {
    editError.value = e.message
  }
  finally {
    submitting.value = false
  }
}

function start() {
  if (timer)
    return
  disposed = false
  refresh()
  timer = setInterval(refresh, 5000)
}
onMounted(start)
onActivated(start)
function stop() {
  disposed = true
  editorVersion++
  clearInterval(timer)
  timer = undefined
}
onDeactivated(stop)
onScopeDispose(stop)
</script>

<template>
  <div class="min-h-0 flex-1 overflow-auto">
    <div class="flex justify-end gap-2 pb-3">
      <Button v-if="canWrite" size="sm" @click="provisioning = true">
        <Plus />创建虚拟机
      </Button>
      <Button variant="outline" size="sm" :disabled="loading" @click="refresh">
        <RefreshCw :class="{ 'animate-spin': loading }" />刷新
      </Button>
    </div>
    <Feedback :error="error" />
    <Tabs v-model="tab">
      <TabsList>
        <TabsTrigger value="instances">
          虚拟机
        </TabsTrigger>
        <TabsTrigger value="media">
          镜像与 ISO
        </TabsTrigger>
        <TabsTrigger value="tasks">
          任务
        </TabsTrigger>
        <TabsTrigger value="records">
          资源记录
        </TabsTrigger>
      </TabsList>
      <TabsContent value="instances">
        <div class="table-wrap">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>虚拟机</TableHead><TableHead>状态</TableHead><TableHead>CPU</TableHead><TableHead>内存</TableHead><TableHead pinned-action>
                  操作
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="vm in instances" :key="vm.id">
                <TableCell>{{ vm.name }}</TableCell><TableCell>
                  <Badge :tone="vm.state === 'Running' ? 'positive' : 'neutral'">
                    {{ stateNames[vm.state] || vm.state }}
                  </Badge>
                </TableCell>
                <TableCell>{{ vm.cpu }} 核 · {{ vm.cpuUsage }}%</TableCell><TableCell>{{ gib(vm.memory) }}</TableCell>
                <TableCell pinned-action>
                  <div v-if="canWrite" class="flex items-center gap-2">
                    <Button size="sm" variant="outline" :disabled="vm.state !== 'Running'" @click="openRemote(vm, 'console')">
                      控制台
                    </Button>
                    <Button size="sm" variant="outline" :disabled="vm.state !== 'Running'" @click="openRemote(vm, 'desktop')">
                      网页连接
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="power(vm, vm.state === 'Paused' ? 'resume' : 'start')">
                      <Play />{{ vm.state === 'Paused' ? '恢复' : '开机' }}
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="power(vm, 'shutdown')">
                      <Square />关机
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="power(vm, 'reboot')">
                      <RotateCw />重启
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="power(vm, 'pause')">
                      <CirclePause />暂停
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="openEditor(vm, 'update')">
                      <Pencil />编辑
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="openEditor(vm, 'dvd')">
                      <Disc3 />ISO
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="openEditor(vm, 'boot')">
                      <ListStart />启动顺序
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="openEditor(vm, 'disk.edit')">
                      磁盘
                    </Button>
                    <Button size="sm" variant="outline" :disabled="submitting" @click="openEditor(vm, 'network.enabled')">
                      网卡
                    </Button>
                    <Button v-if="records.some(record => record.id === vm.id)" size="sm" variant="destructive" :disabled="submitting" @click="deleting = records.find(record => record.id === vm.id)">
                      <Trash2 />删除
                    </Button>
                  </div>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <Feedback :empty="!loading && !instances.length" empty-title="暂无已登记虚拟机" />
      </TabsContent>
      <TabsContent value="media">
        <div class="table-wrap">
          <Table>
            <TableHeader><TableRow><TableHead>文件</TableHead><TableHead>类型</TableHead><TableHead>大小</TableHead><TableHead>更新时间</TableHead></TableRow></TableHeader>
            <TableBody>
              <TableRow v-for="item in media" :key="item.ref">
                <TableCell>{{ item.name }}</TableCell><TableCell>{{ item.kind }}</TableCell><TableCell>{{ gib(item.size) }}</TableCell><TableCell>{{ new Date(item.modifiedAt).toLocaleString() }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <Feedback :empty="!loading && !media.length" empty-title="暂无媒体文件" />
      </TabsContent>
      <TabsContent value="tasks">
        <div class="table-wrap">
          <Table>
            <TableHeader><TableRow><TableHead>虚拟机</TableHead><TableHead>操作</TableHead><TableHead>状态</TableHead><TableHead>处理提示</TableHead><TableHead>提交时间</TableHead></TableRow></TableHeader>
            <TableBody>
              <TableRow v-for="task in tasks" :key="task.id">
                <TableCell>{{ instances.find(vm => vm.id === task.instanceId)?.name || task.instanceId }}</TableCell>
                <TableCell>{{ (task.action === 'power' && powerNames[task.result?.action]) || actionNames[task.action] || '宿主机操作' }}</TableCell>
                <TableCell>
                  <Badge :tone="task.state === 'failed' ? 'negative' : task.state === 'succeeded' ? 'positive' : 'pending'">
                    {{ taskNames[task.state] || task.state }}
                  </Badge>
                </TableCell>
                <TableCell class="max-w-lg whitespace-pre-wrap break-words">
                  {{ task.error || '—' }}
                </TableCell><TableCell>{{ new Date(task.createdAt).toLocaleString() }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <Button v-if="hasOlderTasks" variant="outline" size="sm" :disabled="olderLoading" @click="olderTasks">
          加载更早任务
        </Button>
      </TabsContent>
      <TabsContent value="records">
        <div class="table-wrap">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>虚拟机</TableHead><TableHead>资源状态</TableHead><TableHead>存储位置</TableHead><TableHead>预留容量</TableHead><TableHead>处理提示</TableHead><TableHead pinned-action>
                  操作
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow v-for="record in records" :key="record.id">
                <TableCell>{{ record.name }}</TableCell><TableCell>{{ ({ provisioning: '创建中', ready: '已就绪', failed: '创建失败', deleting: '清理中', retained: '已保留磁盘', deleted: '已释放' })[record.state] || record.state }}</TableCell>
                <TableCell class="max-w-md break-all">
                  {{ record.directory }}
                </TableCell><TableCell>{{ record.state === 'deleted' ? '—' : gib(record.bytes) }}</TableCell><TableCell class="max-w-md whitespace-pre-wrap break-words">
                  {{ record.error || '—' }}
                </TableCell>
                <TableCell pinned-action>
                  <Button v-if="canWrite && record.state !== 'deleted'" variant="destructive" size="sm" @click="deleting = record">
                    <Trash2 />{{ record.state === 'retained' || record.state === 'deleting' ? '清理资源' : '删除' }}
                  </Button>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
      </TabsContent>
    </Tabs>
  </div>
  <ManagedProvision v-if="provisioning || deleting" :key="deleting?.id || 'create'" :api="api" :host="host" :media="media" :record="deleting" :submit="submit" @close="provisioning = false; deleting = null" />
  <Dialog :open="!!editor" :title="editor === 'update' ? '编辑虚拟机' : editor === 'dvd' ? '挂载 ISO' : editor === 'boot' ? '启动顺序' : editor === 'disk.edit' ? '编辑磁盘' : '编辑网卡'" :busy="submitting" @update:open="!$event && closeEditor()">
    <form class="dialog-form" @submit.prevent="save">
      <Feedback :error="editError" :loading="editLoading" />
      <template v-if="!editLoading && selected && detailReady">
        <template v-if="editor === 'update'">
          <label class="field">虚拟机名<Input v-model="form.name" required maxlength="128" /></label>
          <label class="field">CPU 核数<Input v-model="form.cpu" type="number" min="1" max="2048" required :disabled="selected.state !== 'Off'" /></label>
          <label class="field">内存（GiB）<Input v-model="form.memory" type="number" min="0.03125" step="0.03125" required :disabled="selected.state !== 'Off'" /></label>
        </template>
        <label v-if="editor === 'dvd'" class="field">ISO<NativeSelect v-model="form.mediaId"><option value="">弹出当前 ISO</option><option v-for="item in iso" :key="item.id" :value="String(item.id)">{{ item.name }}</option></NativeSelect></label>
        <template v-if="editor === 'boot'">
          <div class="field">
            当前顺序
            <ol class="list-inside list-decimal space-y-1 text-sm text-muted-foreground">
              <li v-for="(device, index) in selected.boot" :key="index">
                {{ bootNames[device] || device }}
              </li>
            </ol>
          </div>
          <label class="field">{{ selected.state === 'Off' ? '优先启动设备' : '优先启动设备（关机后可修改）' }}<NativeSelect v-model="form.bootDevice" :disabled="selected.state !== 'Off'"><option value="">保持当前顺序</option><option value="disk">硬盘</option><option value="dvd">光驱</option><option value="network">网络</option><option v-if="selected.generation === 1" value="floppy">软盘</option></NativeSelect></label>
        </template>
        <template v-if="editor === 'disk.edit'">
          <label class="field">磁盘<NativeSelect v-model="form.volumeId" required @change="selectDisk"><option value="" disabled>选择磁盘</option><option v-for="disk in selected.disks.filter(row => row.id)" :key="disk.id" :value="String(disk.id)">{{ disk.role || disk.controller }} · {{ disk.path }}</option></NativeSelect></label>
          <label class="field">容量（GiB）<Input v-model="form.size" type="number" min="0.001" step="any" required :disabled="!form.volumeId || selected.state !== 'Off'" /></label>
          <label class="field">最大 IOPS<Input v-model="form.maximumIOPS" type="number" min="0" step="1" required :disabled="!form.volumeId" /></label>
        </template>
        <template v-if="editor === 'network.enabled'">
          <label class="field">网卡<NativeSelect v-model="form.attachmentId" required @change="selectNIC"><option value="" disabled>选择网卡</option><option v-for="nic in selected.nics.filter(row => row.id)" :key="nic.id" :value="String(nic.id)">{{ nic.mac }} · {{ nic.switch || '已断开' }}</option></NativeSelect></label>
          <label class="flex items-center gap-2"><input v-model="form.enabled" type="checkbox">连接交换机</label>
          <label class="field">出站带宽（Mbps）<Input v-model="form.egress" type="number" min="0" step="1" required /></label>
        </template>
      </template>
      <div class="dialog-actions">
        <Button variant="outline" :disabled="submitting" @click="closeEditor">
          取消
        </Button>
        <Button type="submit" :disabled="submitting || editLoading || !detailReady || !canWrite || (editor === 'disk.edit' && !form.volumeId) || (editor === 'network.enabled' && !form.attachmentId)">
          提交
        </Button>
      </div>
    </form>
  </Dialog>
</template>
