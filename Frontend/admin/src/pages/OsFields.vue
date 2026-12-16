<script setup>
import { NativeSelect } from '@/components/ui/native-select'

import Input from '../components/ui/Input.vue'
import { businessId } from '../lib/businessId.mjs'

const props = defineProps({ images: { type: Array, default: () => [] } })
const model = defineModel({ type: Object, required: true })
function selectImage(event) {
  const image = props.images.find(item => businessId(item.id) === businessId(event.target.value))
  if (!image)
    return
  model.value.os = image.fileName
  model.value.osType = image.osType
}
</script>

<template>
  <label v-if="images.length" class="field">选择已配置的镜像
    <NativeSelect @change="selectImage">
      <option value="">请选择镜像</option>
      <option v-for="image in images" :key="image.id" :value="image.id">{{ image.name }}</option>
    </NativeSelect>
  </label>
  <div class="form-grid">
    <label class="field">系统镜像<Input v-model="model.os" required maxlength="160" pattern="[A-Za-z0-9][A-Za-z0-9_.\-]{0,159}" placeholder="填写节点上的镜像标识" /></label>
    <label class="field">系统类型<NativeSelect v-model="model.osType" required><option disabled value="">请选择</option><option value="windows">Windows</option><option value="centos">CentOS</option><option value="ubuntu">Ubuntu</option><option value="debian">Debian</option></NativeSelect></label>
  </div>
  <label class="field">系统密码<Input v-model="model.osPassword" required type="password" minlength="8" maxlength="128" autocomplete="new-password" /><span class="hint">用于登录虚拟机的操作系统。</span></label>
</template>
