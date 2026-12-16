<script setup>
import { CalendarClock, Plus, ShieldCheck } from 'lucide-vue-next'
import { computed, onMounted, reactive, ref, watch } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'

import Feedback from '../components/Feedback.vue'
import PageHeader from '../components/PageHeader.vue'
import Button from '../components/ui/Button.vue'
import { businessId } from '../lib/businessId.mjs'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean })
const settings = reactive({ enabled: false, action: 'shutdown', gracePeriodHours: 72, rules: [] })
const nodes = ref([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const availableNodes = computed(() => {
  const selected = new Set(settings.rules.map(rule => businessId(rule.nodeId)))
  return nodes.value.filter(node => !selected.has(businessId(node.id)))
})

async function refresh() {
  if (!props.active || loading.value)
    return
  loading.value = true
  error.value = ''
  try {
    const [saved, nodeRows] = await Promise.all([props.api.expirySettings(), props.api.nodes()])
    Object.assign(settings, {
      enabled: Boolean(saved.enabled),
      action: saved.action || 'shutdown',
      gracePeriodHours: Number(saved.gracePeriodHours ?? 72),
      rules: (saved.rules || []).map(rule => ({ ...rule })),
    })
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
  const node = availableNodes.value[0]
  if (!node)
    return
  settings.rules.push({ nodeId: businessId(node.id), enabled: true, action: settings.action, gracePeriodHours: settings.gracePeriodHours })
}

function removeRule(index) {
  settings.rules.splice(index, 1)
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const payload = {
      enabled: settings.enabled,
      action: settings.action,
      gracePeriodHours: Number(settings.gracePeriodHours),
      rules: settings.rules.map(rule => ({
        ...rule,
        nodeId: businessId(rule.nodeId),
        gracePeriodHours: Number(rule.gracePeriodHours),
      })),
    }
    await props.api.saveExpirySettings(payload)
    notice.value = '到期策略已保存。'
    await refreshAfterSave()
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function refreshAfterSave() {
  const [saved, nodeRows] = await Promise.all([props.api.expirySettings(), props.api.nodes()])
  Object.assign(settings, {
    enabled: Boolean(saved.enabled),
    action: saved.action || 'shutdown',
    gracePeriodHours: Number(saved.gracePeriodHours ?? 72),
    rules: (saved.rules || []).map(rule => ({ ...rule })),
  })
  nodes.value = nodeRows || []
}

function nodeName(id) {
  return nodes.value.find(node => businessId(node.id) === businessId(id))?.name || id
}

watch(() => props.active, (active) => {
  if (active)
    refresh()
})
onMounted(refresh)
</script>

<template>
  <PageHeader :icon="CalendarClock" title="到期策略" :busy="loading" @refresh="refresh">
    <Button :disabled="saving" @click="save">
      <ShieldCheck />{{ saving ? '正在保存…' : '保存策略' }}
    </Button>
  </PageHeader>

  <Feedback v-if="error" :error="error" />
  <div v-if="notice" class="notice notice-info" role="status">
    {{ notice }}
  </div>

  <section class="surface expiry-policy-card">
    <div class="surface-header">
      <h2>全局默认</h2>
      <span class="expiry-status" :class="{ 'is-enabled': settings.enabled }"><i />{{ settings.enabled ? '自动停用已启用' : '自动停用已关闭' }}</span>
    </div>
    <div class="expiry-form-grid">
      <label class="expiry-toggle">
        <input v-model="settings.enabled" type="checkbox">
        <span><strong>自动处理到期云主机</strong><small>启用后，系统会按分钟检查已配置到期时间的实例。</small></span>
      </label>
      <label class="field">停用动作
        <NativeSelect v-model="settings.action">
          <option value="shutdown">正常关机</option>
          <option value="disconnect">断网</option>
        </NativeSelect>
      </label>
      <label class="field">续期宽限期（小时）
        <input v-model.number="settings.gracePeriodHours" class="control" type="number" min="0" max="8760" required>
        <span class="hint">宽限期内续期后，系统会恢复停用前的状态。</span>
      </label>
    </div>
  </section>

  <section class="surface expiry-policy-card">
    <div class="surface-header">
      <h2>节点规则</h2>
      <Button variant="outline" size="sm" :disabled="!availableNodes.length" @click="addRule">
        <Plus />添加规则
      </Button>
    </div>
    <Feedback v-if="!nodes.length" :empty="true" empty-title="暂无节点" empty-text="先添加 QZ 节点，再配置独立的到期策略。" />
    <div v-else-if="!settings.rules.length" class="empty-inline">
      当前没有节点覆盖规则，所有实例使用全局默认策略。
    </div>
    <div v-for="(rule, index) in settings.rules" :key="rule.nodeId" class="expiry-rule">
      <div class="expiry-rule-heading">
        <div><strong>{{ nodeName(rule.nodeId) }}</strong><span class="identifier">{{ rule.nodeId }}</span></div>
        <Button variant="ghost" size="sm" @click="removeRule(index)">
          移除
        </Button>
      </div>
      <div class="expiry-rule-grid">
        <label class="expiry-toggle compact">
          <input v-model="rule.enabled" type="checkbox">
          <span><strong>自动停用</strong><small>关闭时，此节点到期实例保留原状态。</small></span>
        </label>
        <label class="field">停用动作
          <NativeSelect v-model="rule.action">
            <option value="shutdown">正常关机</option>
            <option value="disconnect">断网</option>
          </NativeSelect>
        </label>
        <label class="field">续期宽限期（小时）
          <input v-model.number="rule.gracePeriodHours" class="control" type="number" min="0" max="8760" required>
        </label>
      </div>
    </div>
  </section>
</template>
