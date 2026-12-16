<script setup>
import { Boxes, CalendarClock, LayoutDashboard, ListChecks, Server } from 'lucide-vue-next'
import { computed, onActivated, onMounted, ref } from 'vue'

import { Card, CardHeader, CardTitle } from '@/components/ui/card'

import PageHeader from '../components/PageHeader.vue'
import TaskTable from '../components/TaskTable.vue'
import Button from '../components/ui/Button.vue'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean })
defineEmits(['openInstance', 'openSection'])

const loading = ref(false)
const error = ref('')
const permissions = ref([])
const data = ref({ instances: [], nodes: [], tasks: [] })
const failed = ref([])
const failedKeys = ref([])

const can = permission => permissions.value.includes(permission)
const stats = computed(() => {
  const instances = data.value.instances
  const today = new Date()
  today.setHours(0, 0, 0, 0)
  const tomorrow = new Date(today)
  tomorrow.setDate(tomorrow.getDate() + 1)
  const now = Date.now()
  const inThreeDays = now + 3 * 86400000
  const createdToday = new Set(data.value.tasks.filter(task => task.action === 'create' && task.state === 'succeeded'
    && Date.parse(task.updatedAt || task.createdAt) >= +today && Date.parse(task.updatedAt || task.createdAt) < +tomorrow).map(task => task.instanceId))
  return [
    { key: 'tasks', permission: 'tasks.read', title: '今日开通云主机数', value: createdToday.size, icon: ListChecks },
    { key: 'instances', permission: 'instances.read', title: '总云主机数', value: instances.length, icon: Boxes },
    { key: 'instances', permission: 'instances.read', title: '三天内到期云主机数', value: instances.filter(item => Date.parse(item.expiresAt) > now && Date.parse(item.expiresAt) <= inThreeDays).length, icon: CalendarClock },
    { key: 'nodes', permission: 'nodes.read', title: '节点数', value: data.value.nodes.length, icon: Server },
  ].filter(item => can(item.permission))
})
const recentTasks = computed(() => [...data.value.tasks].sort((a, b) => new Date(b.updatedAt || b.createdAt) - new Date(a.updatedAt || a.createdAt)).slice(0, 8))

async function refresh() {
  if (loading.value)
    return
  loading.value = true
  error.value = ''
  failed.value = []
  failedKeys.value = []
  try {
    const me = await props.api.me()
    permissions.value = me.effectivePermissions || []
    const sources = [
      { key: 'instances', permission: 'instances.read', load: props.api.instances, label: '云主机' },
      { key: 'nodes', permission: 'nodes.read', load: props.api.nodes, label: '节点' },
      { key: 'tasks', permission: 'tasks.read', load: props.api.tasks, label: '任务' },
    ].filter(source => can(source.permission))
    const results = await Promise.allSettled(sources.map(source => source.load()))
    for (const [index, result] of results.entries()) {
      const source = sources[index]
      if (result.status === 'fulfilled') {
        data.value[source.key] = result.value || []
      }
      else {
        failed.value.push(source.label)
        failedKeys.value.push(source.key)
      }
    }
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    loading.value = false
  }
}

onMounted(() => {
  if (props.active)
    refresh()
})
onActivated(() => {
  if (props.active)
    refresh()
})
</script>

<template>
  <PageHeader :icon="LayoutDashboard" label="工作台" title="控制台" :busy="loading" @refresh="refresh" />
  <p v-if="error" class="notice notice-error" role="alert">
    {{ error }}
  </p>
  <p v-if="failed.length" class="notice notice-error" role="alert">
    {{ failed.join('、') }}数据加载失败，请刷新重试。
  </p>
  <div v-if="stats.length" class="stats-grid">
    <Card v-for="stat in stats" :key="stat.title" class="gap-0 py-0 shadow-none">
      <button type="button" class="stat w-full rounded-xl text-left outline-offset-[-3px] focus-visible:outline-2" @click="$emit('openSection', stat.key)">
        <div class="flex items-center gap-2.5 text-sm text-muted-foreground">
          <span class="stat-icon"><component :is="stat.icon" /></span>{{ stat.title }}
        </div>
        <div class="stat-number">
          {{ failedKeys.includes(stat.key) || (loading && !stat.value) ? '—' : stat.value }}
        </div>
      </button>
    </Card>
  </div>
  <p v-else-if="!loading && !error" class="muted">
    当前账号暂无资源查看权限。
  </p>
  <Card v-if="can('tasks.read')" class="gap-0 overflow-hidden py-0 shadow-none">
    <CardHeader class="surface-header">
      <CardTitle class="text-sm">
        最近任务
      </CardTitle>
      <Button variant="outline" @click="$emit('openSection', 'tasks')">
        全部任务
      </Button>
    </CardHeader>
    <TaskTable :rows="recentTasks" :instances="data.instances" :loading="loading" :show-instance="can('instances.read')" @open-instance="(...args) => $emit('openInstance', ...args)" />
  </Card>
</template>
