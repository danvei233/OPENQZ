<script setup>
import { Monitor, Moon, Sun } from 'lucide-vue-next'

import { ToggleGroup, ToggleGroupItem } from './ui/toggle-group'

const mode = defineModel({ type: String, required: true })
const options = [
  { value: 'dark', label: '切换暗色模式', icon: Moon },
  { value: 'light', label: '切换浅色模式', icon: Sun },
  { value: 'auto', label: '跟随系统主题', icon: Monitor },
]
</script>

<template>
  <ToggleGroup
    :model-value="mode"
    type="single"
    size="sm"
    :spacing="1"
    aria-label="界面外观"
    class="rounded-lg bg-muted p-0.5"
    @update:model-value="(value) => typeof value === 'string' && value && (mode = value)"
  >
    <ToggleGroupItem
      v-for="option in options"
      :key="option.value"
      :value="option.value"
      :aria-label="option.label"
      :title="option.label"
      class="size-7 rounded-md p-0 text-muted-foreground hover:text-foreground data-[state=on]:bg-background data-[state=on]:text-foreground data-[state=on]:shadow-xs"
    >
      <component :is="option.icon" />
    </ToggleGroupItem>
  </ToggleGroup>
</template>
