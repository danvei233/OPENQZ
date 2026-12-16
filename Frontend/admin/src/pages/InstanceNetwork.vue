<script setup>
import { computed, ref, watch } from 'vue'

import { Button } from '../components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card'
import Dialog from '../components/ui/Dialog.vue'
import { NativeSelect, NativeSelectOption } from '../components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '../components/ui/table'
import { businessId } from '../lib/businessId.mjs'

const props = defineProps({ api: { type: Object, required: true }, instanceId: { type: [Number, String], required: true }, active: Boolean, embedded: Boolean })
const emit = defineEmits(['updated'])
const network = ref(null)
const error = ref('')
const message = ref('')
const loading = ref(false)
const busy = ref(false)
const dialog = ref(false)
const selectedIP = ref('')
const action = ref('')
const selectedRow = ref(null)
const actionNames = { add: '分配 IP', remove: '移除 IP', primary: '设置主 IP', reset: '重置网络' }
const rows = computed(() => {
  const result = []
  const primary = network.value?.interfaces?.eth1 || {}
  const secondary = network.value?.interfaces?.eth2 || {}
  const resourceFor = ip => network.value?.addresses?.find(item => item.ip === ip) || {}
  if (primary.ip)
    result.push({ ...resourceFor(primary.ip), ip: primary.ip, netmask: primary.netmask, gateway: primary.gateway, label: '主 IP' })
  for (const item of primary.attachip || []) result.push({ ...resourceFor(item.ip), ip: item.ip, netmask: item.mask, label: '附加 IP' })
  if (secondary.ip)
    result.push({ ...resourceFor(secondary.ip), ip: secondary.ip, netmask: secondary.netmask, gateway: secondary.gateway, label: '内网 IP' })
  for (const item of network.value?.addresses || []) {
    if (!result.some(row => row.ip === item.ip))
      result.push({ ...item, label: item.kind === 'private-ips' ? '内网 IP' : '分配 IP' })
  }
  return result
})
async function refresh() {
  if (!props.active)
    return
  loading.value = true
  error.value = ''
  try {
    network.value = await props.api.instanceNetwork(props.instanceId)
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    loading.value = false
  }
}
function openAction(nextAction, row = null) {
  action.value = nextAction
  selectedRow.value = row
  selectedIP.value = ''
  dialog.value = true
}
async function submit() {
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const task = action.value === 'reset'
      ? await props.api.resetInstanceNetwork(props.instanceId)
      : await props.api.changeInstanceIP(props.instanceId, action.value, businessId(action.value === 'add' ? selectedIP.value : selectedRow.value.id))
    message.value = task.state === 'succeeded' ? `${actionNames[action.value]}完成` : task.message || { failed: `${actionNames[action.value]}失败`, pending: '节点正在处理请求' }[task.state] || '未收到节点执行结果'
    dialog.value = false
    await refresh()
    emit('updated')
  }
  catch (failure) { error.value = failure.message }
  finally { busy.value = false }
}
watch(() => [props.active, props.instanceId], refresh, { immediate: true })
</script>

<template>
  <Card :class="{ 'border-0 bg-transparent py-0 shadow-none': embedded }">
    <CardHeader class="flex flex-row items-center justify-between gap-4">
      <div v-if="!embedded">
        <CardTitle>IP 与网络</CardTitle><CardDescription>管理实例 IP 地址与网络配置</CardDescription>
      </div>
      <div class="flex gap-2">
        <Button variant="outline" :disabled="loading" @click="refresh">
          刷新
        </Button>
        <Button v-if="!embedded" variant="outline" :disabled="busy || network?.busy || !network?.interfaces?.eth1?.ip" @click="openAction('reset')">
          重置网络
        </Button>
        <Button :disabled="busy || network?.busy || !network?.available?.length" @click="openAction('add')">
          分配 IP
        </Button>
      </div>
    </CardHeader>
    <CardContent>
      <p v-if="error" class="mb-4 text-sm text-destructive" role="alert">
        {{ error }}
      </p>
      <p v-if="message" class="mb-4 text-sm" role="status">
        {{ message }}
      </p>
      <p v-if="network?.busy" class="mb-4 text-sm text-muted-foreground">
        实例有尚未结束的网络任务。
      </p>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>IP 地址</TableHead><TableHead>类型</TableHead><TableHead>网关</TableHead><TableHead>掩码</TableHead><TableHead>MAC 地址</TableHead><TableHead pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="row in rows" :key="`${row.label}-${row.ip}`">
            <TableCell>{{ row.ip }}</TableCell><TableCell>{{ row.label }}</TableCell><TableCell>{{ row.gateway || '—' }}</TableCell><TableCell>{{ row.netmask || '—' }}</TableCell><TableCell>{{ row.mac || '—' }}</TableCell>
            <TableCell pinned-action>
              <div v-if="row.label === '附加 IP' && row.kind === 'public-ips' && row.id" class="flex gap-2">
                <Button size="sm" variant="outline" :disabled="busy || network?.busy" @click="openAction('primary', row)">
                  设为主 IP
                </Button>
                <Button size="sm" variant="outline" :disabled="busy || network?.busy" @click="openAction('remove', row)">
                  移除
                </Button>
              </div>
              <span v-else>—</span>
            </TableCell>
          </TableRow>
          <TableRow v-if="!rows.length">
            <TableCell colspan="6">
              {{ loading ? '加载中…' : '暂无 IP 地址' }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </CardContent>
  </Card>
  <Dialog v-model:open="dialog" :title="actionNames[action] || 'IP 与网络'" :wide="embedded && action === 'add'" :busy="busy">
    <div class="dialog-form">
      <p v-if="action === 'remove'">
        确认从实例移除 {{ selectedRow?.ip }}？
      </p>
      <p v-else-if="action === 'primary'">
        确认将 {{ selectedRow?.ip }} 设置为主 IP？
      </p>
      <p v-else-if="action === 'reset'">
        确认重置实例网络？
      </p>
      <NativeSelect v-if="action === 'add'" v-model="selectedIP" aria-label="选择 IP 地址">
        <NativeSelectOption value="">
          请选择 IP 地址
        </NativeSelectOption>
        <NativeSelectOption v-for="item in network?.available || []" :key="item.id" :value="item.id">
          {{ item.ip }} / {{ item.netmask }}
        </NativeSelectOption>
      </NativeSelect>
      <p v-if="error" class="text-sm text-destructive" role="alert">
        {{ error }}
      </p>
      <div class="dialog-actions">
        <Button variant="outline" :disabled="busy" @click="dialog = false">
          取消
        </Button>
        <Button :disabled="busy || (action === 'add' && !selectedIP)" @click="submit">
          {{ busy ? '处理中…' : '确认' }}
        </Button>
      </div>
    </div>
  </Dialog>
</template>
