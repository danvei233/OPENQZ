<script setup>
import { CalendarClock, Plus, ShieldCheck } from 'lucide-vue-next'
import { computed, onMounted, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'

import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import Button from '../components/ui/Button.vue'
import Dialog from '../components/ui/Dialog.vue'
import { businessId } from '../lib/businessId.mjs'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean })
const policies = ref([])
const guard = ref({})
const nodes = ref([])
const selectedNode = ref('')
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const confirming = ref(false)
const deletions = computed(() => policies.value.filter(p => p.enabled && p.autoDelete))
const availableNodes = computed(() => {
  const selected = new Set(policies.value.map(rule => rule.nodeId))
  return nodes.value.filter(node => !selected.has(businessId(node.id)))
})

function toForm(rule) {
  return {
    nodeId: businessId(rule.nodeId),
    enabled: Boolean(rule.enabled),
    action: rule.action || 'shutdown',
    gracePeriodHours: rule.gracePeriodHours ?? 72,
    stopAfterDays: rule.stopAfterDays ?? 0,
    autoDelete: rule.deleteAfterDays > 0,
    deleteAfterDays: rule.deleteAfterDays || 14,
    deleteFrom: rule.deleteFrom,
  }
}

function load(saved) {
  guard.value = { ...saved.guard, effectiveFrom: saved.effectiveFrom }
  policies.value = [toForm(saved), ...(saved.rules || []).map(toForm)]
  selectedNode.value = ''
}

async function refresh() {
  if (!props.active || loading.value || saving.value)
    return
  loading.value = true
  error.value = notice.value = ''
  try {
    const [saved, nodeRows] = await Promise.all([props.api.expirySettings(), props.api.nodes()])
    load(saved)
    nodes.value = nodeRows || []
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    loading.value = false
  }
}

function addRule() {
  const nodeId = businessId(selectedNode.value)
  if (!availableNodes.value.some(node => businessId(node.id) === nodeId))
    return
  policies.value.push({ ...policies.value[0], nodeId, enabled: true, autoDelete: false, deleteFrom: null })
  selectedNode.value = ''
}

function payload(p) {
  return {
    ...(p.nodeId && { nodeId: p.nodeId }),
    enabled: p.enabled,
    action: p.action,
    gracePeriodHours: p.gracePeriodHours,
    stopAfterDays: p.stopAfterDays,
    deleteAfterDays: p.autoDelete ? p.deleteAfterDays : 0,
  }
}

function name(p) {
  if (!p.nodeId)
    return '全局默认'
  return nodes.value.find(node => businessId(node.id) === p.nodeId)?.name || `节点 #${p.nodeId}`
}

function schedule(p) {
  const stop = p.stopAfterDays === 0 ? '到期立即' : `到期满 ${p.stopAfterDays} 天`
  const action = p.action === 'shutdown' ? '关机' : '断网'
  return `${stop}${action} → ${p.autoDelete ? `到期满 ${p.deleteAfterDays} 天删除` : '保留实例'}`
}

function submit() {
  error.value = notice.value = ''
  if (deletions.value.length)
    confirming.value = true
  else
    save()
}

async function save() {
  saving.value = true
  try {
    const [defaults, ...rules] = policies.value.map(payload)
    const saved = await props.api.saveExpirySettings({ ...defaults, rules })
    load(saved)
    notice.value = '到期策略已保存。'
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    saving.value = confirming.value = false
  }
}

watch(() => props.active, active => active && refresh())
onMounted(refresh)
</script>

