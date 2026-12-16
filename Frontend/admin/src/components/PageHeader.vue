<script setup>
import { RefreshCw } from 'lucide-vue-next'

import Button from './ui/Button.vue'

defineProps({ icon: [Object, Function], title: { type: String, required: true }, description: String, busy: Boolean, label: { type: String, default: '资源管理' } })
defineEmits(['refresh'])
</script>

<template>
  <header class="page-header">
    <div>
      <h1 class="flex items-center gap-2">
        <component :is="icon" v-if="icon" class="size-4 text-muted-foreground" aria-hidden="true" />{{ title }}
      </h1>
      <p v-if="description">
        {{ description }}
      </p>
    </div>
    <div class="page-actions">
      <Button variant="outline" :disabled="busy" @click="$emit('refresh')">
        <RefreshCw :class="{ 'animate-spin': busy }" />刷新
      </Button>
      <slot />
    </div>
  </header>
</template>
