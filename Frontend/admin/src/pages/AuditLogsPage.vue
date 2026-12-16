<script setup>
import { ClipboardList, Trash2 } from 'lucide-vue-next'
import { computed, ref, watch } from 'vue'

import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import CatalogTools from '../components/CatalogTools.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import Button from '../components/ui/Button.vue'
import Input from '../components/ui/Input.vue'
import { displayTime } from '../lib/display.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean, permissions: { type: Array, default: () => [] } })
const canClear = computed(() => props.permissions.includes('audit-logs.write'))
const rows = ref([])
const offset = ref(0)
const loading = ref(false)
const error = ref('')
const success = ref('')
const clearOpen = ref(false)
const clearing = ref(false)
const actor = ref('')
const appliedActor = ref('')

async function refresh() {
  if (loading.value)
    return
  loading.value = true
  error.value = ''
  try {
    rows.value = await props.api.auditLogs(offset.value, appliedActor.value)
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    loading.value = false
  }
}

async function changePage(value) {
  offset.value = Math.max(0, value)
  await refresh()
}

async function search() {
  appliedActor.value = actor.value.trim()
  offset.value = 0
  await refresh()
}

function reset() {
  actor.value = ''
  return search()
}

async function clearLogs() {
  if (!canClear.value || clearing.value)
    return
  clearing.value = true
  error.value = ''
  success.value = ''
  try {
    await props.api.clearAuditLogs()
    offset.value = 0
    await refresh()
    success.value = '操作日志已清空。'
    clearOpen.value = false
  }
  catch (failure) {
    error.value = failure.message
  }
  finally { clearing.value = false }
}

watch(() => props.active, (active) => {
  if (active)
    refresh()
}, { immediate: true })
</script>

<template>
  <PageHeader :icon="ClipboardList" title="操作日志" :busy="loading" @refresh="refresh" />
  <section class="surface">
    <CatalogTools :busy="loading" @search="search" @reset="reset">
      <Input v-model="actor" placeholder="管理员账号" aria-label="管理员账号" />
      <template #actions>
        <Button v-if="canClear" variant="outline" :disabled="loading" @click="error = ''; clearOpen = true">
          <Trash2 />清空日志
        </Button>
      </template>
    </CatalogTools>
    <Feedback :loading="loading && !rows.length" :error="error" :success="success" :empty="!loading && !rows.length" empty-title="暂无操作记录" />
    <div v-if="rows.length" class="table-wrap">
      <Table>
        <TableHeader><TableRow><TableHead>ID</TableHead><TableHead>管理员</TableHead><TableHead>操作页面</TableHead><TableHead>操作 IP</TableHead><TableHead>结果</TableHead><TableHead>User-Agent</TableHead><TableHead>创建时间</TableHead></TableRow></TableHeader>
        <TableBody>
          <TableRow v-for="row in rows" :key="row.id">
            <TableCell class="identifier">
              {{ row.id }}
            </TableCell>
            <TableCell>{{ row.actor }}</TableCell>
            <TableCell>{{ row.method }} {{ row.path }}</TableCell>
            <TableCell>{{ row.ip }}</TableCell>
            <TableCell>{{ row.status }}</TableCell>
            <TableCell>{{ row.userAgent }}</TableCell>
            <TableCell class="whitespace-nowrap">
              {{ displayTime(row.createdAt) }}
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>
    <div class="flex items-center justify-end gap-2 p-4">
      <span>第 {{ Math.floor(offset / 100) + 1 }} 页</span>
      <Button variant="outline" :disabled="loading || offset === 0" @click="changePage(offset - 100)">
        上一页
      </Button>
      <Button variant="outline" :disabled="loading || rows.length < 100" @click="changePage(offset + 100)">
        下一页
      </Button>
    </div>
  </section>
  <ConfirmDialog v-if="canClear" v-model:open="clearOpen" title="清空操作日志" description="清空后将保留一条本次清空的操作记录。" confirm-text="确认清空" :busy="clearing" :error="error" @confirm="clearLogs" />
</template>
