<script setup>
import { Search } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'

import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import { displayTime } from '../lib/display.js'
import { useCollection } from '../lib/useCollection.js'
import Feedback from './Feedback.vue'
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'
import Input from './ui/Input.vue'

const props = defineProps({
  active: Boolean,
  canWrite: Boolean,
  canManage: { type: Function, required: true },
  title: { type: String, required: true },
  identity: { type: [String, Function], required: true },
  name: { type: String, required: true },
  detail: { type: String, required: true },
  nameLabel: { type: String, default: '名称' },
  detailLabel: { type: String, default: '说明' },
  loadRows: { type: Function, required: true },
  restoreRow: { type: Function, required: true },
  purgeRow: { type: Function, required: true },
  refreshLive: { type: Function, required: true },
})

const { rows, loading, error, refresh } = useCollection(() => props.loadRows(), () => props.active)
const query = ref('')
const ids = ref([])
const confirmationOpen = ref(false)
const targets = ref([])
const action = ref('restore')
const working = ref(false)
const results = ref([])
const busy = computed(() => loading.value || working.value)
const actionLabel = computed(() => action.value === 'purge' ? '彻底清除' : '恢复')
const idOf = row => typeof props.identity === 'function' ? props.identity(row) : row[props.identity]
const nameOf = row => row[props.name]
const detailOf = row => row[props.detail]
const eligible = row => row && props.canWrite && props.canManage(row)
const filtered = computed(() => rows.value.filter(row => `${nameOf(row)} ${detailOf(row) || ''}`.toLowerCase().includes(query.value.trim().toLowerCase())))
const hasIds = computed(() => rows.value.some(row => row.id != null))
const allowedIds = computed(() => filtered.value.filter(eligible).map(idOf))
const selection = computed(() => allowedIds.value.filter(id => ids.value.includes(id)))
const allSelected = computed(() => selection.value.length > 0 && selection.value.length === allowedIds.value.length)

watch(allowedIds, (visible) => {
  const allowed = new Set(visible)
  ids.value = ids.value.filter(id => allowed.has(id))
})

function selectAll(checked) {
  if (!busy.value)
    ids.value = checked ? [...allowedIds.value] : []
}

function confirm(operation, chosenIds) {
  if (!props.active || !props.canWrite || busy.value)
    return
  targets.value = rows.value.filter(row => chosenIds.includes(idOf(row)) && eligible(row))
  if (targets.value.length) {
    action.value = operation
    confirmationOpen.value = true
  }
}

async function apply() {
  if (!confirmationOpen.value || !props.active || !props.canWrite || busy.value)
    return
  working.value = true
  results.value = []
  const purge = action.value === 'purge'
  const perform = purge ? props.purgeRow : props.restoreRow
  try {
    for (const target of targets.value) {
      const id = idOf(target)
      const label = nameOf(target)
      if (!eligible(rows.value.find(row => idOf(row) === id))) {
        results.value.push({ id, label, message: '已跳过：当前条目已移出可操作范围', failed: true })
        continue
      }
      try {
        await perform(id)
        results.value.push({ id, label, message: purge ? '已彻底清除' : '已恢复' })
      }
      catch (failure) {
        results.value.push({ id, label, message: `${actionLabel.value}失败：${failure?.message || '请求失败'}`, failed: true })
      }
    }
    ids.value = []
    confirmationOpen.value = false
    await Promise.all([refresh(), props.refreshLive()])
  }
  finally {
    working.value = false
  }
}

defineExpose({ busy, refresh })
</script>

