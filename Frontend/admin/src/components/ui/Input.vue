<script setup>
import { Input as ShadcnInput } from './input'
defineOptions({ inheritAttrs: false })
const model = defineModel()
</script>
<template>
  <ShadcnInput v-model="model" v-bind="$attrs" />
</template>
