<script setup>
import { computed } from 'vue'

import { Badge as ShadcnBadge } from './badge'
defineOptions({ inheritAttrs: false })
const props = defineProps({ tone: { type: String, default: 'neutral' } })
const tones = {
  neutral: { variant: 'secondary', class: 'text-muted-foreground' },
  positive: { variant: 'secondary', class: 'bg-[var(--qz-success-bg)] text-[var(--qz-success)]' },
  pending: { variant: 'outline', class: '' },
  negative: { variant: 'destructive', class: '' },
  accent: { variant: 'secondary', class: '' },
}
const style = computed(() => tones[props.tone] || tones.neutral)
</script>
<template>
  <ShadcnBadge :variant="style.variant" :class="['rounded-full', style.class]" v-bind="$attrs"><slot /></ShadcnBadge>
</template>
