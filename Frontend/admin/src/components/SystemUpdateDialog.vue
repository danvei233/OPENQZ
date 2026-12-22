<script setup>
import { ShieldCheck } from 'lucide-vue-next'
import { computed, inject, reactive, ref } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { systemUpdateKey } from '@/composables/useSystemUpdate.js'

import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'
import Input from './ui/Input.vue'

const props = defineProps({ api: { type: Object, required: true }, action: { type: String, required: true }, version: String })
const emit = defineEmits(['close', 'saved'])
const { status, pending, running, request, refresh } = inject(systemUpdateKey)
const settings = reactive({ ...status.value.settings })
const configuring = props.action === 'settings'
const enrolling = configuring && !status.value.totp_enabled
const installing = props.action === 'install'
const title = configuring ? '更新设置' : `${installing ? '更新至' : '回滚至'} ${props.version}`
const password = ref('')
const secret = ref('')
const code = ref('')
const error = ref('')
const needsPassword = computed(() => enrolling && !secret.value)
const valid = computed(() => needsPassword.value ? !!password.value : /^\d{6}$/.test(code.value))
const busy = computed(() => !!pending.value && pending.value !== 'read')
const submitLabel = computed(() => {
  if (busy.value)
    return '正在提交…'
  if (needsPassword.value)
    return '获取绑定密钥'
  if (configuring)
    return enrolling ? '绑定并保存' : '保存设置'
  return installing ? '确认更新' : '确认回滚'
})

async function submit() {
  if (pending.value || running.value || !valid.value)
    return
  error.value = ''
  try {
    if (needsPassword.value) {
      const result = await request('enroll', () => props.api.enrollSystemUpdate({ password: password.value }))
      if (result)
        secret.value = result.secret
      return
    }
    if (configuring) {
      await request('settings', () => props.api.saveSystemUpdate({ ...settings, code: code.value }))
      emit('saved')
    }
    else {
      const submitVersion = installing ? props.api.installSystemUpdate : props.api.rollbackSystemUpdate
      await request(props.action, () => submitVersion({ version: props.version, code: code.value }))
    }
    emit('close')
  }
  catch (failure) {
    error.value = failure.message
    if (!configuring && !failure.status)
      refresh()
  }
  finally {
    password.value = code.value = ''
  }
}
</script>

<template>
  <Dialog :open="true" :title="title" :busy="busy" @update:open="!$event && emit('close')">
    <form class="dialog-form" @submit.prevent="submit">
      <template v-if="configuring">
        <div class="form-grid">
          <label class="field">
            更新源
            <NativeSelect v-model="settings.source" :disabled="busy" name="source">
              <option value="auto">自动（CNB 优先，GitHub 备用）</option>
              <option value="github">GitHub</option>
              <option value="cnb">CNB</option>
            </NativeSelect>
          </label>
          <label class="field">
            发布通道
            <NativeSelect v-model="settings.channel" :disabled="busy" name="channel">
              <option value="release">Release（正式版）</option>
              <option value="beta">Beta（正式版和测试版）</option>
            </NativeSelect>
          </label>
        </div>
        <div class="flex items-center justify-between gap-3">
          <div>
            <label for="automatic-check" class="font-medium">自动检查更新</label>
            <p class="muted text-sm">
              启动时及每 6 小时检查一次，不会自动安装。
            </p>
          </div>
          <Switch id="automatic-check" v-model="settings.auto_check" :disabled="busy" />
        </div>
        <div v-if="enrolling" class="flex items-center gap-1.5 border-t pt-3 font-medium">
          <ShieldCheck class="size-4" />绑定身份验证器
        </div>
      </template>
      <p v-else class="text-sm [overflow-wrap:anywhere]">
        当前版本为 {{ status.current }}。{{ installing ? '更新' : '回滚' }}时管理服务将短暂重启，完成后页面会自动刷新。
      </p>
      <label v-if="needsPassword" class="field">
        当前管理员密码
        <Input v-model="password" type="password" autocomplete="current-password" required :disabled="busy" />
      </label>
      <template v-else>
        <div v-if="secret" class="grid gap-2 text-sm">
          <p>在身份验证器中选择基于时间的密钥（TOTP），输入下方密钥后填写验证码。</p>
          <code class="select-all break-all rounded bg-muted p-2">{{ secret }}</code>
        </div>
        <label class="field">
          身份验证器验证码
          <Input v-model="code" inputmode="numeric" autocomplete="one-time-code" maxlength="6" pattern="[0-9]{6}" required placeholder="6 位数字" :disabled="busy" />
        </label>
      </template>
      <p v-if="error || running" role="alert" class="break-all text-sm text-destructive">
        {{ running ? '已有任务在执行，请关闭对话框查看进度。' : error }}
      </p>
      <div class="dialog-actions">
        <Button variant="outline" :disabled="busy" @click="emit('close')">
          取消
        </Button>
        <Button type="submit" :disabled="!!pending || running || !valid">
          {{ submitLabel }}
        </Button>
      </div>
    </form>
  </Dialog>
</template>
