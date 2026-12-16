<script setup>
import { onActivated, onDeactivated, ref } from 'vue'

import { Dialog, DialogContent, DialogDescription, DialogTitle } from './dialog'

const model = defineModel('open', { required: true })
defineProps({ title: { type: String, required: true }, description: String, busy: Boolean, wide: Boolean, migration: Boolean, compact: Boolean, provisioning: Boolean })
const workspaceActive = ref(true)
onActivated(() => { workspaceActive.value = true })
onDeactivated(() => { workspaceActive.value = false })
</script>
<template>
  <Dialog v-model:open="model">
    <DialogContent v-if="workspaceActive" class="dialog-panel" :class="{ 'catalog-form-panel': wide, 'migration-form-panel': migration, 'compact-form-panel': compact, 'provisioning-form-panel': provisioning }" :show-close-button="!busy" @escape-key-down="busy && $event.preventDefault()" @pointer-down-outside="busy && $event.preventDefault()" @focus-outside="$event.preventDefault()">
      <div class="dialog-header">
        <span v-if="$slots['header-icon']" class="dialog-header-icon" aria-hidden="true"><slot name="header-icon" /></span>
        <div class="dialog-header-copy">
          <DialogTitle class="m-0 text-xl font-semibold tracking-tight">{{ title }}</DialogTitle>
          <DialogDescription class="muted mb-0 mt-1" :class="{ 'sr-only': !description }">{{ description || title }}</DialogDescription>
        </div>
        <slot name="header-actions" />
      </div>
      <slot />
    </DialogContent>
  </Dialog>
</template>

<style scoped>
:global(.dialog-panel.catalog-form-panel) {
  width: 80vw;
  max-width: none;
  height: calc(100dvh - 20px);
  max-height: calc(100dvh - 20px);
}
:global(.dialog-panel.migration-form-panel) {
  width: min(800px, calc(100vw - 20px));
  height: min(600px, calc(100dvh - 20px));
  max-width: none;
  max-height: none;
}
:global(.dialog-panel.provisioning-form-panel) {
  --provision-gutter: 1.5rem;
  --provision-action: #245dcc;
  --provision-action-hover: #1b4bab;
  --provision-accent: #1c52bc;
  --provision-tint: color-mix(in srgb, var(--provision-accent) 8%, var(--card));
  --provision-line: color-mix(in srgb, var(--provision-accent) 32%, var(--border));
  width: min(1330px, calc(100vw - 48px));
  height: min(750px, calc(100dvh - 44px));
  max-width: none;
  max-height: none;
  display: flex;
  flex-direction: column;
  gap: 0;
  overflow: hidden;
  padding: 0;
  border-radius: 1.25rem;
}
:global(.dark .dialog-panel.provisioning-form-panel) {
  --provision-accent: #a3bfff;
  --provision-action: #2d66d9;
  --provision-action-hover: #2356bd;
  --provision-tint: color-mix(in srgb, var(--provision-accent) 12%, var(--card));
}
:global(.provisioning-form-panel .dialog-header) {
  flex: none;
  align-items: center;
  justify-content: flex-start;
  gap: 0.65rem;
  margin: 0;
  padding: 1rem 3.1rem 1rem var(--provision-gutter);
  border-bottom: 1px solid var(--border);
  background: linear-gradient(100deg, var(--provision-tint), var(--card) 80%);
}
:global(.provisioning-form-panel .dialog-header-copy) {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.25rem 1rem;
}
:global(.provisioning-form-panel .dialog-header-copy p:not(.sr-only)) {
  margin: 0;
  color: var(--muted-foreground);
  font-size: 0.79rem;
}
:global(.provisioning-form-panel .dialog-header-icon) {
  display: grid;
  flex: none;
  width: 2.45rem;
  height: 2.45rem;
  place-items: center;
  border-radius: 0.6rem;
  color: var(--provision-accent);
  background: var(--provision-tint);
}
:global(.provisioning-form-panel .dialog-header > :last-child) {
  margin-inline-start: auto;
}
:global(.provisioning-form-panel [data-slot='dialog-close']) {
  top: 1.7rem;
  right: 1.15rem;
}
:global(.dialog-panel.compact-form-panel) {
  width: min(300px, calc(100vw - 20px));
  height: min(300px, calc(100dvh - 20px));
  max-width: none;
  max-height: none;
  gap: 0;
  padding: 14px;
}
:global(.compact-form-panel .dialog-header) {
  margin-bottom: 10px;
}
:global(.compact-form-panel .dialog-form) {
  gap: 8px;
}
@media (max-width: 640px) {
  :global(.dialog-panel.catalog-form-panel) {
    width: calc(100vw - 20px);
  }

  :global(.dialog-panel.provisioning-form-panel) {
    --provision-gutter: 0.85rem;
    width: calc(100vw - 16px);
    height: calc(100dvh - 16px);
  }
  :global(.provisioning-form-panel .dialog-header-copy p) {
    display: none;
  }
}
@media (max-width: 475px) {
  :global(.provisioning-form-panel .dialog-header) {
    flex-wrap: wrap;
    padding: 0.7rem 2.6rem 0.7rem var(--provision-gutter);
  }
  :global(.provisioning-form-panel .dialog-header > :last-child) {
    flex-basis: max-content;
    margin-inline-start: 0;
  }
  :global(.provisioning-form-panel [data-slot='dialog-close']) {
    top: 1.25rem;
    right: 0.85rem;
  }
}
</style>
