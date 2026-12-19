<script setup>
import {
  ArrowDownToLine,
  ArrowLeft,
  CalendarClock,
  CirclePlay,
  Cpu,
  HardDrive,
  LockKeyhole,
  LockKeyholeOpen,
  MemoryStick,
  Pencil,
  Power,
  RotateCcw,
  Settings2,
  ShieldCheck,
  Trash2,
} from 'lucide-vue-next'
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'

import Feedback from '../components/Feedback.vue'
import StateBadge from '../components/StateBadge.vue'
import TaskTable from '../components/TaskTable.vue'
import Badge from '../components/ui/Badge.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { businessId } from '../lib/businessId.mjs'
import { nodeTypeLabels } from '../lib/display.js'
import InstanceConfigurationFields from './InstanceConfigurationFields.vue'
import InstanceNetwork from './InstanceNetwork.vue'
import InstanceNetworkRules from './InstanceNetworkRules.vue'
import OsFields from './OsFields.vue'

const props = defineProps({
  api: { type: Object, required: true },
  active: Boolean,
  instanceId: { type: [Number, String], required: true },
  permissions: { type: Array, required: true },
})
const emit = defineEmits(['back'])
const canWrite = computed(() => props.permissions.includes('instances.write'))
const canListNodes = computed(() => props.permissions.includes('nodes.read'))
const canListCustomers = computed(() => props.permissions.includes('customers.read'))
const instance = ref(null)
const nodes = ref([])
const customers = ref([])
const tasks = ref([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const assignment = ref('')
const expiryDraft = ref('')
const releasingExpiry = ref(false)
const reinstallOpen = ref(false)
const reinstallForm = reactive({ os: '', osType: '', osPassword: '' })
const remarkOpen = ref(false)
const configOpen = ref(false)
const deleteOpen = ref(false)
const actionOpen = ref(false)
const confirmedAction = ref('')
const recreatePassword = ref('')
const formError = ref('')
const remarkDraft = ref('')
const configDraft = reactive({ cpu: 1, memoryMB: 512, diskGB: 10, portLimit: 0, domainLimit: 0, firewallEnabled: false, configuration: {} })
const recoveryLimits = reactive({ snapshotLimit: 0, backupLimit: 0 })
const migrationOpen = ref(false)
const migrationForm = reactive({ targetNodeId: '', osPassword: '' })
const migrationTask = computed(() => tasks.value.find(task => task.action === 'migrate' && ['pending', 'unknown'].includes(task.state)))
const migrationTargets = computed(() => nodes.value.filter(node => node.type === 'hyperv' && businessId(node.id) !== businessId(instance.value?.nodeId) && !['0', '2'].includes(String(node.options?.state ?? 1))))
const currentNode = computed(() => nodes.value.find(node => businessId(node.id) === businessId(instance.value?.nodeId)))
const selectedCustomer = computed(() => customers.value.find(customer => businessId(customer.id) === businessId(assignment.value)))
const deletionPending = computed(() => tasks.value.some(task => ['delete', 'migrate'].includes(task.action) && ['pending', 'unknown'].includes(task.state)))

async function refresh() {
  if (!props.active || loading.value)
    return
  loading.value = true
  error.value = ''
  try {
    const [detail, taskRows, nodeRows, customerRows] = await Promise.all([
      props.api.instance(props.instanceId),
      props.api.instanceTasks(props.instanceId),
      canListNodes.value ? props.api.nodes().catch(() => []) : [],
      canListCustomers.value ? props.api.customers().catch(() => []) : [],
    ])
    if (businessId(detail.id) !== businessId(props.instanceId))
      throw new Error('实例详情与当前页面不匹配，请刷新。')
    instance.value = detail
    recoveryLimits.snapshotLimit = detail.snapshotLimit || 0
    recoveryLimits.backupLimit = detail.backupLimit || 0
    assignment.value = businessId(detail.customerId)
    expiryDraft.value = toLocalDateTime(detail.expiresAt)
    tasks.value = taskRows || []
    nodes.value = nodeRows || []
    customers.value = customerRows || []
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    loading.value = false
  }
}

const actionNames = { start: '开机', stop: '关机', restart: '重启', poweroff: '强制断电', lock: '锁定', unlock: '解锁', recreate: '重建' }
const actionDescriptions = {
  poweroff: '强制断开云主机电源，未保存的数据可能丢失。',
  lock: '锁定会强制断电并禁止实例操作。',
  unlock: '解锁后会启动云主机。',
  recreate: '新控制器沿用实例编号、IP 和配置。开通失败时清理未完成的资源并重新开通；已开通时重装系统盘，保留数据盘。请先备份系统盘数据。',
}

function confirmAction(action) {
  confirmedAction.value = action
  recreatePassword.value = ''
  formError.value = ''
  actionOpen.value = true
}

async function perform(action) {
  if (!instance.value || saving.value)
    return
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const task = await props.api.act(props.instanceId, { action, ...(action === 'recreate' ? { osPassword: recreatePassword.value } : {}) })
    notice.value = `已提交${actionNames[action]}任务 ${task.id}`
    actionOpen.value = false
    recreatePassword.value = ''
    await refresh()
  }
  catch (failure) {
    error.value = failure.message
    formError.value = failure.message
  }
  finally {
    saving.value = false
  }
}

const reinstallImages = ref([])
const loadingImages = ref(false)
const managed = computed(() => Boolean(Number(instance.value?.controllerHostId)))
watch([reinstallOpen, () => props.instanceId, managed], async ([open, id], _, onCleanup) => {
  Object.assign(reinstallForm, { os: '', osType: '', osPassword: '' })
  reinstallImages.value = []
  loadingImages.value = false
  if (!open || !managed.value)
    return
  let active = true
  onCleanup(() => {
    active = false
  })
  loadingImages.value = true
  error.value = ''
  try {
    const rows = await props.api.instanceImages(id)
    if (!active)
      return
    reinstallImages.value = rows || []
    if (!reinstallImages.value.length)
      error.value = '当前宿主机暂无兼容的系统模板。'
  }
  catch (failure) {
    if (active)
      error.value = failure.message
  }
  finally {
    if (active)
      loadingImages.value = false
  }
})

async function reinstall() {
  if (saving.value || (managed.value && !reinstallImages.value.some(row => row.fileName === reinstallForm.os && row.osType === reinstallForm.osType)))
    return
  saving.value = true
  error.value = ''
  try {
    const task = await props.api.act(props.instanceId, {
      action: 'reinstall',
      os: reinstallForm.os.trim(),
      osType: reinstallForm.osType,
      osPassword: reinstallForm.osPassword,
    })
    notice.value = `已提交重装任务 ${task.id}`
    reinstallOpen.value = false
    Object.assign(reinstallForm, { os: '', osType: '', osPassword: '' })
    await refresh()
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function migrate() {
  saving.value = true
  formError.value = ''
  try {
    const task = await props.api.migrateInstance(props.instanceId, { ...migrationForm, targetNodeId: businessId(migrationForm.targetNodeId) })
    migrationOpen.value = false
    migrationForm.osPassword = ''
    notice.value = `已提交迁移任务 ${task.id}`
    await refresh()
  }
  catch (failure) {
    formError.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function cancelMigration() {
  saving.value = true
  error.value = ''
  try {
    const task = await props.api.cancelMigration(props.instanceId)
    notice.value = task.message || '已发送取消迁移请求。'
    await refresh()
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function saveAssignment() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await props.api.assign(props.instanceId, businessId(assignment.value) || null)
    notice.value = selectedCustomer.value ? `已分配给 ${selectedCustomer.value.displayName || selectedCustomer.value.username}` : '已取消客户分配'
    await refresh()
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function saveRecoveryLimits() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await props.api.setRecoveryPointLimits(props.instanceId, {
      snapshotLimit: Number(recoveryLimits.snapshotLimit),
      backupLimit: Number(recoveryLimits.backupLimit),
    })
    notice.value = '快照与备份配额已更新。'
    await refresh()
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function saveExpiry() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const expiresAt = expiryDraft.value ? new Date(expiryDraft.value).toISOString() : null
    await props.api.setInstanceExpiry(props.instanceId, expiresAt)
    notice.value = expiresAt ? '云主机到期时间已更新。' : '云主机到期时间已清除。'
    await refresh()
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function releaseExpiry() {
  releasingExpiry.value = true
  error.value = ''
  notice.value = ''
  try {
    await props.api.releaseInstanceExpiry(props.instanceId)
    notice.value = '已安排恢复，节点完成后会更新实例状态。'
    await refresh()
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    releasingExpiry.value = false
  }
}

function openRemark() {
  remarkDraft.value = instance.value.remark || ''
  formError.value = ''
  remarkOpen.value = true
}

function openConfig() {
  Object.assign(configDraft, {
    cpu: instance.value.cpu,
    memoryMB: instance.value.memoryMB,
    diskGB: instance.value.diskGB,
    portLimit: instance.value.portLimit || 0,
    domainLimit: instance.value.domainLimit || 0,
    firewallEnabled: Boolean(instance.value.firewallEnabled),
    configuration: { ...(instance.value.configuration || {}) },
  })
  formError.value = ''
  configOpen.value = true
}

async function saveRemark() {
  saving.value = true
  formError.value = ''
  try {
    await props.api.updateInstance(props.instanceId, { remark: remarkDraft.value })
    remarkOpen.value = false
    notice.value = '实例备注已更新。'
    await refresh()
  }
  catch (failure) {
    formError.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function saveConfig() {
  saving.value = true
  formError.value = ''
  try {
    const task = await props.api.updateInstanceConfig(props.instanceId, {
      cpu: Number(configDraft.cpu),
      memoryMB: Number(configDraft.memoryMB),
      diskGB: Number(configDraft.diskGB),
      portLimit: Number(configDraft.portLimit),
      domainLimit: Number(configDraft.domainLimit),
      firewallEnabled: configDraft.firewallEnabled,
      configuration: Object.fromEntries(Object.entries(configDraft.configuration).filter(([key, value]) => value !== instance.value.configuration?.[key])),
    })
    if (task.state === 'failed')
      throw new Error(task.message || '节点处理配置失败，请检查参数。')
    configOpen.value = false
    if (task.state === 'unknown')
      notice.value = task.message || `配置修改任务 ${task.id} 未收到节点确认，请在任务中心核对结果。`
    else if (task.state === 'succeeded')
      notice.value = '云主机配置已更新。'
    else
      notice.value = `已提交配置修改任务 ${task.id}，节点完成后更新规格。`
    await refresh()
  }
  catch (failure) {
    formError.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function removeInstance() {
  saving.value = true
  formError.value = ''
  try {
    const task = await props.api.deleteInstance(props.instanceId)
    deleteOpen.value = false
    tasks.value = [task, ...tasks.value.filter(item => item.id !== task.id)]
    notice.value = task.message || `已提交删除任务 ${task.id}，可在任务中心查看处理状态。`
  }
  catch (failure) {
    formError.value = failure.message
  }
  finally {
    saving.value = false
  }
}

function toLocalDateTime(value) {
  if (!value)
    return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime()))
    return ''
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60000)
  return local.toISOString().slice(0, 16)
}

watch(() => [props.active, props.instanceId], () => {
  if (props.active)
    refresh()
})
let migrationTimer
onMounted(() => {
  if (props.active)
    refresh()
  migrationTimer = setInterval(() => {
    if (props.active && migrationTask.value)
      refresh()
  }, 5000)
})
onUnmounted(() => clearInterval(migrationTimer))
</script>

<template>
  <div class="mb-2 flex items-center gap-2">
    <Button variant="outline" @click="emit('back')">
      <ArrowLeft />返回云主机面板
    </Button>
    <Button variant="outline" :disabled="loading" @click="refresh">
      <RotateCcw />刷新
    </Button>
  </div>
  <Feedback :loading="loading && !instance" :error="error" />
  <template v-if="instance">
    <div v-if="notice" class="notice notice-info" role="status">
      {{ notice }}
    </div>
    <section class="detail-hero surface">
      <div class="detail-identity">
        <div class="detail-mark">
          <Cpu />
        </div>
        <div>
          <div class="detail-name-row">
            <h2>{{ instance.name }}</h2><StateBadge :state="instance.state" />
          </div><p class="identifier">
            {{ instance.id }}
          </p>
        </div>
      </div>
      <div v-if="canWrite" class="detail-actions">
        <Button :disabled="saving || deletionPending || Boolean(instance.expiryStatus) || instance.state === 'locked'" @click="perform('start')">
          <CirclePlay />开机
        </Button>
        <Button variant="outline" :disabled="saving || deletionPending || Boolean(instance.expiryStatus) || instance.state === 'locked'" @click="perform('stop')">
          <Power />关机
        </Button>
        <Button variant="outline" :disabled="saving || deletionPending || Boolean(instance.expiryStatus) || instance.state === 'locked'" @click="perform('restart')">
          <RotateCcw />重启
        </Button>
        <Button variant="outline" :disabled="saving || deletionPending || Boolean(instance.expiryStatus) || instance.state === 'locked'" @click="confirmAction('poweroff')">
          <Power />强制断电
        </Button>
        <Button v-if="instance.state !== 'locked'" variant="outline" :disabled="saving || deletionPending || Boolean(instance.expiryStatus)" @click="confirmAction('lock')">
          <LockKeyhole />锁定
        </Button>
        <Button v-else variant="outline" :disabled="saving || deletionPending || Boolean(instance.expiryStatus)" @click="confirmAction('unlock')">
          <LockKeyholeOpen />解锁
        </Button>
        <Button variant="outline" :disabled="saving || deletionPending || Boolean(instance.expiryStatus) || instance.state === 'locked'" @click="reinstallOpen = true">
          <ArrowDownToLine />重装系统
        </Button>
        <Button variant="outline" :disabled="saving || deletionPending || Boolean(instance.expiryStatus) || instance.state === 'locked'" @click="confirmAction('recreate')">
          <RotateCcw />重建
        </Button>
        <Button variant="outline" :disabled="saving || deletionPending" @click="openRemark">
          <Pencil />编辑备注
        </Button>
        <Button variant="outline" :disabled="saving || deletionPending" @click="openConfig">
          <Settings2 />修改配置
        </Button>
        <Button variant="destructive" :disabled="saving || deletionPending" @click="formError = ''; deleteOpen = true">
          <Trash2 />删除
        </Button>
      </div>
    </section>
    <div class="detail-grid">
      <section class="surface detail-card">
        <div class="surface-header">
          <h2>资源规格</h2><Badge tone="accent">
            {{ nodeTypeLabels[currentNode?.type || instance.virtualType] || 'QZ' }}
          </Badge>
        </div>
        <div class="spec-grid">
          <div class="spec">
            <Cpu /><span>CPU</span><strong>{{ instance.cpu }} 核</strong>
          </div>
          <div class="spec">
            <MemoryStick /><span>内存</span><strong>{{ instance.memoryMB }} MB</strong>
          </div>
          <div class="spec">
            <HardDrive /><span>数据盘</span><strong>{{ instance.diskGB }} GB</strong>
          </div>
        </div>
        <dl class="detail-list">
          <div><dt>操作系统</dt><dd>{{ instance.os || '—' }} <span class="muted">{{ instance.osType || '' }}</span></dd></div>
          <div><dt>节点</dt><dd>{{ currentNode?.name || instance.nodeId }}</dd></div>
          <div>
            <dt>节点地址</dt><dd class="muted break-all">
              {{ currentNode?.url || '—' }}
            </dd>
          </div>
          <div><dt>状态</dt><dd><StateBadge :state="instance.state" /></dd></div>
          <div><dt>到期时间</dt><dd>{{ instance.expiresAt ? new Date(instance.expiresAt).toLocaleString() : '未设置' }}</dd></div>
          <div><dt>备注</dt><dd>{{ instance.remark || '—' }}</dd></div>
        </dl>
      </section>
      <section v-if="canWrite && canListCustomers" class="surface detail-card">
        <div class="surface-header">
          <h2>客户归属</h2><ShieldCheck class="section-icon" />
        </div>
        <form class="assignment-form" @submit.prevent="saveAssignment">
          <label class="field">客户账号
            <NativeSelect v-model="assignment">
              <option value="">未分配</option>
              <option v-for="customer in customers" :key="customer.id" :value="customer.id">{{ customer.displayName || customer.username }} · {{ customer.username }}</option>
            </NativeSelect>
          </label>
          <div class="assignment-current">
            <span class="status-dot" :class="{ 'status-dot-muted': !instance.customerId }" />
            {{ instance.customerId ? '已分配客户账号' : '当前实例没有客户归属' }}
          </div>
          <Button type="submit" :disabled="saving || deletionPending || businessId(assignment) === businessId(instance.customerId)">
            {{ saving ? '正在保存…' : '保存分配' }}
          </Button>
        </form>
      </section>
    </div>
    <section v-if="canWrite" class="surface expiry-instance-card">
      <div class="surface-header">
        <h2>快照与备份配额</h2>
      </div>
      <form class="expiry-instance-form" @submit.prevent="saveRecoveryLimits">
        <label class="field">快照数量<Input v-model.number="recoveryLimits.snapshotLimit" type="number" min="0" max="1000" step="1" required /></label>
        <label class="field">备份数量<Input v-model.number="recoveryLimits.backupLimit" type="number" min="0" max="1000" step="1" required /></label>
        <Button type="submit" :disabled="saving || deletionPending">
          保存配额
        </Button>
      </form>
    </section>
    <section v-if="canWrite && currentNode?.type === 'hyperv'" class="surface expiry-instance-card">
      <div class="surface-header">
        <h2>跨节点迁移</h2>
      </div>
      <div v-if="currentNode?.type === 'hyperv'" class="expiry-instance-actions">
        <template v-if="migrationTask">
          <span>目标节点 {{ nodes.find((node) => businessId(node.id) === businessId(migrationTask.targetNodeId))?.name || migrationTask.targetNodeId }} · {{ migrationTask.message || '迁移处理中，等待节点回执' }}</span>
          <Button variant="outline" :disabled="saving" @click="cancelMigration">
            取消迁移
          </Button>
        </template>
        <Button v-else :disabled="saving || !migrationTargets.length || !['running', 'stopped'].includes(instance.state) || Boolean(instance.expiryStatus)" @click="migrationForm.targetNodeId = ''; formError = ''; migrationOpen = true">
          迁移到其他节点
        </Button>
        <span v-if="!migrationTask && !migrationTargets.length" class="muted">请先添加目标 Hyper-V 节点。</span>
      </div>
    </section>
    <InstanceNetwork v-if="canWrite" :api="api" :instance-id="instanceId" :active="active" />
    <InstanceNetworkRules v-if="canWrite" :api="api" :instance-id="instanceId" :active="active" />
    <section v-if="canWrite" class="surface expiry-instance-card">
      <div class="surface-header">
        <h2>到期时间</h2><CalendarClock class="section-icon" />
      </div>
      <form class="expiry-instance-form" @submit.prevent="saveExpiry">
        <label class="field">到期日期和时间
          <input v-model="expiryDraft" class="control" type="datetime-local">
        </label>
        <div v-if="instance.expiryAction" class="expiry-instance-state">
          <template v-if="instance.expiryStatus === 'applied'">
            当前停用策略：{{ instance.expiryAction === 'shutdown' ? '正常关机' : '断网' }}。宽限期内续期会自动恢复；宽限期结束后可在此手动处理。
          </template>
          <template v-else-if="instance.expiryStatus === 'restoring'">
            恢复操作已排队，节点完成后会更新状态。
          </template>
          <template v-else>
            到期停用操作等待节点完成，系统会自动重试。
          </template>
        </div>
        <div class="expiry-instance-actions">
          <template v-if="instance.expiryStatus === 'applied'">
            <Button type="button" :disabled="saving || deletionPending || releasingExpiry || (instance.expiresAt && Date.parse(instance.expiresAt) <= Date.now())" @click="releaseExpiry">
              恢复停用前状态
            </Button>
          </template>
          <Button variant="outline" type="button" :disabled="saving || deletionPending || !instance.expiresAt" @click="expiryDraft = ''">
            清除日期
          </Button>
          <Button type="submit" :disabled="saving || deletionPending || expiryDraft === toLocalDateTime(instance.expiresAt)">
            保存到期时间
          </Button>
        </div>
      </form>
    </section>
    <section class="surface detail-tasks">
      <div class="surface-header">
        <h2>实例任务</h2><Button variant="outline" size="sm" @click="refresh">
          刷新任务
        </Button>
      </div>
      <TaskTable :rows="tasks" :loading="loading" :error="error" />
    </section>
  </template>
  <Dialog v-model:open="migrationOpen" title="跨节点迁移" :busy="saving">
    <form class="dialog-form" @submit.prevent="migrate">
      <label class="field">目标节点<NativeSelect v-model="migrationForm.targetNodeId" required><option value="">请选择目标节点</option><option v-for="node in migrationTargets" :key="node.id" :value="node.id">{{ node.name }}</option></NativeSelect></label>
      <label class="field">当前系统密码<Input v-model="migrationForm.osPassword" type="password" maxlength="128" autocomplete="off" /></label>
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button type="button" variant="outline" :disabled="saving" @click="migrationOpen = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          提交迁移
        </Button>
      </div>
    </form>
  </Dialog>
  <Dialog v-model:open="actionOpen" :title="actionNames[confirmedAction] || '实例操作'" :description="actionDescriptions[confirmedAction]" :busy="saving">
    <form class="dialog-form" @submit.prevent="perform(confirmedAction)">
      <label v-if="confirmedAction === 'recreate'" class="field">新系统密码<Input v-model="recreatePassword" type="password" minlength="8" maxlength="128" required autocomplete="new-password" /></label>
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button type="button" variant="outline" :disabled="saving" @click="actionOpen = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          {{ saving ? '正在提交…' : `确认${actionNames[confirmedAction] || ''}` }}
        </Button>
      </div>
    </form>
  </Dialog>
  <Dialog v-model:open="reinstallOpen" title="重装系统" :busy="saving">
    <form class="dialog-form" @submit.prevent="reinstall">
      <OsFields v-if="!loadingImages" :managed="managed" :images="reinstallImages" :model-value="reinstallForm" @update:model-value="Object.assign(reinstallForm, $event)" />
      <Feedback :error="error" :loading="loadingImages" />
      <div class="dialog-actions">
        <Button variant="outline" :disabled="saving" @click="reinstallOpen = false">
          取消
        </Button><Button type="submit" :disabled="saving || (managed && !reinstallForm.os)">
          {{ saving ? '正在提交…' : '提交重装任务' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <Dialog v-model:open="remarkOpen" title="编辑备注" :busy="saving">
    <form class="dialog-form" @submit.prevent="saveRemark">
      <label class="field">备注<Textarea v-model="remarkDraft" rows="3" maxlength="1000" /></label>
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button type="button" variant="outline" :disabled="saving" @click="remarkOpen = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          {{ saving ? '正在保存…' : '保存备注' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <Dialog v-model:open="configOpen" title="修改配置" :busy="saving" wide>
    <form class="dialog-form" @submit.prevent="saveConfig">
      <label class="field">CPU（核）<Input v-model.number="configDraft.cpu" type="number" min="1" max="256" step="1" required /></label>
      <label class="field">内存（MB）<Input v-model.number="configDraft.memoryMB" type="number" min="128" max="2097152" step="1" required /></label>
      <label v-if="!Number(instance?.controllerHostId)" class="field">数据盘（GB）<Input v-model.number="configDraft.diskGB" type="number" :min="instance?.diskGB ?? 0" max="131072" step="1" required /></label>
      <label class="field">端口转发配额<Input v-model.number="configDraft.portLimit" type="number" min="0" max="65535" required /></label>
      <label class="field">域名转发配额<Input v-model.number="configDraft.domainLimit" type="number" min="0" max="10000" required /></label>
      <label class="field"><span><input v-model="configDraft.firewallEnabled" type="checkbox"> 允许配置防火墙</span></label>
      <InstanceConfigurationFields v-model="configDraft.configuration" v-model:data-size="configDraft.diskGB" :managed-instance="Number(instance?.controllerHostId) ? instance : null" :node-type="currentNode?.type || ''" />
      <Feedback :error="formError" />
      <div class="dialog-actions">
        <Button type="button" variant="outline" :disabled="saving" @click="configOpen = false">
          取消
        </Button><Button type="submit" :disabled="saving">
          {{ saving ? '正在提交…' : '提交修改' }}
        </Button>
      </div>
    </form>
  </Dialog>
  <Dialog v-model:open="deleteOpen" title="删除实例" description="提交删除任务后，节点会删除该云主机及其数据。" :busy="saving">
    <p>确认删除云主机 {{ instance?.name }}？</p>
    <Feedback :error="formError" />
    <div class="dialog-actions">
      <Button type="button" variant="outline" :disabled="saving" @click="deleteOpen = false">
        取消
      </Button><Button type="button" variant="destructive" :disabled="saving" @click="removeInstance">
        {{ saving ? '正在提交…' : '确认删除' }}
      </Button>
    </div>
  </Dialog>
</template>
