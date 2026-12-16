<script setup>
import { Activity } from 'lucide-vue-next'
import { computed, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import Button from '../components/ui/Button.vue'

const props = defineProps({
  api: { type: Object, required: true },
  nodeId: { type: [String, Number], required: true },
  title: { type: String, required: true },
  network: Boolean,
})
const result = ref(null)
const busy = ref(false)
const error = ref('')
const page = ref(1)
const pageSize = ref(10)
const networkItems = computed(() => result.value?.items || [])
const pageCount = computed(() => Math.max(1, Math.ceil(networkItems.value.length / pageSize.value)))
const pageItems = computed(() => networkItems.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
let refreshTimer

async function refresh() {
  if (busy.value)
    return
  busy.value = true
  error.value = ''
  try {
    result.value = props.network ? await props.api.nodeNetworkMonitor(props.nodeId) : await props.api.nodeMonitor(props.nodeId)
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    busy.value = false
  }
}

function start() {
  if (refreshTimer !== undefined)
    return
  refresh()
  refreshTimer = window.setInterval(refresh, 10_000)
}

function stop() {
  window.clearInterval(refreshTimer)
  refreshTimer = undefined
}

function metric(value, unit = '') {
  return value === null || value === undefined || value === '' ? '—' : `${value}${unit}`
}

watch(pageSize, () => {
  page.value = 1
})
watch(pageCount, (count) => {
  page.value = Math.min(page.value, count)
})
onMounted(start)
onActivated(start)
onDeactivated(stop)
onUnmounted(stop)
</script>

<template>
  <PageHeader :icon="Activity" :title="title" :busy="busy" @refresh="refresh" />
  <section class="surface">
    <Feedback :error="error" :loading="busy && !result" />
    <template v-if="network && result">
      <p v-if="!result.supported" class="muted px-5 py-4">
        此节点暂未提供网络监控数据。
      </p>
      <template v-else>
        <div class="table-wrap">
          <Table>
            <TableHeader><TableRow><TableHead>云主机实例</TableHead><TableHead>上行带宽</TableHead><TableHead>下行带宽</TableHead></TableRow></TableHeader>
            <TableBody>
              <TableRow v-for="(item, index) in pageItems" :key="`${item.instanceName}-${index}`">
                <TableCell>{{ item.instanceName }}</TableCell><TableCell>{{ metric(item.outboundKBps, ' KB/s') }}</TableCell><TableCell>{{ metric(item.inboundKBps, ' KB/s') }}</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </div>
        <Feedback :empty="!networkItems.length" empty-title="暂无云主机网络速率数据" />
        <nav v-if="networkItems.length" aria-label="云主机监控列表分页" class="flex flex-wrap items-center justify-between gap-3 border-t p-4">
          <span class="text-sm text-muted-foreground">共 {{ networkItems.length }} 项 · 第 {{ page }} / {{ pageCount }} 页</span>
          <div class="flex flex-wrap items-center gap-2">
            <NativeSelect v-model.number="pageSize" aria-label="每页数量">
              <option v-for="size in [10, 20, 30, 50]" :key="size" :value="size">
                {{ size }} 条 / 页
              </option>
            </NativeSelect>
            <Button variant="outline" :disabled="page <= 1" @click="page--">
              上一页
            </Button>
            <Button variant="outline" :disabled="page >= pageCount" @click="page++">
              下一页
            </Button>
          </div>
        </nav>
      </template>
    </template>
    <div v-else-if="result" class="space-y-4 p-5">
      <dl class="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
        <div class="space-y-1 rounded-md border p-3">
          <dt class="muted">
            CPU 使用率
          </dt><dd class="text-lg font-semibold">
            {{ metric(result.cpuUsage, '%') }}
          </dd>
        </div>
        <div class="space-y-1 rounded-md border p-3">
          <dt class="muted">
            内存使用率
          </dt><dd class="text-lg font-semibold">
            {{ metric(result.memUsage, '%') }}
          </dd>
        </div>
        <div class="space-y-1 rounded-md border p-3">
          <dt class="muted">
            内存总量
          </dt><dd class="text-lg font-semibold">
            {{ metric(result.memory, ` ${result.memoryUnit || ''}`) }}
          </dd>
        </div>
        <div class="space-y-1 rounded-md border p-3">
          <dt class="muted">
            可用内存
          </dt><dd class="text-lg font-semibold">
            {{ metric(result.freeMemory, ` ${result.memoryUnit || ''}`) }}
          </dd>
        </div>
        <div v-if="result.ksm != null" class="space-y-1 rounded-md border p-3">
          <dt class="muted">
            KSM 共享
          </dt><dd class="text-lg font-semibold">
            {{ metric(result.ksm, ' GB') }}
          </dd>
        </div>
      </dl>
      <h2 class="font-semibold">
        存储空间
      </h2>
      <div v-if="result.space?.length" class="table-wrap">
        <Table>
          <TableHeader><TableRow><TableHead>名称</TableHead><TableHead>总量</TableHead><TableHead>可用空间</TableHead></TableRow></TableHeader>
          <TableBody>
            <TableRow v-for="(space, index) in result.space" :key="`${space.name}-${index}`">
              <TableCell>{{ space.name }}</TableCell><TableCell>{{ metric(space.size, ' GB') }}</TableCell><TableCell>{{ metric(space.freeSpace, ' GB') }}</TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <p v-else class="muted">
        暂无存储空间数据
      </p>
    </div>
  </section>
</template>
