<script setup>
import { Download, History, LoaderCircle, Search, Settings, ShieldCheck, Undo2 } from 'lucide-vue-next'
import { computed, inject, onActivated, onDeactivated, ref } from 'vue'

import Feedback from '@/components/Feedback.vue'
import PageHeader from '@/components/PageHeader.vue'
import ReleaseNotes from '@/components/ReleaseNotes.vue'
import SystemUpdateDialog from '@/components/SystemUpdateDialog.vue'
import Button from '@/components/ui/Button.vue'
import { Progress } from '@/components/ui/progress'
import { systemUpdateKey } from '@/composables/useSystemUpdate.js'
import { displayTime } from '@/lib/display.js'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean })
const { status, pending, running, error, canWrite, refresh, refreshIfStale, request } = inject(systemUpdateKey)
const task = computed(() => status.value?.task)
const latest = computed(() => status.value?.latest)
const busy = computed(() => !!pending.value || running.value)
const checking = computed(() => pending.value === 'check' || status.value?.checking)
const dialog = ref(null)
const checkError = ref('')
const success = ref('')
const phases = {
  downloading: '正在下载',
  verifying: '正在校验更新包',
  staging: '正在准备文件',
  restarting: '管理服务正在重启',
  health: '正在检查服务健康状态',
  success: '已完成',
  failed: '失败',
  reverted: '已自动回退',
}
const sources = { github: 'GitHub', cnb: 'CNB', auto: '自动（CNB 优先）', local: '本地备份' }

function sourceName(source) {
  return sources[source] || source || '—'
}

function size(bytes) {
  if (!bytes)
    return '—'
  const unit = Math.min(Math.floor(Math.log2(bytes) / 10), 3)
  return `${Number((bytes / 1024 ** unit).toFixed(2))} ${['B', 'KiB', 'MiB', 'GiB'][unit]}`
}

function open(action, version) {
  checkError.value = success.value = ''
  dialog.value = { action, version }
}

async function check() {
  checkError.value = success.value = ''
  try {
    const result = await request('check', props.api.checkSystemUpdate)
    if (result?.latest && !result.message)
      success.value = result.available ? `发现新版本 ${result.latest.tag}。` : '当前已是最新版本。'
  }
  catch (failure) {
    checkError.value = failure.message
  }
}

onActivated(refreshIfStale)
onDeactivated(() => {
  dialog.value = null
})
</script>

