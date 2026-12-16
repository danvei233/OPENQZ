<script setup>
import { CheckCircle2, KeyRound, Pencil, Send, ShieldCheck } from 'lucide-vue-next'
import { computed, onActivated, onDeactivated, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { NativeSelect } from '@/components/ui/native-select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import Badge from '../components/ui/Badge.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import Input from '../components/ui/Input.vue'
import { displayTime } from '../lib/display.js'

const props = defineProps({ api: { type: Object, required: true }, permissions: { type: Array, required: true }, active: Boolean })
const router = useRouter()
const route = useRoute()
const canWrite = computed(() => props.permissions.includes('nodes.write'))
const info = ref(null)
const rows = ref([])
const dialog = ref('')
const form = ref({})
const target = ref(null)
const busy = ref(false)
const loading = ref(false)
const error = ref('')
const notice = ref('')
const names = { cloudflare: 'Cloudflare', tencentcloud: '腾讯云 DNSPod', alidns: '阿里云 DNS', huaweicloud: '华为云 DNS' }
const states = { pending: '待配置', running: '检查中', queued: '排队中', failed: '失败', active: '已安装', paused: '已暂停', invalid: '配置异常', offline: '离线', waiting: '等待检查' }
const installed = computed(() => rows.value.filter(row => row.status.state === 'active').length)
const keys = computed(() => info.value?.providers[form.value.dns] || [])
function saved(key) {
  return form.value.dns === info.value.dns && info.value.configured?.[key]
}
let timer
let active = false
function stop() {
  active = false
  clearTimeout(timer)
}
onDeactivated(stop)
onUnmounted(stop)
onActivated(() => {
  active = true
  refresh()
})
function selectedHost() {
  if (route.name !== 'certificates' || !route.query.host || !canWrite.value || dialog.value || !info.value)
    return
  const row = rows.value.find(r => String(r.id) === route.query.host)
  if (row)
    edit(row)
  router.replace({ name: 'certificates', query: {} })
}
watch(() => route.query.host, selectedHost)
async function refresh() {
  if (loading.value || dialog.value)
    return
  clearTimeout(timer)
  loading.value = true
  error.value = ''
  try {
    const [data, hosts] = await Promise.all([props.api.certificates(), props.api.managedHosts()])
    info.value = data
    rows.value = hosts.map(host => ({ ...host, binding: data.hosts[host.id], status: data.status[host.id] || {} }))
    selectedHost()
  }
  catch (e) { error.value = e.message }
  finally {
    loading.value = false
    if (active && !dialog.value)
      timer = setTimeout(refresh, rows.value.some(r => ['queued', 'running'].includes(r.status.state)) ? 3000 : 30000)
  }
}
function edit(row) {
  clearTimeout(timer)
  notice.value = error.value = ''
  target.value = row
  const revision = info.value.revision
  form.value = row
    ? { domain: row.binding?.domain || '', port: row.binding?.port || 8108, paused: Boolean(row.binding?.paused), revision }
    : { email: info.value.email, dns: info.value.dns || 'cloudflare', environment: {}, revision }
  dialog.value = row ? 'node' : 'issuer'
}
function close() {
  form.value = {}
  dialog.value = ''
  refresh()
}
async function submit(row) {
  if (busy.value)
    return
  busy.value = true
  error.value = notice.value = ''
  try {
    if (row) {
      await props.api.distributeCertificate(row.id, info.value.revision)
      notice.value = `${row.name} 已提交检查，有效证书将直接复用。`
    }
    else if (target.value) {
      await props.api.saveCertificate(target.value.id, { ...form.value, port: Number(form.value.port) })
      notice.value = '节点配置已保存。'
    }
    else {
      await props.api.saveIssuer(form.value)
      notice.value = '签发设置已保存，主控将自动检查已启用的节点。'
    }
    close()
  }
  catch (e) { error.value = e.message }
  finally { busy.value = false }
}
</script>

<template>
  <PageHeader :icon="ShieldCheck" title="HTTPS 证书" :busy="loading || busy" @refresh="refresh">
    <Button v-if="info?.canConfigure && canWrite" @click="edit(null)">
      <KeyRound />签发设置
    </Button>
  </PageHeader>
  <Feedback :error="dialog ? '' : error" :success="notice" />
  <template v-if="info">
    <section class="surface grid gap-4 p-5 sm:grid-cols-3">
      <div>
        <p class="text-sm text-muted-foreground">
          自动签发 · DNS 验证
        </p><strong class="mt-2 block text-lg">{{ info.ready ? names[info.dns] || info.dns : '待配置签发服务' }}</strong>
      </div>
      <div>
        <p class="text-sm text-muted-foreground">
          已安装 / 宿主机
        </p><strong class="mt-2 block text-lg tabular-nums">{{ installed }} / {{ rows.length }}</strong>
      </div>
      <div>
        <p class="text-sm text-muted-foreground">
          自动续签
        </p><strong class="mt-2 block text-lg">到期前 30 天</strong>
      </div>
    </section>
    <section class="surface">
      <div class="border-b p-4">
        <h2 class="text-base font-semibold">
          被控证书分发
        </h2>
        <p class="mt-1 text-sm text-muted-foreground">
          {{ info.ready ? '主控按分钟检查。节点生成私钥，主控签发后将证书链发回对应节点。' : '请先在签发设置填写邮箱和 DNS 验证资料。配置完成前，远程连接继续通过主控中转。' }}
        </p>
      </div>
      <div class="table-wrap">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>宿主机</TableHead><TableHead>直连域名与端口</TableHead><TableHead>分发状态</TableHead><TableHead>到期时间</TableHead><TableHead v-if="canWrite" pinned-action>
                操作
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="row in rows" :key="row.id">
              <TableCell>
                <strong>{{ row.name }}</strong><div class="mt-1 text-xs text-muted-foreground">
                  {{ row.platform === 'hyperv' ? 'Hyper-V' : 'PVE' }} · {{ row.online ? '在线' : '离线' }}
                </div>
              </TableCell>
              <TableCell class="font-mono">
                {{ row.binding ? `${row.binding.domain}:${row.binding.port}` : '—' }}
              </TableCell>
              <TableCell>
                <Badge :tone="row.status.state === 'active' ? 'positive' : row.status.state === 'failed' ? 'negative' : 'neutral'">
                  {{ states[row.status.state] || '待绑定' }}
                </Badge>
                <div class="mt-1 max-w-72 whitespace-normal text-xs text-muted-foreground">
                  {{ row.status.message }}
                </div>
              </TableCell>
              <TableCell>
                {{ row.status.expiresAt ? displayTime(row.status.expiresAt) : '—' }}<div v-if="row.status.checkedAt" class="mt-1 text-xs text-muted-foreground">
                  检查于 {{ displayTime(row.status.checkedAt) }}
                </div>
              </TableCell>
              <TableCell v-if="canWrite" pinned-action>
                <div class="flex gap-2">
                  <Button size="sm" variant="outline" :disabled="busy" @click="edit(row)">
                    <Pencil />配置
                  </Button>
                  <Button size="sm" :disabled="busy || !info.ready || !row.online || !row.binding || row.binding.paused || ['running', 'queued', 'invalid'].includes(row.status.state)" @click="submit(row)">
                    <Send />立即分发
                  </Button>
                </div>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <Feedback :empty="!rows.length" empty-title="暂无已配对宿主机" />
    </section>
  </template>
  <Dialog v-if="dialog" :open="!!dialog" :title="dialog === 'node' ? `${target.name} · HTTPS 证书` : '证书签发设置'" :busy="busy" @update:open="!$event && close()">
    <form class="dialog-form" @submit.prevent="submit()">
      <template v-if="dialog === 'node'">
        <label class="field">直连域名<Input v-model="form.domain" required maxlength="120" placeholder="node.example.com" /></label>
        <label class="field">HTTPS 端口（8000–8111）<Input v-model="form.port" type="number" min="8000" max="8111" required /></label>
        <div class="rounded-lg bg-muted p-3 text-sm leading-6">
          <p v-if="form.domain && form.port" class="break-all font-mono">
            wss://{{ form.domain.trim() }}:{{ form.port }}/remote
          </p>
          <p class="text-muted-foreground">
            每台宿主机使用独立域名，解析到公网入口。在 iKuai 将此 TCP 端口转发到宿主机的相同端口。
          </p>
        </div>
        <label class="flex items-center gap-2 text-sm"><input v-model="form.paused" type="checkbox">暂停自动分发，新连接改用主控中转</label>
      </template>
      <template v-else>
        <label class="field">ACME 联系邮箱<Input v-model="form.email" type="email" required placeholder="admin@example.com" /></label>
        <label class="field">DNS 服务商
          <NativeSelect v-model="form.dns" @change="form.environment = {}">
            <option v-for="(_, code) in info.providers" :key="code" :value="code">{{ names[code] || code }}</option>
            <option v-if="info.dns && !info.providers[info.dns]" :value="info.dns">{{ info.dns }}（服务器配置）</option>
          </NativeSelect>
        </label>
        <label v-for="key in keys" :key="key" class="field">
          <span class="flex items-center gap-2">{{ key }}{{ key === 'CF_ZONE_API_TOKEN' ? '（选填）' : '' }}<CheckCircle2 v-if="saved(key)" class="size-4 text-emerald-500" /></span>
          <Input v-model="form.environment[key]" type="password" autocomplete="new-password" :placeholder="saved(key) ? '已配置，留空保留' : `请输入 ${key}`" />
        </label>
        <p class="text-sm leading-6 text-muted-foreground">
          主控通过 DNS 验证域名，保存后自动检查所有已启用的宿主机。证书到期前 30 天自动续签并下发。
        </p>
        <details class="text-sm text-muted-foreground">
          <summary class="cursor-pointer">
            签发程序
          </summary><code class="break-all">{{ info.command }}</code>
        </details>
      </template>
      <Feedback :error="error" />
      <div class="flex justify-end gap-2">
        <Button type="button" variant="outline" :disabled="busy" @click="close">
          取消
        </Button>
        <Button type="submit" :disabled="busy">
          {{ busy ? '保存中…' : '保存设置' }}
        </Button>
      </div>
    </form>
  </Dialog>
</template>
