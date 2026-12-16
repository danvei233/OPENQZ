<script setup lang="ts">
import { Check, ChevronDown, Minus } from 'lucide-vue-next'
import { computed, useId } from 'vue'

import { Checkbox } from './ui/checkbox'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from './ui/collapsible'

interface Permission {
  key: string
  label: string
}

const props = defineProps<{ options: Permission[], disabled?: boolean }>()
const selected = defineModel<string[]>({ required: true })
const id = useId()
const labels: Record<string, string> = {
  'instances': '云主机管理',
  'nodes': '节点管理',
  'customers': '客户管理',
  'resources': '资源目录',
  'tasks': '任务中心',
  'settings': '站点与到期设置',
  'admins': '管理员管理',
  'roles': '权限组管理',
  'audit-logs': '操作日志',
}

const groups = computed(() => {
  const grouped = new Map<string, Permission[]>()
  for (const option of props.options) {
    const scope = option.key.split('.', 1)[0] || option.key
    if (!grouped.has(scope))
      grouped.set(scope, [])
    grouped.get(scope)!.push(option)
  }
  return Array.from(grouped, ([key, options]) => ({
    key,
    label: Object.hasOwn(labels, key) ? labels[key] : key,
    options,
  }))
})
const selectedKeys = computed(() => new Set(selected.value))

function groupState(options: Permission[]) {
  const count = options.filter(option => selectedKeys.value.has(option.key)).length
  return count === options.length ? true : count > 0 ? 'indeterminate' : false
}

function toggle(permissions: Permission[], checked: boolean | 'indeterminate') {
  if (props.disabled)
    return
  const next = new Set(selected.value)
  for (const { key } of permissions) {
    if (checked === true)
      next.add(key)
    else
      next.delete(key)
  }
  selected.value = [...next]
}
</script>

<template>
  <div class="space-y-2">
    <Collapsible
      v-for="group in groups" :key="group.key" v-slot="{ open }"
      default-open class="rounded-md border border-border"
    >
      <div class="flex items-center gap-2 rounded-t-md bg-muted/40 px-3 py-1.5">
        <Checkbox
          type="button" :model-value="groupState(group.options)" :disabled="disabled" :aria-label="`选择${group.label}全部权限`"
          @update:model-value="toggle(group.options, $event)"
        >
          <Minus v-if="groupState(group.options) === 'indeterminate'" class="size-3.5" aria-hidden="true" />
          <Check v-else class="size-3.5" aria-hidden="true" />
        </Checkbox>
        <CollapsibleTrigger
          type="button" class="flex min-w-0 flex-1 items-center justify-between gap-2 rounded-sm py-1 text-left text-sm font-medium focus-visible:ring-2 focus-visible:ring-ring"
          :aria-label="`${open ? '折叠' : '展开'}${group.label}权限`"
        >
          {{ group.label }}
          <ChevronDown class="size-4 shrink-0 text-muted-foreground transition-transform" :class="{ 'rotate-180': open }" aria-hidden="true" />
        </CollapsibleTrigger>
      </div>
      <CollapsibleContent>
        <div class="grid gap-2 px-3 py-2.5 sm:grid-cols-2">
          <div v-for="permission in group.options" :key="permission.key" class="flex items-center gap-2 text-sm">
            <Checkbox
              :id="`${id}-${permission.key}`" type="button"
              :model-value="selectedKeys.has(permission.key)" :disabled="disabled" :aria-label="permission.label"
              @update:model-value="toggle([permission], $event)"
            />
            <label :for="`${id}-${permission.key}`" class="cursor-pointer">{{ permission.label }}</label>
          </div>
        </div>
      </CollapsibleContent>
    </Collapsible>
  </div>
</template>
