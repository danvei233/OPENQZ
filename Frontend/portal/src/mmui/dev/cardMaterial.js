import { defineAsyncComponent } from 'vue'

// Keep the preview controls and their stylesheet out of release builds.
export default import.meta.env.DEV
  ? defineAsyncComponent(() => import('./CardMaterialPicker.vue'))
  : null
