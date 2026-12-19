<script setup>
import { Copy, KeyRound } from 'lucide-vue-next'
import { onMounted, ref, watch } from 'vue'

import Feedback from './Feedback.vue'
import Button from './ui/Button.vue'
import Dialog from './ui/Dialog.vue'
import Input from './ui/Input.vue'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean })
const origin = window.location.origin
const status = ref(null)
const draft = ref('')
const busy = ref(false)
const error = ref('')
const success = ref('')
const confirming = ref(false)
const disabling = ref(false)

async function refresh() {
  if (busy.value)
    return
  busy.value = true
  error.value = success.value = ''
  try {
    status.value = await props.api.lightboatSettings()
  }
  catch (e) {
    status.value = null
    error.value = e.message
  }
  finally {
    busy.value = false
  }
}

function generate() {
  const bytes = crypto.getRandomValues(new Uint8Array(32))
  draft.value = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('')
  error.value = success.value = ''
}

async function copy() {
  error.value = success.value = ''
  try {
    await navigator.clipboard.writeText(draft.value)
    success.value = '已复制待保存的 API Key。'
  }
  catch {
    error.value = '复制失败，请在 HTTPS 页面重试，或手动填写已保存的密钥。'
  }
}

function submit(disable) {
  disabling.value = disable
  if (status.value.enabled)
    confirming.value = true
  else
    save()
}

async function save() {
  if (busy.value)
    return
  busy.value = true
  error.value = success.value = ''
  try {
    status.value = await props.api.saveLightboatSettings(disabling.value ? { enabled: false } : { enabled: true, key: draft.value })
    draft.value = ''
    success.value = status.value.enabled ? '已启用，请在小黑财务的轻舟插件中同步密钥。' : '已停用，原密钥已失效。'
  }
  catch (e) {
    error.value = e.message
  }
  finally {
    busy.value = confirming.value = false
  }
}

onMounted(() => props.active && refresh())
watch(() => props.active, (active) => {
  if (!active) {
    draft.value = ''
    confirming.value = false
  }
})
defineExpose({ refresh })
</script>

<template>
  <section class="surface mt-4 grid gap-3 p-4">
    <div class="flex flex-wrap items-center gap-2">
      <KeyRound class="size-4" />
      <h2 class="font-semibold">
        系统对接 · 小黑财务
      </h2>
      <span v-if="status" class="text-sm text-muted-foreground">
        {{ status.enabled ? '已启用' : '未启用' }}{{ status.source === 'environment' ? '（环境变量）' : '' }}
      </span>
    </div>
    <Feedback :error="error" :success="success" />
    <form v-if="status" aria-label="财务对接" class="grid gap-3" @submit.prevent="submit(false)">
      <div class="grid gap-1.5 sm:grid-cols-[110px_minmax(0,1fr)] sm:gap-3">
        <span class="text-sm sm:text-right">主控地址</span>
        <span class="break-all text-sm">{{ origin }} <span class="text-muted-foreground">· 小黑财务选择「轻舟 / Lightboat」插件</span></span>
      </div>
      <div class="grid gap-1.5 sm:grid-cols-[110px_minmax(0,1fr)] sm:gap-3">
        <label class="text-sm sm:pt-2 sm:text-right" for="billing-key">API Key</label>
        <fieldset class="grid gap-3" :disabled="busy">
          <div class="flex flex-wrap items-center gap-2">
            <Input id="billing-key" v-model="draft" type="password" autocomplete="new-password" class="min-w-36 flex-1" required :placeholder="status.enabled ? '已配置，输入新密钥可更换' : '输入至少 24 字节的密钥或点击生成'" @input="success = ''" />
            <Button type="button" variant="outline" @click="generate">
              生成密钥
            </Button>
            <Button type="button" variant="outline" :disabled="!draft" @click="copy">
              <Copy />复制
            </Button>
          </div>
          <p class="text-sm text-muted-foreground">
            此密钥可管理本主控全部实例。请先复制并妥善保存，提交后无法查看原文。
          </p>
          <div class="flex gap-2">
            <Button type="submit" :disabled="!draft">
              {{ status.enabled ? '更换密钥' : '保存并启用' }}
            </Button>
            <Button v-if="status.enabled" type="button" variant="outline" @click="submit(true)">
              停用对接
            </Button>
          </div>
        </fieldset>
      </div>
    </form>
    <Dialog v-model:open="confirming" :title="disabling ? '停用财务对接？' : '更换 API Key？'" description="原密钥会立即失效，使用它的财务系统将无法继续操作云主机。" :busy="busy">
      <div class="dialog-actions">
        <Button variant="outline" :disabled="busy" @click="confirming = false">
          取消
        </Button>
        <Button variant="destructive" :disabled="busy" @click="save">
          {{ disabling ? '确认停用' : '确认更换' }}
        </Button>
      </div>
    </Dialog>
  </section>
</template>