<template>
  <section class="surface" :aria-label="title">
    <div class="surface-header">
      <div><h2>{{ title }}</h2><p>共 {{ rows.length }} 项</p></div>
      <div class="flex flex-wrap items-center gap-3">
        <label class="search"><Search /><Input v-model="query" placeholder="搜索回收站" aria-label="搜索回收站" /></label>
        <span v-if="selection.length" class="muted text-sm">已选 {{ selection.length }} 项</span>
        <template v-if="canWrite">
          <Button variant="outline" :disabled="!selection.length || busy" @click="confirm('restore', selection)">
            批量恢复
          </Button>
          <Button variant="outline" :disabled="!selection.length || busy" @click="confirm('purge', selection)">
            批量彻底清除
          </Button>
        </template>
      </div>
    </div>
    <Feedback :loading="loading && !rows.length" :error="error" :empty="!filtered.length" :empty-title="rows.length ? '没有匹配的条目' : '回收站为空'" />
    <div v-if="results.length && !confirmationOpen" class="space-y-2 px-5 py-4 text-sm" role="status">
      <p class="font-semibold">
        回收站操作结果
      </p>
      <ul class="space-y-1" aria-label="回收站操作结果">
        <li v-for="result in results" :key="result.id" :class="result.failed ? 'text-destructive' : 'text-muted-foreground'">
          {{ result.label }} · {{ result.message }}
        </li>
      </ul>
    </div>
    <div v-if="filtered.length" class="table-wrap">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead v-if="canWrite" class="w-12">
              <input type="checkbox" aria-label="选择当前回收站列表" :checked="allSelected" :indeterminate="selection.length > 0 && !allSelected" :disabled="!allowedIds.length || busy" @change="selectAll($event.target.checked)">
            </TableHead>
            <TableHead v-if="hasIds">
              ID
            </TableHead>
            <TableHead>{{ nameLabel }}</TableHead>
            <TableHead>{{ detailLabel }}</TableHead>
            <TableHead>创建时间</TableHead>
            <TableHead>更新时间</TableHead>
            <TableHead>删除时间</TableHead>
            <TableHead v-if="canWrite" pinned-action>
              操作
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="row in filtered" :key="idOf(row)">
            <TableCell v-if="canWrite">
              <input v-model="ids" type="checkbox" :aria-label="`选择 ${nameOf(row)}`" :value="idOf(row)" :disabled="!eligible(row) || busy">
            </TableCell>
            <TableCell v-if="hasIds">
              {{ row.id ?? '—' }}
            </TableCell>
            <TableCell>{{ nameOf(row) }}</TableCell>
            <TableCell>{{ detailOf(row) || '—' }}</TableCell>
            <TableCell>{{ displayTime(row.createdAt) }}</TableCell>
            <TableCell>{{ displayTime(row.updatedAt) }}</TableCell>
            <TableCell>{{ displayTime(row.archivedAt) }}</TableCell>
            <TableCell v-if="canWrite" pinned-action>
              <div v-if="eligible(row)" class="flex gap-2">
                <Button variant="outline" size="sm" :disabled="busy" @click="confirm('restore', [idOf(row)])">
                  恢复
                </Button>
                <Button variant="destructive" size="sm" :disabled="busy" @click="confirm('purge', [idOf(row)])">
                  彻底清除
                </Button>
              </div>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
    <Dialog v-if="active && canWrite" v-model:open="confirmationOpen" :title="`${actionLabel}回收站条目`" :description="action === 'purge' ? '彻底清除后，数据将永久删除。请核对以下条目。' : '以下条目将移回正常列表。'" :busy="working">
      <ul class="max-h-48 list-disc space-y-1 overflow-auto pl-5 text-sm" aria-label="待处理条目">
        <li v-for="row in targets" :key="idOf(row)">
          {{ nameOf(row) }}
        </li>
      </ul>
      <div class="dialog-actions">
        <Button variant="outline" :disabled="working" @click="confirmationOpen = false">
          取消
        </Button>
        <Button :variant="action === 'purge' ? 'destructive' : 'default'" :disabled="busy" @click="apply">
          {{ working ? `正在处理 ${results.length} / ${targets.length}` : `确认${actionLabel}` }}
        </Button>
      </div>
    </Dialog>
  </section>
</template>
