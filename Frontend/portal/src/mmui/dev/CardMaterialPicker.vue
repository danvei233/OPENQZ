<template>
  <div ref="picker" class="material-picker">
    <MaterialControls v-model:material="material" v-model:transparency="transparency" class="material-wide" />
    <a-popover trigger="click" placement="bottomRight">
      <a-button class="material-compact" type="text" aria-label="切换卡片材质">
        <SkinOutlined />
      </a-button>
      <template #content>
        <MaterialControls v-model:material="material" v-model:transparency="transparency" class="material-popup" />
      </template>
    </a-popover>
  </div>
</template>

<script setup>
import { computed, reactive, ref, watch, watchEffect } from 'vue'
import { SkinOutlined } from '@ant-design/icons-vue'
import MaterialControls from './MaterialControls.vue'

const key = 'mmui.dev.cardMaterial.v2'
const saved = localStorage.getItem(key)
const material = ref(['original', 'frosted', 'liquid'].includes(saved) ? saved : 'frosted')
function readTransparency(mode, fallback) {
  const value = Number(localStorage.getItem(`${key}.${mode}`) ?? fallback)
  return Number.isFinite(value) && value >= 0 && value <= 100 ? value : fallback
}
const levels = reactive({ frosted: readTransparency('frosted', 70), liquid: readTransparency('liquid', 76) })
const transparency = computed({
  get: () => levels[material.value] ?? 0,
  set(value) {
    levels[material.value] = value
    localStorage.setItem(`${key}.${material.value}`, String(value))
  },
})
const picker = ref(null)
watch(material, value => localStorage.setItem(key, value))
watchEffect(onCleanup => {
  const root = picker.value?.closest('.mmui-theme-root')
  if (!root) return
  root.dataset.cardMaterial = material.value
  root.style.setProperty('--glass-alpha', (100 - transparency.value) / 100)
  onCleanup(() => {
    delete root.dataset.cardMaterial
    root.style.removeProperty('--glass-alpha')
  })
})
</script>

<style scoped>
.material-picker { display: flex; align-items: center; line-height: 1; }
.material-popup { flex-direction: column; }
.material-compact { display: none; }
@media (max-width: 900px) {
  .material-picker .material-wide { display: none; }
  .material-compact { display: inline-flex; align-items: center; justify-content: center; width: 34px; height: 34px; padding: 0; }
}
</style>

<style src="./card-materials.css"></style>
