<script setup>
import { computed, ref } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'

import Feedback from '../components/Feedback.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { businessId } from '../lib/businessId.mjs'
import { taskStateLabels } from '../lib/display.js'

const props = defineProps({
  api: { type: Object, required: true },
  instances: { type: Array, required: true },
  nodes: { type: Array, required: true },
})
const emit = defineEmits(['complete'])
const action = ref('')
const open = ref(false)
const busy = ref(false)
const password = ref('')
const targetNode = ref('')
const expiry = ref('')
const selectedTargets = ref([])
const results = ref([])
const error = ref('')
const actions = {
  start: '开机',
  stop: '正常关机',
  restart: '重启',
  poweroff: '强制断电',
  lock: '锁定',
  unlock: '解锁',
  expiry: '修改到期时间',
  reset_network: '重置网络',
  migrate: '迁移节点',
  cancel_migration: '取消迁移',
  delete: '删除实例',
  recreate: '重建',
}
const targets = computed(() => props.nodes.filter(node => node.type === 'hyperv' && !['0', '2'].includes(String(node.options?.state ?? 1))))
function confirm(selectedAction, instances = props.instances) {
  if (!instances.length || busy.value)
    return
  action.value = selectedAction
  selectedTargets.value = [...instances]
  results.value = []
  error.value = ''
  password.value = ''
  targetNode.value = ''
  expiry.value = ''
  open.value = true
}
defineExpose({ confirm })
async function run() {
  if (busy.value)
    return
  busy.value = true
  error.value = ''
  results.value = []
  try {
    for (const instance of selectedTargets.value) {
      try {
        let result
        switch (action.value) {
          case 'delete': result = await props.api.deleteInstance(instance.id)
            break
          case 'expiry': result = await props.api.setInstanceExpiry(instance.id, expiry.value ? new Date(expiry.value).toISOString() : null)
            break
          case 'reset_network': result = await props.api.resetInstanceNetwork(instance.id)
            break
          case 'migrate': result = await props.api.migrateInstance(instance.id, { targetNodeId: businessId(targetNode.value), osPassword: password.value })
            break
          case 'cancel_migration': result = await props.api.cancelMigration(instance.id)
            break
          default: result = await props.api.act(instance.id, { action: action.value, ...(action.value === 'recreate' ? { osPassword: password.value } : {}) })
        }
        results.value.push({
          id: instance.id,
          name: instance.name,
          message: result?.id ? [taskStateLabels[result.state] || result.state, result.id, result.message].filter(Boolean).join(' · ') : '已保存',
          failed: result?.state === 'failed' || result?.state === 'unknown',
        })
      }
      catch (failure) {
        results.value.push({ id: instance.id, name: instance.name, message: failure.message, failed: true })
      }
    }
    password.value = ''
    open.value = false
    emit('complete')
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="flex flex-wrap items-center gap-2" role="group" aria-label="批量操作">
    <Button v-for="(label, value) in actions" v-show="!['migrate', 'cancel_migration'].includes(value) || !instances.some(row => Number(row.controllerHostId) > 0)" :key="value" size="sm" variant="outline" :disabled="!instances.length || busy" @click="confirm(value)">
      {{ label }}
    </Button>
    <slot />
    <span v-if="instances.length" class="text-sm text-muted-foreground">已选 {{ instances.length }} 台</span>
  </div>
  <ul v-if="results.length && !open" class="w-full space-y-2 text-sm" aria-label="批量操作结果">
    <li v-for="result in results" :key="result.id" :class="result.failed ? 'text-destructive' : 'text-muted-foreground'">
      {{ result.name }} · {{ result.message }}
    </li>
  </ul>
  <Dialog v-model:open="open" :title="action === 'migrate' ? '选择迁移节点' : action === 'expiry' ? '设置到期时间' : `批量${actions[action] || ''}`" :busy="busy" :wide="action === 'expiry'" :migration="action === 'migrate'">
    <form class="dialog-form" @submit.prevent="run">
      <p v-if="!['expiry', 'migrate'].includes(action)">
        对所选 {{ selectedTargets.length }} 台实例执行「{{ actions[action] }}」？
      </p>
      <p v-if="action === 'recreate'" class="text-destructive">
        新控制器将沿用实例编号、IP 和配置。开通失败的实例会清理未完成的资源并重新开通；已开通的实例将重装系统盘，保留数据盘。系统盘内容会被覆盖。
      </p>
      <p v-if="action === 'delete'" class="text-destructive">
        此操作涉及实例磁盘和数据，请确认所选实例及备份。
      </p>
      <p v-if="action === 'poweroff' || action === 'lock'" class="text-destructive">
        此操作会强制断电，未保存的数据可能丢失。
      </p>
      <label v-if="action === 'expiry'" class="field">到期时间<Input v-model="expiry" type="datetime-local" /></label>
      <label v-if="action === 'migrate'" class="field">目标节点<NativeSelect v-model="targetNode" required><option value="">请选择 Hyper-V 目标节点</option><option v-for="node in targets" :key="node.id" :value="node.id">{{ node.name }}</option></NativeSelect></label>
      <label v-if="action === 'migrate' || action === 'recreate'" class="field">系统密码<Input v-model="password" type="password" minlength="8" maxlength="128" required autocomplete="new-password" /></label>
      <Feedback :error="error" />
      <div class="dialog-actions">
        <Button variant="outline" :disabled="busy" @click="open = false">
          取消
        </Button><Button type="submit" :disabled="busy">
          {{ busy ? `正在处理 ${results.length} / ${selectedTargets.length}` : '确认执行' }}
        </Button>
      </div>
    </form>
  </Dialog>
</template>
