<script setup>
import { computed, onMounted, ref } from 'vue'

import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import Feedback from './Feedback.vue'
import Badge from './ui/Badge.vue'
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'

const props = defineProps({ api: { type: Object, required: true }, line: { type: Object, required: true } })
const emit = defineEmits(['close'])
const data = ref(null)
const error = ref('')
const loading = ref(false)
const enabled = computed(() => new Set(data.value?.images?.map(i => i.id)))
async function refresh() {
  loading.value = true
  data.value = null
  error.value = ''
  try {
    data.value = await props.api.lineImages(props.line.id)
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    loading.value = false
  }
}
onMounted(refresh)
</script>

<template>
  <Dialog :open="true" wide :title="`${line.name} · 节点镜像`" @update:open="!$event && emit('close')">
    <div class="grid gap-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <p class="text-sm text-muted-foreground" aria-live="polite">
          <template v-if="loading">
            正在读取节点模板…
          </template>
          <template v-else-if="data">
            {{ data.managed ? '新被控' : '轻舟' }} · {{ line.imagePolicy === 'intersection' ? '交集' : '并集' }} · {{ enabled.size }} 个开通镜像
          </template>
        </p>
        <Button variant="outline" size="sm" :disabled="loading" @click="refresh">
          刷新
        </Button>
      </div>
      <Feedback :error="error || data?.error" :empty="!!data && !data.nodes?.length && !data.error" empty-title="没有参与调度的节点" />
      <section v-for="node in data?.nodes" :key="node.nodeId" class="grid gap-2">
        <div class="flex flex-wrap items-baseline gap-2">
          <h3 class="text-sm font-semibold">
            {{ node.name || node.node }}
          </h3>
          <span class="text-xs text-muted-foreground">{{ node.platform === 'hyperv' ? 'Hyper-V' : 'PVE' }} · {{ node.node }} #{{ node.nodeId }} <template v-if="node.hostId"> · 被控 #{{ node.hostId }}</template></span>
        </div>
        <Feedback :error="node.error" />
        <Table v-if="node.images?.length">
          <TableHeader><TableRow><TableHead>系统标识</TableHead><TableHead>模板文件</TableHead><TableHead>财务编号</TableHead><TableHead>开通</TableHead></TableRow></TableHeader>
          <TableBody>
            <TableRow v-for="image in node.images" :key="image.file">
              <TableCell>{{ image.systemId }}<span v-if="image.explicit" class="ml-1 text-xs text-muted-foreground">元数据</span></TableCell>
              <TableCell class="break-all whitespace-normal">
                {{ image.file }}
              </TableCell><TableCell>{{ image.id || '—' }}</TableCell>
              <TableCell>
                <Badge :tone="enabled.has(image.id) ? 'positive' : 'neutral'">
                  {{ image.error || (enabled.has(image.id) ? '可用' : '策略排除') }}
                </Badge>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </section>
    </div>
  </Dialog>
</template>
