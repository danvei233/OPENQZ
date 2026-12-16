<script setup lang="ts">
import { RotateCcw, Search } from 'lucide-vue-next'

import Button from './ui/Button.vue'

defineProps({ busy: Boolean })
defineEmits(['search', 'reset'])
</script>

<template>
  <form class="catalog-search" role="search" @submit.prevent="$emit('search')">
    <slot />
    <Button type="submit" :disabled="busy">
      <Search />查询
    </Button>
    <Button type="button" variant="outline" @click="$emit('reset')">
      <RotateCcw />重置
    </Button>
  </form>
  <div v-if="$slots.actions" class="catalog-actions">
    <slot name="actions" />
  </div>
</template>

<style scoped>
.catalog-search,
.catalog-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: end;
  gap: 8px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.catalog-search :deep([data-slot='input']),
.catalog-search :deep([data-slot='native-select']) {
  min-width: 110px;
  width: auto;
}
</style>
