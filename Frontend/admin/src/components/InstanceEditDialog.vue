<script setup>
import { Eye, EyeOff } from 'lucide-vue-next'
import { onMounted, ref } from 'vue'

import { Textarea } from '@/components/ui/textarea'

import { instanceStateLabels } from '../lib/display.js'
import { createInstanceEditorDraft, planInstanceEditorChanges } from '../lib/instanceEditor.js'
import InstanceConfigurationFields from '../pages/InstanceConfigurationFields.vue'
import Feedback from './Feedback.vue'
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'
import Input from './ui/Input.vue'

const props = defineProps({
  api: { type: Object, required: true },
  row: { type: Object, required: true },
  node: Object,
})
const emit = defineEmits(['close', 'saved'])
const detail = ref(null)
const draft = ref(null)
const baseline = ref(null)
const loading = ref(true)
const saving = ref(false)
const error = ref('')
const credentialsError = ref('')
const showPanel = ref(false)
const showSystem = ref(false)

onMounted(async () => {
  const id = props.row.id
  try {
    const [instance, credentials] = await Promise.all([
      props.api.instance(id),
      props.api.instanceCredentials(id).catch(() => {
        credentialsError.value = '凭据加载失败，重新打开弹窗后可重试。'
        return {}
      }),
    ])
    if (instance.id !== id)
      throw new Error('实例信息已变更，请重新打开。')
    detail.value = instance
    baseline.value = createInstanceEditorDraft(instance, credentials)
    draft.value = { ...baseline.value, configuration: { ...baseline.value.configuration } }
  }
  catch (failure) {
    error.value = failure.message || '加载云主机配置失败。'
  }
  finally {
    loading.value = false
  }
})

function validatePassword(password, name, min, max) {
  if (password === undefined)
    return
  const length = new TextEncoder().encode(password).length
  if (length < min || length > max || /[\0\r\n]/.test(password))
    throw new Error(`${name}请输入 ${min}–${max} 字节，避免使用换行。`)
}

async function save() {
  if (!draft.value || saving.value)
    return
  const id = props.row.id
  error.value = ''
  saving.value = true
  try {
    const changes = planInstanceEditorChanges(baseline.value, draft.value)
    validatePassword(changes.panelPassword, '控制台密码', 6, 72)
    validatePassword(changes.systemPassword, '系统密码', 8, 128)
    if (!Object.keys(changes).length) {
      emit('close')
      return
    }
    if ('remark' in changes) {
      await props.api.updateInstance(id, { remark: changes.remark })
      baseline.value.remark = draft.value.remark
    }
    if ('expiresAt' in changes) {
      await props.api.setInstanceExpiry(id, changes.expiresAt)
      baseline.value.expiresAt = draft.value.expiresAt
    }
    if (changes.recovery) {
      await props.api.setRecoveryPointLimits(id, changes.recovery)
      Object.assign(baseline.value, changes.recovery)
    }
    if (changes.panelPassword) {
      await props.api.updateInstancePanelPassword(id, changes.panelPassword)
      baseline.value.panelPassword = changes.panelPassword
    }
    if (changes.systemPassword) {
      await props.api.updateInstanceSystemPassword(id, changes.systemPassword)
      baseline.value.systemPassword = changes.systemPassword
    }
    let notice = '云主机设置已保存。'
    if (changes.config) {
      const task = await props.api.updateInstanceConfig(id, changes.config)
      if (task.state === 'failed')
        throw new Error(task.message || '节点处理配置失败，请检查参数。')
      if (task.state === 'unknown')
        notice = task.message || '未收到节点的配置结果。'
      else if (task.state !== 'succeeded')
        notice = '配置修改任务已提交，请在任务中心查看进度。'
    }
    emit('saved', notice)
  }
  catch (failure) {
    error.value = failure.message || '保存云主机设置失败。'
  }
  finally {
    saving.value = false
  }
}
</script>