<template>
  <form @submit.prevent="submit">
    <PageHeader :icon="CalendarClock" title="到期策略" :busy="loading || saving" @refresh="refresh">
      <Button type="submit" :disabled="loading || saving || !policies.length">
        <ShieldCheck />{{ saving ? '正在保存…' : '保存策略' }}
      </Button>
    </PageHeader>
    <Feedback v-if="error" :error="error" />
    <div v-if="notice" class="notice notice-info" role="status">
      {{ notice }}
    </div>
    <p v-if="guard.disabled" class="notice notice-info">
      主控已暂停到期检查，保存后策略暂不执行。
    </p>
    <p v-else-if="guard.armOnSave && !guard.effectiveFrom" class="notice notice-info">
      待启用：首次保存后开始检查，仅处理保存时刻起到期的实例。此前到期的实例保持原状。
    </p>
    <p v-if="guard.blockDelete" class="notice notice-info">
      主控已开启删除保护，仅执行停用。
    </p>
    <p v-if="guard.effectiveFrom" class="notice notice-info">
      主控只处理 {{ new Date(guard.effectiveFrom).toLocaleString() }} 起到期的实例。此前到期的实例保持原状。
    </p>

    <fieldset :disabled="loading || saving" class="min-w-0">
      <section v-for="(p, index) in policies" :key="p.nodeId || 'default'" class="surface expiry-policy-card">
        <div class="surface-header flex-wrap gap-2">
          <h2>{{ name(p) }}</h2>
          <span class="expiry-status" :class="{ 'is-enabled': p.enabled }"><i />{{ p.enabled ? schedule(p) : '已关闭' }}</span>
          <Button v-if="index" variant="ghost" size="sm" @click="policies.splice(index, 1)">
            移除并继承全局
          </Button>
        </div>
        <label class="expiry-toggle mb-3">
          <input v-model="p.enabled" type="checkbox">
          <span><strong>自动处理到期云主机</strong><small>{{ index ? '此规则覆盖全局；关闭后该节点暂停自动停用和删除。' : '主控每分钟检查一次。两步都从实例到期时间起算，每天按 24 小时计算。' }}</small></span>
        </label>
        <div class="expiry-form-grid">
          <label class="field">第一步 · 到期多少天后停用
            <input v-model.number="p.stopAfterDays" class="control" type="number" min="0" max="3650" required>
            <span class="hint">填 0 表示到期立即停用。</span>
          </label>
          <label class="field">停用动作
            <NativeSelect v-model="p.action">
              <option value="shutdown">正常关机</option>
              <option value="disconnect">断网</option>
            </NativeSelect>
          </label>
          <label class="field">续期宽限期（小时）
            <input v-model.number="p.gracePeriodHours" class="control" type="number" min="0" max="8760" required>
            <span class="hint">从计划停用时间起算，期内续费自动恢复，之后需手动恢复。</span>
          </label>
        </div>
        <div class="expiry-rule-grid mt-4 border-t pt-4">
          <label class="expiry-toggle">
            <input v-model="p.autoDelete" type="checkbox">
            <span><strong>第二步 · 自动删除</strong><small>仅删除已成功停用且仍未续期的实例。关闭后保留实例。</small></span>
          </label>
          <label v-if="p.autoDelete" class="field">到期多少天后删除
            <input v-model.number="p.deleteAfterDays" class="control" type="number" :min="p.stopAfterDays + 1" max="3650" required>
            <span class="hint">须晚于停用时间。续期宽限期不会推迟删除。</span>
          </label>
          <p v-if="p.autoDelete && p.enabled" class="text-destructive text-xs leading-5">
            删除将清理实例及关联存储，操作不可撤销。{{ p.deleteFrom ? `适用于 ${new Date(p.deleteFrom).toLocaleString()} 起到期的实例。` : '首次启用时跳过此前已到期的实例。' }}
          </p>
        </div>
      </section>
      <section v-if="policies.length" class="surface expiry-policy-card">
        <div class="surface-header flex-wrap gap-2">
          <h2>节点规则</h2>
          <div class="flex flex-wrap items-center gap-2">
            <NativeSelect v-model="selectedNode" aria-label="选择节点" :disabled="!availableNodes.length">
              <option value="">
                {{ availableNodes.length ? '选择节点' : '暂无可添加节点' }}
              </option>
              <option v-for="node in availableNodes" :key="node.id" :value="businessId(node.id)">
                {{ node.name }}
              </option>
            </NativeSelect>
            <Button variant="outline" size="sm" :disabled="!selectedNode" @click="addRule">
              <Plus />添加规则
            </Button>
          </div>
        </div>
        <p class="text-muted-foreground text-xs">
          未单独配置的节点沿用全局默认。移除节点规则后，该节点也将继承全局删除设置。
        </p>
      </section>
    </fieldset>
  </form>
  <Dialog v-model:open="confirming" title="确认自动删除策略" description="删除会清理实例、磁盘及关联备份，操作不可撤销。请核对生效范围和时间。" :busy="saving">
    <ul class="space-y-2 text-sm">
      <li v-for="p in deletions" :key="p.nodeId || 'default'">
        {{ name(p) }}：{{ schedule(p) }}
      </li>
    </ul>
    <div class="dialog-actions">
      <Button variant="outline" :disabled="saving" @click="confirming = false">
        返回修改
      </Button>
      <Button variant="destructive" :disabled="saving" @click="save">
        确认并保存
      </Button>
    </div>
  </Dialog>
</template>
