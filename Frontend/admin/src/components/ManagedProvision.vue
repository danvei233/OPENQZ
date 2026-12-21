<script setup>
import { onMounted, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'

import { systemPools } from '../lib/provisioningCapacity.mjs'
import Feedback from './Feedback.vue'
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'
import Input from './ui/Input.vue'

const props = defineProps({ api: Object, host: Object, media: Array, record: Object, submit: Function })
const emit = defineEmits(['close'])
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const pools = ref([])
const networks = ref([])
const ids = ref([])
const password = ref('')
const cidr = ref('')
const gateway = ref('')
const dns = ref('')
const form = ref({ name: '', cpu: 4, memory: 4, system: 30, data: 0, generation: '2', guestOs: 'linux', poolId: '', mediaId: '', networkId: '', start: false, deleteStorage: true, deleteBackups: false, force: false })

function gib(value) {
  return `${(Number(value || 0) / 1024 ** 3).toFixed(1)} GiB`
}

watch(() => form.value.mediaId, (id) => {
  const selected = props.media.find(item => String(item.id) === String(id))
  if (selected?.kind !== 'image')
    return
  if (selected.generation)
    form.value.generation = String(selected.generation)
  if (selected.guestOs)
    form.value.guestOs = selected.guestOs
  form.value.system = Math.max(Number(form.value.system), Math.ceil((selected.virtualSize || 0) / 1024 ** 3))
})

async function query(action) {
  const outcome = await props.api.hostQuery(props.host.id, { action })
  if (outcome.state !== 'succeeded')
    throw new Error(outcome.error)
  return outcome.result
}

onMounted(async () => {
  try {
    if (!props.record) {
      const result = await Promise.all([query('storage.pools'), query('network.catalog'), props.api.hostResourceIDs(props.host.id, 4)])
      pools.value = result[0]
      networks.value = result[1]
      ids.value = result[2]
      form.value.networkId = networks.value.length ? String(networks.value[0].id) : ''
    }
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    loading.value = false
  }
})

async function save() {
  busy.value = true
  error.value = ''
  try {
    if (props.record) {
      await props.submit({ action: 'instance.delete', instanceId: props.record.id, params: { deleteStorage: form.value.deleteStorage, deleteBackups: form.value.deleteBackups, force: form.value.force } })
    }
    else {
      if (ids.value.length !== 4)
        throw new Error('资源编号分配失败，请重新打开')
      const value = form.value
      const initialize = value.start && props.media.some(item => String(item.id) === String(value.mediaId) && item.kind === 'image')
      await props.submit({
        action: 'instance.create',
        instanceId: ids.value[0],
        params: {
          name: value.name,
          ...(initialize && password.value ? { password: password.value } : {}),
          ...(initialize && value.networkId && cidr.value.trim() ? { initialNetwork: { cidr: cidr.value.trim(), gateway: gateway.value.trim(), dns: dns.value.split(/[\s,，]+/).filter(Boolean) } } : {}),
          cpu: Number(value.cpu),
          memoryBytes: Math.round(Number(value.memory) * 1024 ** 3),
          systemBytes: Math.round(Number(value.system) * 1024 ** 3),
          dataBytes: Math.round(Number(value.data) * 1024 ** 3),
          generation: Number(value.generation),
          guestOs: value.guestOs,
          storagePoolId: Number(value.poolId || 0),
          mediaId: value.mediaId ? String(value.mediaId) : 0,
          networkId: Number(value.networkId || 0),
          systemDiskId: ids.value[1],
          dataDiskId: Number(value.data) > 0 ? ids.value[2] : 0,
          attachmentId: value.networkId ? ids.value[3] : 0,
          start: value.start,
        },
      })
    }
    emit('close')
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    busy.value = false
  }
}
</script>

<template>
  <Dialog open :title="record ? '删除虚拟机' : '创建虚拟机'" :busy="busy" @update:open="!$event && emit('close')">
    <form class="dialog-form" @submit.prevent="save">
      <Feedback :error="error" :loading="loading" />
      <template v-if="!loading && record">
        <p class="font-medium">
          {{ record.name }}
        </p>
        <label class="flex items-center gap-2"><input v-model="form.deleteStorage" type="checkbox">释放磁盘和配置文件</label>
        <label class="flex items-center gap-2"><input v-model="form.deleteBackups" type="checkbox">同时删除备份</label>
        <label class="flex items-center gap-2"><input v-model="form.force" type="checkbox">强制关闭运行中的虚拟机</label>
      </template>
      <div v-else-if="!loading" class="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <label class="field sm:col-span-2">虚拟机名<Input v-model="form.name" required maxlength="128" /></label>
        <label class="field">CPU 核数<Input v-model="form.cpu" type="number" min="1" max="2048" required /></label>
        <label class="field">内存（GiB）<Input v-model="form.memory" type="number" min="0.03125" step="0.03125" required /></label>
        <label class="field">系统盘（GiB）<Input v-model="form.system" type="number" min="1" step="1" required /></label>
        <label class="field">数据盘（GiB）<Input v-model="form.data" type="number" min="0" step="1" required /></label>
        <label class="field">代数<NativeSelect v-model="form.generation"><option value="2">第 2 代</option><option value="1">第 1 代</option></NativeSelect></label>
        <label class="field">系统类型<NativeSelect v-model="form.guestOs"><option value="linux">Linux</option><option value="windows">Windows</option></NativeSelect></label>
        <label class="field sm:col-span-2">安装介质<NativeSelect v-model="form.mediaId"><option value="">空白磁盘</option><option v-for="item in media.filter(row => row.id > 0)" :key="item.id" :value="String(item.id)">{{ item.name }}</option></NativeSelect></label>
        <label class="field sm:col-span-2">系统盘存储池<NativeSelect v-model="form.poolId"><option value="">自动选择可用容量最多的位置</option><option v-for="pool in systemPools(pools)" :key="pool.poolId" :value="String(pool.poolId)">{{ pool.poolName }}</option></NativeSelect></label>
        <div class="sm:col-span-2 divide-y text-sm">
          <div v-for="location in pools.filter(row => !form.poolId || row.poolId === Number(form.poolId))" :key="location.path" class="flex justify-between gap-3 py-2">
            <span class="break-all">{{ location.path }}</span><span class="shrink-0" :class="location.error ? 'text-destructive' : 'text-muted-foreground'">{{ location.error || `可分配 ${gib(location.available)}` }}</span>
          </div>
        </div>
        <label class="field sm:col-span-2">网络<NativeSelect v-model="form.networkId"><option value="">暂不添加网卡</option><option v-for="network in networks" :key="network.id" :value="String(network.id)">{{ network.name || network.switch }}</option></NativeSelect></label>
        <label class="flex items-center gap-2 sm:col-span-2"><input v-model="form.start" type="checkbox">创建后开机</label>
        <template v-if="form.start && media.some(item => String(item.id) === String(form.mediaId) && item.kind === 'image')">
          <label class="field sm:col-span-2">{{ form.guestOs === 'windows' ? 'Administrator' : 'root' }} 初始密码<Input v-model="password" type="password" autocomplete="new-password" placeholder="留空保留模板密码" /></label>
          <template v-if="form.networkId">
            <label class="field">静态 IPv4 / 前缀<Input v-model="cidr" placeholder="留空沿用模板网络" /></label>
            <label v-if="cidr" class="field">网关<Input v-model="gateway" /></label>
            <label v-if="cidr" class="field sm:col-span-2">DNS<Input v-model="dns" placeholder="多个地址用逗号分隔" /></label>
          </template>
        </template>
      </div>
      <div class="dialog-actions">
        <Button variant="outline" type="button" :disabled="busy" @click="emit('close')">
          取消
        </Button>
        <Button type="submit" :variant="record ? 'destructive' : 'default'" :disabled="loading || busy || (!record && ids.length !== 4)">
          {{ record ? '删除' : '创建' }}
        </Button>
      </div>
    </form>
  </Dialog>
</template>
