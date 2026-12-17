<template>
  <div class="material-controls">
    <Segmented v-model:value="material" class="material-options" :options="options" aria-label="卡片材质预览" />
    <div v-if="material !== 'original'" class="material-slider">
      透明度
      <Slider v-model:value="transparency" :tooltip-open="false" ariaLabelForHandle="卡片透明度" />
      <output>{{ transparency }}%</output>
    </div>
  </div>
</template>

<script setup>
import { Segmented, Slider } from 'ant-design-vue'
const material = defineModel('material', { type: String, required: true })
const transparency = defineModel('transparency', { type: Number, required: true })
const options = [
  { label: '原版', value: 'original' },
  { label: '磨砂玻璃', value: 'frosted' },
  { label: '液态玻璃', value: 'liquid' },
]
</script>

<style scoped>
.material-controls, .material-slider { display: flex; align-items: center; gap: 12px; white-space: nowrap; }
.material-options {
  padding: 3px;
  background: rgb(97 130 172 / 15%);
  box-shadow: inset 0 0 0 1px rgb(128 156 191 / 16%);
  font-size: 13px;
  color: var(--mmui-text-soft);
}
.material-options :deep(.ant-segmented-item-label) { padding-inline: 13px; line-height: 28px; min-height: 28px; }
.material-slider { gap: 8px; color: var(--mmui-text); font-size: 13px; }
.material-slider .ant-slider { width: 110px; margin-block: 6px; }
output { width: 4ch; text-align: right; font-variant-numeric: tabular-nums; }
</style>
