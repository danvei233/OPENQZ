<script setup>
import { computed } from 'vue'

import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import { businessId } from '../lib/businessId.mjs'
import { displayTime, taskActionLabels } from '../lib/display.js'
import Feedback from './Feedback.vue'
import StateBadge from './StateBadge.vue'
import Button from './ui/Button.vue'

const props = defineProps({ rows: { type: Array, required: true }, showInstance: Boolean, linkInstance: { type: Boolean, default: true }, catalog: Boolean, instances: { type: Array, default: () => [] }, loading: Boolean, error: String })
defineEmits(['openInstance'])
const names = computed(() => new Map(props.instances.map(item => [businessId(item.id), item.name])))
const instanceName = row => names.value.get(businessId(row.instanceId)) || row.instanceName || ''
function duration(row) {
  const active = ['pending', 'running', 'queued', 'unknown'].includes(row.state)
  const end = active ? Date.now() : Date.parse(row.updatedAt)
  const seconds = Math.floor((end - Date.parse(row.createdAt)) / 1000)
  if (!Number.isFinite(seconds) || seconds < 0)
    return ''
  const minutes = Math.floor(seconds / 60)
  return `${active ? '已等待' : '耗时'} ${minutes}分${String(seconds % 60).padStart(2, '0')}秒`
}
</script>

<template>
  <Feedback :loading="loading && !rows.length" :error="error" :empty="!rows.length" empty-title="暂无任务" />
  <div v-if="rows.length" class="table-wrap" :class="{ 'task-catalog': catalog }">
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead scope="col">
            {{ catalog ? 'ID' : '任务 ID' }}
          </TableHead><TableHead v-if="showInstance" scope="col">
            {{ catalog ? '云主机' : '实例' }}
          </TableHead><TableHead scope="col">
            {{ catalog ? '命令' : '操作' }}
          </TableHead><TableHead scope="col">
            状态
          </TableHead><TableHead scope="col">
            {{ catalog ? '备注' : '反馈' }}
          </TableHead><TableHead v-if="catalog" scope="col">
            提交时间
          </TableHead><TableHead scope="col">
            更新时间
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        <TableRow v-for="row in rows" :key="row.id">
          <TableCell class="identifier">
            {{ row.id }}
          </TableCell>
          <TableCell v-if="showInstance" class="task-name">
            <Button v-if="linkInstance && instanceName(row) && businessId(row.instanceId)" variant="ghost" size="sm" @click="$emit('openInstance', businessId(row.instanceId), instanceName(row))">
              {{ instanceName(row) }}
            </Button>
            <span v-else>{{ instanceName(row) || '—' }}</span>
          </TableCell>
          <TableCell>{{ taskActionLabels[row.action] || row.action }}</TableCell>
          <TableCell class="task-status">
            <StateBadge :state="row.state" task />
            <small v-if="catalog" class="muted block tabular-nums">{{ duration(row) }}</small>
          </TableCell>
          <TableCell class="task-message whitespace-normal [overflow-wrap:anywhere]">
            {{ row.message || '—' }}
          </TableCell>
          <TableCell v-if="catalog" class="task-created muted whitespace-nowrap">
            <time :datetime="row.createdAt">{{ displayTime(row.createdAt) }}</time>
          </TableCell>
          <TableCell class="task-updated muted whitespace-nowrap">
            <time :datetime="row.updatedAt || row.createdAt">{{ displayTime(row.updatedAt || row.createdAt) }}</time>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </div>
</template>

<style scoped>
.task-message {
  min-width: 16rem;
}
@media (max-width: 720px) {
  .task-catalog :deep(table),
  .task-catalog :deep(tbody) {
    display: block;
  }
  .task-catalog :deep(thead) {
    position: absolute;
    clip-path: inset(100%);
    width: 1px;
    height: 1px;
    overflow: hidden;
  }
  .task-catalog :deep(tbody tr) {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: center;
    gap: 0.4rem 0.75rem;
    padding: 0.875rem;
    border-top: 1px solid var(--border);
  }
  .task-catalog :deep(td) {
    height: auto;
    padding: 0;
    border: 0;
  }
  .task-name {
    grid-row: 2;
    grid-column: 1 / -1;
    overflow-wrap: anywhere;
    white-space: normal;
  }
  .task-name :deep(button) {
    max-width: 100%;
    height: auto;
    white-space: normal;
    padding: 0;
  }
  .task-catalog .task-message,
  .task-created,
  .task-updated {
    grid-column: 1 / -1;
    min-width: 0;
    max-width: none;
  }
  .task-status {
    text-align: right;
  }
  .task-created::before {
    content: '提交：';
  }
  .task-updated::before {
    content: '更新：';
  }
}
</style>
