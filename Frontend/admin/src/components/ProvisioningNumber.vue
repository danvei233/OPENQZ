<script setup>
import { NumberField, NumberFieldContent, NumberFieldDecrement, NumberFieldIncrement, NumberFieldInput } from '@/components/ui/number-field'

defineProps({
  label: { type: String, required: true },
  min: { type: Number, default: 0 },
  max: { type: Number, required: true },
  step: { type: Number, default: 1 },
  disabled: Boolean,
})
const value = defineModel()
</script>

<template>
  <NumberField v-model="value" :min="min" :max="max" :step="step" :disabled="disabled" :format-options="{ maximumFractionDigits: 3, useGrouping: false }">
    <span class="flex min-w-0 items-center gap-1.5 text-sm font-medium">
      <span v-if="$slots.icon" aria-hidden="true" class="shrink-0 text-[var(--provision-accent)] [&_svg]:size-4"><slot name="icon" /></span>
      {{ label }}
    </span>
    <NumberFieldContent>
      <NumberFieldDecrement type="button" :aria-label="`减少${label}`" />
      <NumberFieldInput :aria-label="label" />
      <NumberFieldIncrement type="button" :aria-label="`增加${label}`" />
    </NumberFieldContent>
  </NumberField>
</template>