<template>
  <Dialog :open="true" title="修改云主机" :busy="saving" wide @update:open="value => { if (!value) emit('close') }">
    <Feedback :loading="loading" :error="!draft ? error : ''" />
    <form v-if="draft" class="dialog-form" @submit.prevent="save">
      <div class="form-grid">
        <label class="field">主机名称<Input :model-value="detail.name" readonly /></label>
        <label class="field">状态<Input :model-value="instanceStateLabels[detail.state] || '状态待确认'" readonly /></label>
        <label class="field">线路<Input :model-value="detail.console?.lineName || node?.options?.line_name || '—'" readonly /></label>
        <label class="field">物理节点<Input :model-value="node?.name || detail.nodeId" readonly /></label>
      </div>
      <fieldset class="field" :disabled="saving">
        <legend>登录凭据</legend>
        <div class="form-grid">
          <div class="field">
            <label for="edit-vps-panel-password">控制台密码</label>
            <div class="flex items-center gap-2">
              <Input id="edit-vps-panel-password" v-model="draft.panelPassword" :type="showPanel ? 'text' : 'password'" autocomplete="new-password" placeholder="输入新密码" />
              <Button type="button" size="icon" variant="outline" :aria-label="showPanel ? '隐藏控制台密码' : '显示控制台密码'" @click="showPanel = !showPanel">
                <EyeOff v-if="showPanel" /><Eye v-else />
              </Button>
            </div>
          </div>
          <div class="field">
            <label for="edit-vps-system-password">系统密码</label>
            <div class="flex items-center gap-2">
              <Input id="edit-vps-system-password" v-model="draft.systemPassword" :type="showSystem ? 'text' : 'password'" autocomplete="new-password" placeholder="输入新密码" />
              <Button type="button" size="icon" variant="outline" :aria-label="showSystem ? '隐藏系统密码' : '显示系统密码'" @click="showSystem = !showSystem">
                <EyeOff v-if="showSystem" /><Eye v-else />
              </Button>
            </div>
          </div>
        </div>
        <p v-if="credentialsError" class="hint" role="status">
          {{ credentialsError }}
        </p>
      </fieldset>
      <fieldset class="field" :disabled="saving">
        <legend>规格及配额</legend>
        <div class="form-grid">
          <label class="field">CPU（核）<Input v-model="draft.cpu" type="number" min="1" max="256" required /></label>
          <label class="field">内存（MB）<Input v-model="draft.memoryMB" type="number" min="128" max="2097152" required /></label>
          <label v-if="!Number(detail.controllerHostId)" class="field">数据盘（GB）<Input v-model="draft.diskGB" type="number" :min="detail.diskGB || 0" max="131072" required /></label>
          <label class="field">端口转发配额<Input v-model="draft.portLimit" type="number" min="0" max="65535" required /></label>
          <label class="field">域名转发配额<Input v-model="draft.domainLimit" type="number" min="0" max="10000" required /></label>
          <label class="field">快照数量<Input v-model="draft.snapshotLimit" type="number" min="0" max="1000" required /></label>
          <label class="field">备份数量<Input v-model="draft.backupLimit" type="number" min="0" max="1000" required /></label>
          <label class="field">每日重装系统次数<Input v-model="draft.reinstallLimit" type="number" min="0" max="1000" /></label>
          <label class="field"><span><input v-model="draft.firewallEnabled" type="checkbox"> 允许配置防火墙</span></label>
        </div>
        <InstanceConfigurationFields v-model="draft.configuration" v-model:data-size="draft.diskGB" :managed-instance="Number(detail.controllerHostId) ? detail : null" :node-type="node?.type || detail.virtualType || ''" />
      </fieldset>
      <fieldset class="field" :disabled="saving">
        <legend>到期与备注</legend>
        <label class="field">到期时间<Input v-model="draft.expiresAt" type="datetime-local" /></label>
        <label class="field">备注<Textarea v-model="draft.remark" maxlength="512" /></label>
      </fieldset>
      <Feedback :error="error" />
      <div class="dialog-actions">
        <Button type="button" variant="outline" :disabled="saving" @click="emit('close')">
          取消
        </Button>
        <Button type="submit" :disabled="saving">
          {{ saving ? '正在保存…' : '保存修改' }}
        </Button>
      </div>
    </form>
  </Dialog>
</template>
