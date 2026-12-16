<script setup>
import { ListChecks } from 'lucide-vue-next'
import { computed, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'

import CatalogTools from '../components/CatalogTools.vue'
import PageHeader from '../components/PageHeader.vue'
import TaskTable from '../components/TaskTable.vue'
import Input from '../components/ui/Input.vue'
import { businessId } from '../lib/businessId.mjs'
import { taskStateLabels } from '../lib/display.js'
import { useCollection } from '../lib/useCollection.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean, permissions: { type: Array, default: () => [] } })
defineEmits(['openInstance'])
const canListInstances = computed(() => props.permissions.includes('instances.read'))
const { rows, loading, error, refresh } = useCollection(props.api.tasks, () => props.active)
const { rows: instances } = useCollection(props.api.instances, () => props.active && canListInstances.value)
const visible = ref(true)
const pending = computed(() => rows.value.some(row => ['pending', 'unknown', 'running', 'queued'].includes(row.state)))
function visibility() { visible.value = !document.hidden }
onMounted(() => {
  visibility()
  document.addEventListener('visibilitychange', visibility)
})
onUnmounted(() => document.removeEventListener('visibilitychange', visibility))
const activated = ref(true)
onActivated(() => { activated.value = true })
onDeactivated(() => { activated.value = false })
watch(() => props.active && activated.value && visible.value && pending.value, (watching, _, onCleanup) => {
  if (!watching)
    return
  const timer = setInterval(refresh, 5000)
  onCleanup(() => clearInterval(timer))
})
const selected = ref('')
const query = ref('')
const from = ref('')
const to = ref('')
const instanceNames = computed(() => new Map(instances.value.map(instance => [businessId(instance.id), instance.name])))
const shown = computed(() => rows.value.filter((row) => {
  const created = row.createdAt ? new Date(row.createdAt).getTime() : NaN
  return (!selected.value || row.state === selected.value)
    && (!query.value.trim() || (instanceNames.value.get(businessId(row.instanceId)) || row.instanceName || '').toLowerCase().includes(query.value.trim().toLowerCase()))
    && (!from.value || created >= new Date(`${from.value}T00:00:00`).getTime())
    && (!to.value || created <= new Date(`${to.value}T23:59:59.999`).getTime())
}))
function reset() {
  query.value = ''
  selected.value = ''
  from.value = ''
  to.value = ''
}
</script>

<template>
  <PageHeader :icon="ListChecks" label="操作记录" title="任务中心" :busy="loading" @refresh="refresh" />
  <section class="surface">
    <CatalogTools :busy="loading" @search="refresh" @reset="reset">
      <Input v-model="query" placeholder="主机名称" aria-label="搜索任务主机" />
      <NativeSelect v-model="selected" class="filter-select" aria-label="筛选任务状态">
        <option value="">
          全部状态
        </option><option v-for="(label, state) in taskStateLabels" :key="state" :value="state">
          {{ label }}
        </option>
      </NativeSelect>
      <label class="field">提交日期从<Input v-model="from" type="date" aria-label="任务起始日期" /></label>
      <label class="field">提交日期至<Input v-model="to" type="date" :min="from" aria-label="任务截止日期" /></label>
    </CatalogTools>
    <TaskTable :rows="shown" :instances="instances" :error="error" :loading="loading" show-instance :link-instance="canListInstances" catalog @open-instance="(...args) => $emit('openInstance', ...args)" />
  </section>
</template>
