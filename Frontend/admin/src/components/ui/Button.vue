<script setup>
import { Button as ShadcnButton } from './button'
defineOptions({ inheritAttrs: false })
defineProps({ type: { type: String, default: 'button' } })
</script>
<template>
  <ShadcnButton :type="type" v-bind="$attrs"><slot /></ShadcnButton>
</template>
