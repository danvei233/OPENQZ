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
</script>

<template>
  <Feedback :loading="loading && !rows.length" :error="error" :empty="!rows.length" empty-title="暂无任务" />
  <div v-if="rows.length" class="table-wrap">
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
          <TableCell v-if="showInstance">
            <Button v-if="linkInstance && instanceName(row) && businessId(row.instanceId)" variant="ghost" size="sm" @click="$emit('openInstance', businessId(row.instanceId), instanceName(row))">
              {{ instanceName(row) }}
            </Button>
            <span v-else>{{ instanceName(row) || '—' }}</span>
          </TableCell>
          <TableCell>{{ taskActionLabels[row.action] || row.action }}</TableCell>
          <TableCell><StateBadge :state="row.state" task /></TableCell>
          <TableCell class="task-message whitespace-normal [overflow-wrap:anywhere]">
            {{ row.message || '—' }}
          </TableCell>
          <TableCell v-if="catalog" class="muted whitespace-nowrap">
            <time :datetime="row.createdAt">{{ displayTime(row.createdAt) }}</time>
          </TableCell>
          <TableCell class="muted whitespace-nowrap">
            <time :datetime="row.updatedAt || row.createdAt">{{ displayTime(row.updatedAt || row.createdAt) }}</time>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </div>
</template>
