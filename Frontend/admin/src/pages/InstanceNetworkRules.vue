<script setup>
import { computed, reactive, ref, watch } from 'vue'

import { Button } from '../components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../components/ui/dialog'
import { Input } from '../components/ui/input'
import { NativeSelect, NativeSelectOption } from '../components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table'
import { Tabs, TabsList, TabsTrigger } from '../components/ui/tabs'

const props = defineProps({ api: { type: Object, required: true }, instanceId: { type: [Number, String], required: true }, active: Boolean })
const result = ref({ rules: [] })
const kind = ref('firewall')
const error = ref('')
const message = ref('')
const loading = ref(false)
const busy = ref(false)
const dialog = ref(false)
const removing = ref(null)
const reapplying = ref(null)
const form = reactive({ name: '', direction: 'in', method: 'accept', protocol: 'TCP', port: 'ANY', ip: 'ANY', priority: '1000', sourcePort: '', destinationPort: '80', domain: '' })
const suggestedPorts = ref([])
const findingPorts = ref(false)
const names = { firewall: '防火墙', port: '端口转发', domain: '域名规则' }
const stateLabels = new Map([
  ['ready', '已生效'],
  ['adding', '添加请求未结案'],
  ['removing', '删除请求未结案'],
  ['pending', '处理中'],
  ['needs_reapply', '迁移后待应用'],
  ['reapplying', '重新应用请求未结案'],
  ['reapply_failed', '重新应用失败'],
  ['inactive', '未生效'],
  ['unverified', '待核实'],
  ['unknown', '结果未明'],
  ['failed', '应用失败'],
])
const directions = new Map([['in', '入站'], ['out', '出站']])
const methods = new Map([['accept', '允许'], ['drop', '拒绝']])
const protocols = new Map([['ANY', '全部协议'], ['TCP', 'TCP'], ['UDP', 'UDP'], ['ICMP', 'ICMP']])
const editableStates = ['ready', 'needs_reapply', 'reapply_failed', 'inactive']
const rows = computed(() => result.value.rules.filter(item => item.rule.kind === kind.value))
const quotaUsed = computed(() => rows.value.filter(item => !item.rule.legacySystem).length)
const limit = computed(() => kind.value === 'port' ? result.value.portLimit : result.value.domainLimit)
const enabled = computed(() => kind.value === 'firewall' ? result.value.firewallEnabled : kind.value === 'domain' ? result.value.domainSupported : true)
const canAdd = computed(() => enabled.value && !result.value.busy && !busy.value && (kind.value === 'firewall' || quotaUsed.value < limit.value))
async function refresh() {
  if (!props.active)
    return
  loading.value = true
  error.value = ''
  try {
    result.value = await props.api.instanceNetworkRules(props.instanceId)
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    loading.value = false
  }
}
function openAdd() {
  removing.value = null
  reapplying.value = null
  error.value = ''
  suggestedPorts.value = []
  Object.assign(form, { name: '', direction: 'in', method: 'accept', protocol: 'TCP', port: 'ANY', ip: 'ANY', priority: '1000', sourcePort: '', destinationPort: '80', domain: '' })
  dialog.value = true
}
function openRemove(row) {
  removing.value = row
  reapplying.value = null
  error.value = ''
  dialog.value = true
}
function openReapply(row) {
  reapplying.value = row
  removing.value = null
  form.sourcePort = row.rule.sourcePort || ''
  error.value = ''
  dialog.value = true
}
async function findPorts() {
  findingPorts.value = true
  error.value = ''
  try {
    suggestedPorts.value = await props.api.availableInstancePorts(props.instanceId, String(form.sourcePort))
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    findingPorts.value = false
  }
}
async function submit() {
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    let task
    if (reapplying.value) {
      task = await props.api.reapplyInstanceNetworkRule(props.instanceId, reapplying.value.id, kind.value === 'port' ? String(form.sourcePort) : '')
    }
    else if (removing.value) {
      task = await props.api.removeInstanceNetworkRule(props.instanceId, removing.value.id)
    }
    else {
      task = await props.api.addInstanceNetworkRule(props.instanceId, {
        ...form,
        kind: kind.value,
        port: String(form.port),
        priority: String(form.priority),
        sourcePort: String(form.sourcePort),
        destinationPort: String(form.destinationPort),
      })
    }
    message.value = task.state === 'succeeded' ? '网络规则已更新' : task.message || { failed: '网络规则操作失败', pending: '节点正在处理请求' }[task.state] || '未收到节点执行结果'
    dialog.value = false
    await refresh()
  }
  catch (failure) { error.value = failure.message }
  finally { busy.value = false }
}
watch(() => [props.active, props.instanceId], refresh, { immediate: true })
watch(() => form.protocol, (protocol) => {
  if (protocol === 'ANY' || protocol === 'ICMP')
    form.port = 'ANY'
})
</script>

