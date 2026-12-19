<script setup>
import { ImagePlus, Settings } from 'lucide-vue-next'
import { reactive, ref, watch } from 'vue'

import { Textarea } from '@/components/ui/textarea'

import Feedback from '../components/Feedback.vue'
import LightboatSettings from '../components/LightboatSettings.vue'
import PageHeader from '../components/PageHeader.vue'
import Button from '../components/ui/Button.vue'
import Input from '../components/ui/Input.vue'

const props = defineProps({ api: { type: Object, required: true }, active: Boolean })
const emit = defineEmits(['siteUpdated'])
const settings = reactive({ title: '', keywords: '', description: '', phone: '', qq: '', email: '', address: '', logo: '', background: '' })
const textFields = [
  { key: 'title', label: '网站标题', maxlength: 120, required: true },
  { key: 'keywords', label: '网站关键词', maxlength: 512 },
  { key: 'description', label: '网站描述', maxlength: 1024, multiline: true },
  { key: 'phone', label: '电话', maxlength: 80 },
  { key: 'qq', label: 'QQ', maxlength: 80 },
  { key: 'email', label: '邮箱', maxlength: 254, type: 'email' },
  { key: 'address', label: '地址', maxlength: 512 },
]
const imageFields = [
  { key: 'logo', label: '网站 Logo' },
  { key: 'background', label: '网站海报' },
]
const loading = ref(false)
const saving = ref(false)
const uploading = ref('')
const error = ref('')
const success = ref('')
const billing = ref(null)

async function refresh() {
  if (loading.value)
    return
  loading.value = true
  billing.value?.refresh()
  error.value = ''
  try {
    Object.assign(settings, await props.api.siteSettings())
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    loading.value = false
  }
}

async function save() {
  if (saving.value || loading.value || uploading.value)
    return
  saving.value = true
  error.value = ''
  success.value = ''
  try {
    await props.api.saveSiteSettings({ ...settings })
    success.value = '站点设置已保存。'
    emit('siteUpdated')
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    saving.value = false
  }
}

async function uploadImage(event, field) {
  const file = event.target.files?.[0]
  event.target.value = ''
  if (!file)
    return
  if (file.size > 5 * 1024 * 1024) {
    error.value = '图片大小须在 5 MB 以内。'
    return
  }
  uploading.value = field
  error.value = ''
  try {
    const result = await props.api.uploadSiteImage(file)
    settings[field] = result.url
  }
  catch (failure) {
    error.value = failure.message
  }
  finally {
    uploading.value = ''
  }
}

watch(() => props.active, (active) => {
  if (active)
    refresh()
}, { immediate: true })
</script>

<template>
  <PageHeader :icon="Settings" title="站点设置" :busy="loading" @refresh="refresh" />
  <Feedback :error="error" :success="success" />
  <form class="surface p-4" @submit.prevent="save">
    <fieldset class="grid gap-3.5" :disabled="saving || loading">
      <div v-for="field in textFields" :key="field.key" class="grid gap-1.5 sm:grid-cols-[110px_minmax(0,1fr)] sm:gap-3">
        <label :for="`site-${field.key}`" class="text-sm sm:pt-2 sm:text-right">{{ field.label }}</label>
        <Textarea
          v-if="field.multiline"
          :id="`site-${field.key}`"
          v-model="settings[field.key]"
          :maxlength="field.maxlength"
          rows="4"
        />
        <Input
          v-else
          :id="`site-${field.key}`"
          v-model="settings[field.key]"
          :type="field.type || 'text'"
          :required="field.required"
          :maxlength="field.maxlength"
        />
      </div>
      <div v-for="field in imageFields" :key="field.key" class="grid gap-1.5 sm:grid-cols-[110px_minmax(0,1fr)] sm:gap-3">
        <label :for="`site-${field.key}`" class="text-sm sm:pt-2 sm:text-right">{{ field.label }}</label>
        <div class="grid gap-2">
          <div class="flex flex-wrap items-center gap-2">
            <Input :id="`site-${field.key}`" v-model="settings[field.key]" class="min-w-36 flex-1" maxlength="2048" />
            <Button
              as-child
              size="sm"
              variant="outline"
              :class="uploading ? 'cursor-wait opacity-50' : 'cursor-pointer'"
            >
              <label>
                <ImagePlus />{{ uploading === field.key ? '上传中…' : '上传图片' }}
                <input
                  class="sr-only"
                  type="file"
                  :aria-label="`上传${field.label}`"
                  accept="image/png,image/jpeg,image/gif,image/webp"
                  :disabled="!!uploading"
                  @change="uploadImage($event, field.key)"
                >
              </label>
            </Button>
          </div>
          <img v-if="settings[field.key]" :src="settings[field.key]" :alt="field.label" class="max-h-24 max-w-64 object-contain">
        </div>
      </div>
      <div class="sm:pl-[122px]">
        <Button type="submit" :disabled="!!uploading">
          {{ saving ? '保存中…' : '保存' }}
        </Button>
      </div>
    </fieldset>
  </form>
  <LightboatSettings ref="billing" :api="api" :active="active" />
</template>
