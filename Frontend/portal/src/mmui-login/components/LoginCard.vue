<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { LockOutlined, UserOutlined } from '@ant-design/icons-vue'
import { auroraBoatTheme } from '../assets/theme'
import defaultLogo from '../assets/logo.webp'

type LoginMode = 'customer' | 'instance'
type Credentials = { mode: LoginMode; username: string; password: string }
type Registration = { username: string; displayName: string; password: string; passwordConfirmation: string }
const props = defineProps<{
  busy?: boolean
  error?: string
  site?: { title?: string; logo?: string; background?: string }
  signIn: (credentials: Credentials) => Promise<void>
  register: (account: Registration) => Promise<void>
}>()
const formState = reactive<Credentials & Registration>({ mode: 'instance', username: '', displayName: '', password: '', passwordConfirmation: '' })
const registration = ref(false)
const hideError = ref(false)
const modes = [{ value: 'instance', label: '主机登录' }, { value: 'customer', label: '客户账号' }]
const machineLogin = computed(() => !registration.value && formState.mode === 'instance')
const accountLabel = computed(() => machineLogin.value ? '主机名称' : '客户账号')
const passwordLabel = computed(() => machineLogin.value ? '面板密码' : '登录密码')
const accountRules = [
  { required: true, message: '请输入客户账号' },
  { pattern: /^[a-z\d][a-z\d_.-]{0,62}$/i, transform: (value: string) => value?.trim(), message: '使用 1–63 位字母、数字、点、下划线或连字符，以字母或数字开头' },
]
const displayRules = [{
  validator: async (_rule: unknown, value: string) => {
    if (!value?.trim() || new TextEncoder().encode(value.trim()).length > 160) throw new Error('请输入 160 字节以内的显示名')
  },
}]
const passwordRules = [{
  validator: async (_rule: unknown, value: string) => {
    const length = new TextEncoder().encode(value || '').length
    if (length < 8 || length > 72) throw new Error('密码须为 8–72 字节')
  },
}]
const confirmationRules = [{
  validator: async (_rule: unknown, value: string) => {
    if (!value) throw new Error('请再次输入密码')
    if (value !== formState.password) throw new Error('两次输入的密码不同')
  },
}]

function resetCredentials() {
  formState.username = ''
  formState.password = ''
  formState.passwordConfirmation = ''
  hideError.value = true
}

function switchForm() {
  registration.value = !registration.value
  resetCredentials()
}

async function submit() {
  if (props.busy) return
  hideError.value = false
  if (registration.value) {
    await props.register({
      username: formState.username, displayName: formState.displayName,
      password: formState.password, passwordConfirmation: formState.passwordConfirmation,
    })
    return
  }
  try {
    await props.signIn({ mode: formState.mode, username: formState.username, password: formState.password })
  } finally {
    formState.password = ''
  }
}
</script>

<template>
  <a-config-provider :theme="auroraBoatTheme">
    <a-card :bordered="false" class="login-card">
      <div class="card-top">
        <div class="card-logo"><img class="logo" :src="site?.logo || defaultLogo" :alt="site?.title || 'OpenQZ'" /></div>
        <h2>{{ registration ? '创建客户账号' : '欢迎回来~' }}</h2>
        <h3>{{ site?.title || 'OpenQZ' }} · {{ registration ? '客户注册' : '云主机控制台' }}</h3>
      </div>
      <a-form :key="registration ? 'register' : formState.mode" :model="formState" :label-col="{ span: 6 }" :wrapper-col="{ span: 18 }" :required-mark="false" @finish="submit">
        <a-form-item v-if="!registration" name="mode" label="登录方式">
          <a-radio-group v-model:value="formState.mode" :options="modes" option-type="button" button-style="solid" :disabled="busy" aria-label="登录方式" @change="resetCredentials" />
        </a-form-item>
        <a-form-item name="username" :label="accountLabel" :rules="registration ? accountRules : [{ required: true, message: `请输入${accountLabel}` }]">
          <a-input id="portal-username" v-model:value="formState.username" :placeholder="`请输入${accountLabel}`" autocomplete="username" :disabled="busy">
            <template #prefix><UserOutlined /></template>
          </a-input>
        </a-form-item>
        <a-form-item v-if="registration" name="displayName" label="显示名" :rules="displayRules">
          <a-input id="portal-display-name" v-model:value="formState.displayName" autocomplete="nickname" :disabled="busy" />
        </a-form-item>
        <a-form-item name="password" :label="passwordLabel" :rules="registration ? passwordRules : [{ required: true, message: `请输入${passwordLabel}` }]">
          <a-input-password id="portal-password" v-model:value="formState.password" :placeholder="machineLogin ? '请输入主机面板密码' : '请输入登录密码'" :autocomplete="registration ? 'new-password' : 'current-password'" :disabled="busy">
            <template #prefix><LockOutlined /></template>
          </a-input-password>
        </a-form-item>
        <a-form-item v-if="registration" name="passwordConfirmation" label="确认密码" :dependencies="['password']" :rules="confirmationRules">
          <a-input-password id="portal-password-confirmation" v-model:value="formState.passwordConfirmation" autocomplete="new-password" :disabled="busy">
            <template #prefix><LockOutlined /></template>
          </a-input-password>
        </a-form-item>
        <a-alert v-if="error && !hideError" class="login-error" type="error" :message="error" show-icon />
        <a-form-item :wrapper-col="{ span: 24 }">
          <a-button type="primary" html-type="submit" class="login-button" :loading="busy">{{ registration ? '注册并登录' : '登录控制台' }}</a-button>
        </a-form-item>
      </a-form>
      <a-button type="link" html-type="button" class="switch-form" :disabled="busy" @click="switchForm">{{ registration ? '已有账号，返回登录' : '注册客户账号' }}</a-button>
    </a-card>
  </a-config-provider>
</template>

<style scoped>
.login-card {
  width: min(400px, calc(100vw - 32px));
  border-radius: 12px;
  padding: 20px 24px 20px 20px;
  background-color: rgba(255, 255, 255, 0.8);
  backdrop-filter: blur(14px);
}
.logo { width: 60px; height: 60px; }
.card-top { display: flex; flex-direction: column; justify-content: center; align-items: flex-start; padding: 0 0 32px 8px; }
.card-logo { display: flex; align-items: center; justify-content: center; }
.card-top h2 { margin: 0; font-size: 32px; font-weight: bold; color: #6968fd; }
.card-top h3 { margin: 0; color: #7776df; }
.login-button { width: 100%; }
.login-error { margin-bottom: 18px; }
.switch-form { display: block; margin: -12px auto 0; }
.ant-form-item { margin-bottom: 24px; }
</style>
