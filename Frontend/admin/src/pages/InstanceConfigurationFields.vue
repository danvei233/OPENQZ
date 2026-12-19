<script setup>
import { computed } from 'vue'

import { NativeSelect } from '@/components/ui/native-select'

import Input from '../components/ui/Input.vue'

const props = defineProps({
  modelValue: { type: Object, required: true },
  nodeType: { type: String, default: '' },
  creating: Boolean,
  hideLegend: Boolean,
  disabled: Boolean,
  hideCpuLimit: Boolean,
  hideBandwidth: Boolean,
  managedInstance: Object,
  dataSize: [Number, String],
})
const emit = defineEmits(['update:modelValue', 'update:dataSize'])
const fields = computed(() => [
  ...(props.hideCpuLimit ? [] : [{ key: 'cpu_limit', label: 'CPU 使用率上限（%）', min: 1, max: 100 }]),
  { key: 'os_size', label: '系统盘大小（GB，0 使用镜像大小）', min: 0, max: 131072 },
  { key: props.nodeType === 'hyperv' ? 'os_disk_maxiops' : 'os_iops_max', label: '系统盘 IOPS（0 不限）', min: 0 },
  { key: props.nodeType === 'hyperv' ? 'data_disk_maxiops' : 'data_iops_max', label: '数据盘 IOPS（0 不限）', min: 0 },
  ...(props.hideBandwidth ? [] : [{ key: 'bandwidth', label: '出站带宽（Mbps）', min: 0 }]),
  { key: 'bandwidth_in', label: '入站带宽（Mbps）', min: 0 },
  ...(props.nodeType === 'kvm'
    ? [
        { key: 'os_read', label: '系统盘读取限速（MB/s，0 不限）', min: 0 },
        { key: 'os_write', label: '系统盘写入限速（MB/s，0 不限）', min: 0 },
        { key: 'data_read', label: '数据盘读取限速（MB/s，0 不限）', min: 0 },
        { key: 'data_write', label: '数据盘写入限速（MB/s，0 不限）', min: 0 },
      ]
    : []),
  ...(props.creating && props.nodeType === 'hyperv'
    ? [
        { key: 'vlanid1', label: '主网卡 VLAN（0 默认）', min: 0, max: 4094 },
        { key: 'vlanid2', label: '第二网卡 VLAN（0 默认）', min: 0, max: 4094 },
      ]
    : []),
])
function update(key, value) {
  const next = { ...props.modelValue }
  if (value === '')
    delete next[key]
  else next[key] = value
  emit('update:modelValue', next)
}
const flag = key => [true, 1, '1'].includes(props.modelValue[key])
</script>

<template>
  <label v-if="managedInstance && !hideBandwidth" class="field">
    出站带宽（Mbps，0 不限）
    <Input
      name="bandwidth" :model-value="modelValue.bandwidth ?? ''" type="number" min="0" max="10000000" step="1"
      :disabled="disabled" :required="managedInstance.configuration?.bandwidth != null" placeholder="保持当前带宽"
      @update:model-value="value => update('bandwidth', value === '' ? '' : Number(value))"
    />
  </label>
  <fieldset v-if="managedInstance" class="field min-w-0" :disabled="disabled">
    <legend>磁盘扩容</legend>
    <div class="form-grid">
      <label class="field">系统盘目标容量（GB）
        <Input :model-value="modelValue.os_size || ''" type="number" :min="managedInstance.configuration?.os_size || 1" max="65536" step="1" placeholder="沿用镜像容量" @update:model-value="value => update('os_size', value === '' ? '' : Number(value))" />
      </label>
      <label v-if="Number(managedInstance.diskGB) > 0" class="field">数据盘目标容量（GB）
        <Input :model-value="dataSize" type="number" :min="managedInstance.diskGB" max="65536" step="1" required @update:model-value="value => emit('update:dataSize', value)" />
      </label>
      <span v-else class="hint">当前未挂载数据盘</span>
    </div>
    <p class="hint">
      请先关机并确认磁盘无快照链。填写扩容后的总容量，开机后按需在系统内扩展分区和文件系统。
    </p>
  </fieldset>
  <fieldset v-else class="field min-w-0" :disabled="disabled">
    <legend v-if="!hideLegend">
      高级配置
    </legend>
    <div class="form-grid">
      <label v-for="field in fields" :key="field.key" class="field">
        {{ field.label }}
        <Input :model-value="modelValue[field.key] ?? ''" type="number" :min="field.min" :max="field.max || 2147483647" step="1" placeholder="沿用节点默认值" @update:model-value="value => update(field.key, value === '' ? '' : Number(value))" />
      </label>
      <template v-if="nodeType === 'hyperv'">
        <label class="field"><span><input type="checkbox" :checked="flag('memory_dynamic')" @change="update('memory_dynamic', $event.target.checked)"> 动态内存</span></label>
        <label v-if="flag('memory_dynamic')" class="field">动态内存起始值（MB）<Input :model-value="modelValue.ram_start ?? ''" type="number" min="128" max="2097152" required @update:model-value="value => update('ram_start', value === '' ? '' : Number(value))" /></label>
        <label class="field">嵌套虚拟化<NativeSelect :model-value="modelValue.metal ?? ''" @change="update('metal', $event.target.value === '' ? '' : Number($event.target.value))"><option value="">沿用节点默认值</option><option value="1">关闭</option><option value="2">开启</option></NativeSelect></label>
        <label v-if="creating" class="field"><span><input type="checkbox" :checked="flag('diff_disk')" @change="update('diff_disk', $event.target.checked)"> 使用差分磁盘</span></label>
        <label class="field">GPU 分辨率<NativeSelect :model-value="modelValue.resolution ?? ''" @change="update('resolution', $event.target.value === '' ? '' : Number($event.target.value))"><option value="">沿用节点默认值</option><option value="0">关闭 GPU</option><option value="1">1024 × 768</option><option value="2">1280 × 1024</option><option value="3">1600 × 1200</option><option value="4">1920 × 1200</option></NativeSelect></label>
        <label class="field">GPU 显存（MB）<NativeSelect :model-value="modelValue.gpu_capacity ?? ''" @change="update('gpu_capacity', $event.target.value === '' ? '' : Number($event.target.value))"><option value="">沿用节点默认值</option><option v-for="size in [0, 64, 128, 256, 512, 1024]" :key="size" :value="size">{{ size }}</option></NativeSelect></label>
      </template>
      <template v-if="nodeType === 'kvm'">
        <label class="field">VNC<NativeSelect :model-value="modelValue.is_vnc ?? ''" @change="update('is_vnc', $event.target.value === '' ? '' : Number($event.target.value))"><option value="">沿用节点默认值</option><option value="1">开启</option><option value="2">关闭</option></NativeSelect></label>
        <template v-if="creating">
          <label class="field">嵌套虚拟化<NativeSelect :model-value="modelValue.metal ?? ''" @change="update('metal', $event.target.value === '' ? '' : Number($event.target.value))"><option value="">沿用节点默认值</option><option value="1">关闭</option><option value="2">开启</option></NativeSelect></label>
          <label class="field"><span><input type="checkbox" :checked="flag('open_gpu')" @change="update('open_gpu', $event.target.checked)"> GPU 透传</span></label>
          <label v-if="flag('open_gpu')" class="field">GPU mdev 标识<Input :model-value="modelValue.mdevid ?? ''" maxlength="160" @update:model-value="value => update('mdevid', value)" /></label>
        </template>
      </template>
    </div>
  </fieldset>
</template>
