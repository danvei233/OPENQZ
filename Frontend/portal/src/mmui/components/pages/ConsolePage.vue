<template>
  <section class="console-page">
    <a-flex class="page-heading" align="center" justify="space-between" :gap="8" wrap="wrap">
      <h1>{{ title }}</h1>
      <a-flex v-if="$slots.summary" class="summary" align="center" :gap="12">
        <slot name="summary" />
      </a-flex>
    </a-flex>
    <slot />
  </section>
</template>

<script setup>
defineProps({ title: { type: String, required: true } })
</script>

<style scoped>
.console-page {
  container: console-page / inline-size;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  margin: 8px;
  gap: var(--mmui-space-2);
  color: var(--mmui-card-title);
  --inset: var(--mmui-card-padding);
}
.page-heading { min-height: 54px; margin-bottom: 2px; }
h1 {
  margin: 0;
  padding-left: 8px;
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-hero-title);
  font-weight: var(--mmui-text-headline-weight);
  line-height: var(--mmui-line-height-page);
}
.summary {
  min-height: 42px;
  max-width: 100%;
  padding: 0 14px;
  margin-left: auto;
  border: 1px solid var(--mmui-shell-border);
  border-radius: 999px;
  background: rgba(255, 255, 255, .02);
  font-size: var(--mmui-font-size-footnote);
  color: var(--mmui-text-soft);
}
.summary :deep(.ant-btn) { width: 32px; min-width: 32px; height: 32px; color: var(--mmui-text-soft); }
.console-page :deep(.ant-card) { min-width: 0; }
.console-page :deep(.ant-card-head) {
  padding: 0 var(--inset);
  min-height: var(--mmui-card-head-height);
  border-color: var(--mmui-shell-border);
}
.console-page :deep(.ant-card-head-title) {
  display: flex;
  align-items: center;
  gap: 10px;
  color: var(--mmui-card-title);
  font-size: var(--mmui-font-size-title);
  font-weight: var(--mmui-text-headline-weight);
}
.console-page :deep(.ant-card-head-title img) { width: 28px; height: 28px; object-fit: contain; }
.console-page :deep(.ant-card-body) { padding: var(--inset); }
@media (max-width: 1023px) {
  h1 { padding-left: 0; }
  .summary { min-height: 38px; padding: 0 12px; }
}
@media (max-width: 620px) {
  .console-page { margin-inline: 0; --inset: var(--mmui-card-padding-sm); }
  .console-page :deep(.ant-card-head) { min-height: 54px; }
}
</style>
