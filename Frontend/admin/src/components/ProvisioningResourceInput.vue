<script setup>
import { computed } from 'vue'

import { NumberField, NumberFieldContent, NumberFieldDecrement, NumberFieldIncrement, NumberFieldInput } from '@/components/ui/number-field'
import { Slider } from '@/components/ui/slider'

const props = defineProps({
  label: { type: String, required: true },
  icon: { type: Function, required: true },
  min: { type: Number, required: true },
  max: { type: Number, required: true },
  sliderMax: { type: Number, required: true },
  step: { type: Number, default: 1 },
  disabled: Boolean,
})
const value = defineModel()
const sliderValue = computed(() => [Math.max(props.min, Math.min(props.sliderMax, Number(value.value) || 0))])

function slide(next) {
  if (Number.isFinite(next?.[0]))
    value.value = next[0]
}
</script>

<template>
  <div class="resource-input">
    <span class="resource-label"><component :is="icon" aria-hidden="true" />{{ label }}</span>
    <div class="resource-controls">
      <div :aria-label="`${label}拖动条`" role="group" class="min-w-0">
        <Slider
          :model-value="sliderValue" :min="min" :max="sliderMax" :step="step" :disabled="disabled"
          @update:model-value="slide"
        />
      </div>
      <NumberField v-model="value" :min="min" :max="max" :step="step" :disabled="disabled" :format-options="{ maximumFractionDigits: 3, useGrouping: false }">
        <NumberFieldContent class="resource-number">
          <NumberFieldDecrement type="button" :aria-label="`减少${label}`" />
          <NumberFieldInput :aria-label="label" />
          <NumberFieldIncrement type="button" :aria-label="`增加${label}`" />
        </NumberFieldContent>
      </NumberField>
    </div>
  </div>
</template>

<style scoped>
.resource-input {
  display: grid;
  min-width: 0;
  gap: 0.45rem;
  padding: 0.65rem 0.75rem;
  border-radius: 0.55rem;
  background: var(--provision-surface);
}
.resource-label {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  font-size: 0.8125rem;
  font-weight: 600;
}
.resource-label svg {
  width: 1rem;
  height: 1rem;
  color: var(--provision-accent);
}
.resource-controls {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 0.65rem;
}
.resource-number {
  width: 6rem;
  background: var(--card);
}
.resource-controls :deep([data-slot='slider-track']) {
  background: var(--provision-line);
}
.resource-controls :deep([data-slot='slider-range']) {
  background: var(--provision-action);
}
.resource-controls :deep([data-slot='slider-thumb']) {
  border-color: var(--provision-action);
  color: var(--provision-accent);
}
</style>