<template>
  <Card>
    <CardHeader class="flex flex-row items-center justify-between gap-4">
      <div><CardTitle>网络规则</CardTitle><CardDescription>管理防火墙、端口转发和域名规则</CardDescription></div>
      <div class="flex gap-2">
        <Button variant="outline" :disabled="loading" @click="refresh">
          刷新
        </Button><Button :disabled="!canAdd" @click="openAdd">
          添加{{ names[kind] }}
        </Button>
      </div>
    </CardHeader>
    <CardContent class="space-y-4">
      <Tabs v-model="kind">
        <TabsList>
          <TabsTrigger value="firewall">
            防火墙
          </TabsTrigger><TabsTrigger value="port">
            端口转发
          </TabsTrigger><TabsTrigger value="domain">
            域名规则
          </TabsTrigger>
        </TabsList>
      </Tabs>
      <p v-if="error" class="text-sm text-destructive" role="alert">
        {{ error }}
      </p>
      <p v-if="message" class="text-sm" role="status">
        {{ message }}
      </p>
      <p v-if="kind === 'firewall' && !result.firewallEnabled" class="text-sm text-muted-foreground">
        请在实例配置中启用防火墙管理。
      </p>
      <p v-if="kind === 'domain' && !result.domainSupported" class="text-sm text-muted-foreground">
        {{ result.domainUnavailableReason }}
      </p>
      <p v-else-if="kind !== 'firewall'" class="text-sm text-muted-foreground">
        已使用 {{ quotaUsed }} / {{ limit || 0 }} 条规则
      </p>
      <p v-if="result.busy" class="text-sm text-muted-foreground">
        实例有尚未结束的网络任务。
      </p>
      <Table>
        <TableHeader>
          <TableRow>
            <template v-if="kind === 'firewall'">
              <TableHead>方向</TableHead><TableHead>协议</TableHead><TableHead>动作</TableHead><TableHead>端口</TableHead><TableHead>远端 IP</TableHead><TableHead>优先级</TableHead>
            </template>
            <template v-else-if="kind === 'port'">
              <TableHead>服务名称</TableHead><TableHead>公网端口</TableHead><TableHead>目标 IP</TableHead><TableHead>目标端口</TableHead>
            </template>
            <template v-else>
              <TableHead>域名</TableHead><TableHead>目标 IP</TableHead>
            </template>
            <TableHead>状态</TableHead><TableHead pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="row in rows" :key="row.id">
            <template v-if="kind === 'firewall'">
              <TableCell>{{ directions.get(row.rule.direction) ?? '待核实' }}</TableCell>
              <TableCell>{{ protocols.get(row.rule.protocol) ?? '待核实' }}</TableCell>
              <TableCell>{{ methods.get(row.rule.method) ?? '待核实' }}</TableCell>
              <TableCell>{{ ['ANY', '-1'].includes(row.rule.port) ? '全部端口' : row.rule.port || '待核实' }}</TableCell>
              <TableCell>{{ ['ANY', '0.0.0.0', '0.0.0.0/0'].includes(row.rule.ip) ? '全部 IP' : row.rule.ip || '待核实' }}</TableCell>
              <TableCell>{{ row.rule.priority || '待核实' }}</TableCell>
            </template>
            <template v-else-if="kind === 'port'">
              <TableCell>{{ row.rule.name || '未命名映射' }}</TableCell><TableCell>{{ row.rule.sourcePort || '待核实' }}</TableCell><TableCell>{{ row.rule.destinationIP || '待核实' }}</TableCell><TableCell>{{ row.rule.destinationPort || '待核实' }}</TableCell>
            </template>
            <template v-else>
              <TableCell>{{ row.rule.domain || '待核实' }}</TableCell><TableCell>{{ row.rule.destinationIP || '待核实' }}</TableCell>
            </template>
            <TableCell>
              <div>{{ stateLabels.get(row.state) ?? '状态待确认' }}</div><p v-if="row.message" class="mt-1 text-xs text-muted-foreground">
                {{ row.message }}
              </p>
            </TableCell>
            <TableCell pinned-action>
              <div class="flex gap-2">
                <Button size="sm" variant="outline" :disabled="busy || result.busy || !editableStates.includes(row.state)" @click="openReapply(row)">
                  重新下发
                </Button>
                <Button size="sm" variant="outline" :disabled="busy || result.busy || !editableStates.includes(row.state)" @click="openRemove(row)">
                  删除
                </Button>
              </div>
            </TableCell>
          </TableRow>
          <TableRow v-if="!rows.length">
            <TableCell :colspan="kind === 'firewall' ? 8 : kind === 'port' ? 6 : 4">
              {{ loading ? '加载中…' : '暂无规则' }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </CardContent>
  </Card>
  <Dialog v-model:open="dialog">
    <DialogContent>
      <DialogHeader><DialogTitle>{{ reapplying ? '重新下发' : removing ? '删除' : '添加' }}{{ names[kind] }}</DialogTitle><DialogDescription>{{ reapplying ? '系统将按步骤移除原端点规则并下发到实例当前节点。发生失败时可查看结果并重试。' : removing ? '确认删除这条已登记的网络规则？' : '保存后会将规则下发至当前实例所在的节点。' }}</DialogDescription></DialogHeader>
      <form id="network-rule-form" class="grid gap-4" @submit.prevent="submit">
        <label v-if="reapplying && kind === 'port'" class="grid gap-2 text-sm">公网端口<Input v-model="form.sourcePort" type="number" min="1" max="65535" required /><span class="text-xs text-muted-foreground">迁移目标节点发生端口冲突时，可指定新的公网端口。</span></label>
        <template v-if="!removing && !reapplying && kind === 'firewall'">
          <div class="grid grid-cols-2 gap-4">
            <label class="grid gap-2 text-sm">方向<NativeSelect v-model="form.direction"><NativeSelectOption value="in">入站</NativeSelectOption><NativeSelectOption value="out">出站</NativeSelectOption></NativeSelect></label>
            <label class="grid gap-2 text-sm">动作<NativeSelect v-model="form.method"><NativeSelectOption value="accept">允许</NativeSelectOption><NativeSelectOption value="drop">拒绝</NativeSelectOption></NativeSelect></label>
            <label class="grid gap-2 text-sm">协议<NativeSelect v-model="form.protocol"><NativeSelectOption value="ANY">全部</NativeSelectOption><NativeSelectOption value="TCP">TCP</NativeSelectOption><NativeSelectOption value="UDP">UDP</NativeSelectOption><NativeSelectOption value="ICMP">ICMP</NativeSelectOption></NativeSelect></label>
            <label class="grid gap-2 text-sm">端口<Input v-model="form.port" required placeholder="ANY 表示全部端口" :disabled="form.protocol === 'ANY' || form.protocol === 'ICMP'" /></label>
          </div>
          <label class="grid gap-2 text-sm">远端 IP / CIDR<Input v-model="form.ip" required placeholder="ANY、192.0.2.1 或 192.0.2.0/24" /></label>
          <label class="grid gap-2 text-sm">优先级<Input v-model="form.priority" type="number" min="1" max="65535" required /></label>
        </template>
        <template v-else-if="!removing && !reapplying && kind === 'port'">
          <label class="grid gap-2 text-sm">服务名称<Input v-model="form.name" maxlength="80" placeholder="例如 SSH 或网站" /></label>
          <label class="grid gap-2 text-sm">公网端口<Input v-model="form.sourcePort" type="number" min="1" max="65535" placeholder="留空自动选择可用端口" /></label>
          <div class="flex flex-wrap gap-2">
            <Button type="button" variant="outline" size="sm" :disabled="findingPorts" @click="findPorts">
              {{ findingPorts ? '查询中…' : '查找可用端口' }}
            </Button>
            <Button v-for="port in suggestedPorts" :key="port" type="button" variant="outline" size="sm" @click="form.sourcePort = port">
              {{ port }}
            </Button>
          </div>
          <label class="grid gap-2 text-sm">目标端口<Input v-model="form.destinationPort" type="number" min="1" max="65535" required /></label>
          <p class="text-sm text-muted-foreground">
            目标 IP 使用实例当前的主 IP。
          </p>
        </template>
        <template v-else-if="!removing && !reapplying && kind === 'domain'">
          <label class="grid gap-2 text-sm">域名<Input v-model="form.domain" required maxlength="253" placeholder="example.com" /></label><p class="text-sm text-muted-foreground">
            新控制器按域名分流 HTTP 80 和 HTTPS 443。请将域名解析到网站入口，HTTPS 证书配在虚拟机内。
          </p>
        </template>
        <p v-if="error" class="text-sm text-destructive" role="alert">
          {{ error }}
        </p>
      </form>
      <DialogFooter>
        <Button variant="outline" :disabled="busy" @click="dialog = false">
          取消
        </Button><Button type="submit" form="network-rule-form" :disabled="busy">
          {{ busy ? '处理中…' : '确认' }}
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
