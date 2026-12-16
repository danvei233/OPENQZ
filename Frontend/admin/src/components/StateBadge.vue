<script setup>
import { computed } from 'vue'

import { instanceStateLabels, taskStateLabels } from '../lib/display.js'
import Badge from './ui/Badge.vue'

const props = defineProps({ state: String, task: Boolean })
const tones = { running: 'positive', ready: 'positive', succeeded: 'positive', pending: 'pending', unknown: 'pending', provisioning: 'pending', creating: 'pending', reinstalling: 'pending', recreating: 'pending', migrating: 'pending', failed: 'negative' }
const label = computed(() => (props.task ? taskStateLabels : instanceStateLabels)[props.state] || props.state || '未知')
</script>

<template>
  <Badge :tone="tones[state]">
    <span aria-hidden="true" class="size-1.5 rounded-full bg-current" />{{ label }}
  </Badge>
</template>