<template>
  <PageHeader :icon="Download" title="系统更新" :busy="pending === 'read' && !running" @refresh="refresh">
    <template v-if="status && canWrite">
      <Button variant="outline" :disabled="busy" @click="open('settings')">
        <Settings />更新设置
      </Button>
      <Button :disabled="busy || checking" @click="check">
        <LoaderCircle v-if="checking" class="animate-spin" /><Search v-else />
        {{ checking ? '正在检查…' : '检查更新' }}
      </Button>
    </template>
  </PageHeader>
  <Feedback :loading="!status && !!pending" :error="error || checkError" :success="success" />
  <div v-if="status" class="grid min-w-0 gap-3 text-sm [overflow-wrap:anywhere]">
    <section class="surface">
      <div class="flex flex-wrap items-center justify-between gap-3 p-4">
        <div class="flex flex-wrap items-center gap-5">
          <div>
            <p class="muted">
              当前版本
            </p>
            <h2 class="text-lg font-semibold">
              {{ status.current }}
            </h2>
          </div>
          <div>
            <p class="muted">
              最新版本
            </p>
            <div class="flex flex-wrap items-center gap-2">
              <strong class="text-lg font-semibold">{{ latest?.tag || '—' }}</strong>
              <span v-if="status.available" class="text-destructive">发现新版本</span>
              <span v-else-if="latest && !status.message" class="text-(--qz-success)">已是最新版本</span>
            </div>
          </div>
        </div>
        <div v-if="canWrite" class="flex flex-wrap gap-2">
          <Button v-if="status.rollback" variant="outline" :disabled="busy || !status.totp_enabled || !!status.blocked" @click="open('rollback', status.rollback)">
            <Undo2 />回滚至 {{ status.rollback }}
          </Button>
          <Button v-if="status.available" :disabled="busy || !status.totp_enabled || !!status.blocked || !latest" @click="open('install', latest.tag)">
            <Download />一键更新
          </Button>
        </div>
      </div>
      <dl class="grid grid-cols-2 gap-4 border-t p-4 sm:grid-cols-3 xl:grid-cols-6">
        <div><dt>系统架构</dt><dd>{{ status.os }} / {{ status.arch }}</dd></div>
        <div><dt>发布通道</dt><dd>{{ status.settings.channel === 'beta' ? 'Beta' : 'Release' }}</dd></div>
        <div><dt>更新源</dt><dd>{{ sourceName(status.settings.source) }}</dd></div>
        <div><dt>发布时间</dt><dd>{{ displayTime(latest?.published_at) }}</dd></div>
        <div><dt>更新包大小</dt><dd>{{ size(latest?.size) }}</dd></div>
        <div><dt>可用下载源</dt><dd>{{ latest?.sources?.map(sourceName).join('、') || '—' }}</dd></div>
      </dl>
      <div class="flex flex-wrap items-center gap-x-5 gap-y-2 border-t px-4 py-3 text-muted-foreground">
        <span>上次检查：{{ status.checked_at ? displayTime(status.checked_at) : '尚未检查' }}</span>
        <span>自动检查：{{ status.settings.auto_check ? '启动时及每 6 小时' : '已关闭' }}</span>
        <span v-if="status.totp_enabled" class="flex items-center gap-1"><ShieldCheck class="size-4" />已绑定身份验证器</span>
        <Button v-else-if="canWrite" variant="outline" size="sm" :disabled="busy" @click="open('settings')">
          <ShieldCheck />绑定身份验证器
        </Button>
      </div>
      <p v-if="status.message" class="px-4 pb-3" role="status">
        {{ status.message }}
      </p>
      <p v-if="status.blocked" class="px-4 pb-3 text-destructive" role="alert">
        {{ status.blocked }}
      </p>
    </section>
    <section v-if="task" class="surface grid gap-2 p-4" role="status">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h2 class="flex flex-wrap items-center gap-2 font-semibold">
          <LoaderCircle v-if="running" class="size-4 animate-spin" />
          {{ task.action === 'rollback' ? '回滚' : '更新' }} {{ task.version }}
          <span v-if="task.source" class="muted font-normal">{{ sourceName(task.source) }}</span>
        </h2>
        <span :class="{ 'text-destructive': task.phase === 'failed' || task.phase === 'reverted' }">
          {{ phases[task.phase] || task.phase }}
          <span v-if="running" class="tabular-nums">{{ task.progress }}%</span>
        </span>
      </div>
      <Progress v-if="running" aria-label="任务进度" :model-value="task.progress" />
      <p v-if="task.error" class="text-destructive">
        {{ task.error }}
      </p>
    </section>
    <div class="grid min-w-0 gap-3 lg:grid-cols-[minmax(0,2fr)_minmax(260px,1fr)]">
      <section class="surface min-w-0 p-4">
        <h2 class="mb-3 font-semibold">
          更新日志
        </h2>
        <ReleaseNotes v-if="latest?.notes" :notes="latest.notes" />
        <p v-else class="muted">
          暂无更新日志
        </p>
      </section>
      <section class="surface p-4">
        <h2 class="mb-3 font-semibold">
          更新源状态
        </h2>
        <ul v-if="status.sources?.length" class="grid gap-3">
          <li v-for="source in status.sources" :key="source.name">
            <div class="flex flex-wrap items-center gap-2">
              <strong class="mr-auto font-medium">{{ sourceName(source.name) }}</strong>
              <span v-if="source.error" class="text-destructive">连接失败</span>
              <span v-else class="text-(--qz-success)">已连接</span>
              <span class="muted tabular-nums">{{ source.latency_ms }} ms</span>
            </div>
            <p v-if="source.error" class="mt-1 text-destructive">
              {{ source.error }}
            </p>
          </li>
        </ul>
        <p v-else class="muted">
          暂无连接记录
        </p>
      </section>
    </div>
    <section class="surface min-w-0 overflow-hidden">
      <h2 class="flex items-center gap-2 p-4 font-semibold">
        <History class="size-4" />更新历史
      </h2>
      <div v-if="status.history?.length" class="table-wrap">
        <table aria-label="更新历史">
          <thead>
            <tr><th>操作</th><th>目标版本</th><th>来源</th><th>操作人</th><th>开始时间</th><th>完成时间</th><th>结果</th></tr>
          </thead>
          <tbody>
            <tr v-for="entry in status.history" :key="entry.started_at">
              <td>{{ entry.action === 'rollback' ? '回滚' : '更新' }}</td>
              <td class="whitespace-nowrap">
                {{ entry.version }}
              </td>
              <td>{{ sourceName(entry.source) }}</td>
              <td>{{ entry.actor || '—' }}</td>
              <td class="whitespace-nowrap">
                {{ displayTime(entry.started_at) }}
              </td>
              <td class="whitespace-nowrap">
                {{ displayTime(entry.finished_at) }}
              </td>
              <td class="min-w-32">
                {{ phases[entry.phase] || entry.phase }}
                <p v-if="entry.error" class="text-sm text-destructive">
                  {{ entry.error }}
                </p>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="muted px-4 pb-4">
        暂无更新记录
      </p>
    </section>
    <SystemUpdateDialog
      v-if="dialog && canWrite" :api="api" v-bind="dialog"
      @saved="success = '更新设置已保存。再次操作时，请使用下一组验证码。'" @close="dialog = null"
    />
  </div>
</template>

<style scoped>
dt {
  color: var(--muted-foreground);
  margin-bottom: 0.25rem;
}
dd {
  font-weight: 500;
}
</style>
