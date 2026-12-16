<script setup>
import { useSortable } from '@vueuse/integrations/useSortable'
import { ChevronDown, GripVertical, Layers, RefreshCw, X } from 'lucide-vue-next'
import { computed, nextTick, ref, watch } from 'vue'

import { Button } from './ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from './ui/dropdown-menu'
import { Tabs, TabsList, TabsTrigger } from './ui/tabs'

const props = defineProps({
  tabs: { type: Array, required: true },
  activeKey: { type: String, required: true },
})
const emit = defineEmits(['activate', 'close', 'reorder', 'refresh', 'closeOthers', 'closeAll'])
const root = ref(null)
const tablist = computed(() => root.value?.querySelector('[role="tablist"]'))
const pinnedKey = computed(() => props.tabs[0]?.key)
const canCloseOthers = computed(() => props.tabs.length > (props.activeKey === pinnedKey.value ? 1 : 2))
const status = ref('')
const dragging = ref(false)
const motionPreference = typeof window === 'undefined' ? null : window.matchMedia('(prefers-reduced-motion: reduce)')

// SortableJS mutates the DOM itself; give the tab nodes back to Vue before updating application state.
useSortable(tablist, () => props.tabs, {
  draggable: '.is-movable',
  handle: '.work-tab-grip',
  direction: 'horizontal',
  animation: motionPreference?.matches ? 0 : 140,
  ghostClass: 'work-tab-ghost',
  dragClass: 'work-tab-drag',
  chosenClass: 'work-tab-chosen',
  forceFallback: true,
  fallbackTolerance: 4,
  scroll: true,
  scrollSensitivity: 38,
  scrollSpeed: 9,
  onStart: () => { dragging.value = true },
  onMove: event => event.related.dataset.tabKey !== pinnedKey.value,
  onUpdate: ({ oldIndex, newIndex, item, from }) => {
    if (!Number.isInteger(oldIndex) || !Number.isInteger(newIndex))
      return
    const key = item.dataset.tabKey
    const targetKey = props.tabs[newIndex]?.key
    item.remove()
    from.insertBefore(item, from.children[oldIndex] ?? null)
    reorder(key, targetKey)
  },
  onEnd: () => { dragging.value = false },
})

function findTrigger(key) {
  return [...(tablist.value?.querySelectorAll('[role="tab"]') || [])]
    .find(trigger => trigger.id === `workspace-tab-${key}`)
}

function reveal(key) {
  const list = tablist.value
  const tab = findTrigger(key)?.parentElement
  if (!list || !tab || list.scrollWidth <= list.clientWidth)
    return
  const listRect = list.getBoundingClientRect()
  const tabRect = tab.getBoundingClientRect()
  if (tabRect.left < listRect.left)
    list.scrollLeft -= listRect.left - tabRect.left + 4
  else if (tabRect.right > listRect.right)
    list.scrollLeft += tabRect.right - listRect.right + 4
}

watch(() => [props.activeKey, props.tabs.length], () => {
  if (!dragging.value)
    reveal(props.activeKey)
}, { flush: 'post' })

function reorder(key, targetKey) {
  if (!key || !targetKey || key === targetKey || pinnedKey.value === key || pinnedKey.value === targetKey)
    return
  const title = props.tabs.find(tab => tab.key === key)?.title
  const position = props.tabs.findIndex(tab => tab.key === targetKey) + 1
  emit('reorder', key, targetKey)
  status.value = `${title}已移动至第 ${position} 个标签页`
  nextTick(() => reveal(key))
}

function handleKeys(event, key) {
  if (key === pinnedKey.value)
    return
  if (event.key === 'Delete' && !event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey) {
    event.preventDefault()
    const index = props.tabs.findIndex(tab => tab.key === key)
    const focusKey = key === props.activeKey ? props.tabs[index - 1]?.key : props.activeKey
    emit('close', key)
    nextTick(() => findTrigger(focusKey)?.focus())
  }
  else if (event.altKey && event.shiftKey && !event.ctrlKey && !event.metaKey && ['ArrowLeft', 'ArrowRight'].includes(event.key)) {
    event.preventDefault()
    const index = props.tabs.findIndex(tab => tab.key === key)
    const target = props.tabs[index + (event.key === 'ArrowLeft' ? -1 : 1)]
    reorder(key, target?.key)
    nextTick(() => findTrigger(key)?.focus())
  }
}
</script>

<template>
  <nav ref="root" class="work-tabs" aria-label="后台工作区">
    <Tabs :model-value="activeKey" activation-mode="manual" class="work-tabs-root" @update:model-value="emit('activate', $event)">
      <TabsList class="work-tabs-list" aria-label="已打开页面">
        <div
          v-for="tab in tabs" :key="tab.key" :data-tab-key="tab.key" class="work-tab-item"
          :class="{ 'is-active': activeKey === tab.key, 'is-movable': pinnedKey !== tab.key }"
        >
          <span v-if="pinnedKey !== tab.key" class="work-tab-grip" title="拖动排序" aria-hidden="true"><GripVertical /></span>
          <TabsTrigger :value="tab.key" class="work-tab-trigger" as-child>
            <button
              :id="`workspace-tab-${tab.key}`" type="button"
              :title="tab.title" :aria-controls="`workspace-pane-${tab.key}`"
              :aria-keyshortcuts="pinnedKey !== tab.key ? 'Delete Alt+Shift+ArrowLeft Alt+Shift+ArrowRight' : undefined"
              @keydown="handleKeys($event, tab.key)"
            >
              <span>{{ tab.title }}</span>
            </button>
          </TabsTrigger>
          <Button
            v-if="pinnedKey !== tab.key" variant="ghost" size="icon-sm" class="work-tab-close"
            :title="`关闭 ${tab.title}`" :aria-label="`关闭 ${tab.title}`" @click="emit('close', tab.key)"
          >
            <X />
          </Button>
        </div>
      </TabsList>
    </Tabs>
    <span class="sr-only" aria-live="polite" aria-atomic="true">{{ status }}</span>
    <div class="workspace-tab-actions" role="group" aria-label="标签页操作">
      <Button variant="ghost" size="icon-sm" title="刷新当前标签页" aria-label="刷新当前标签页" @click="emit('refresh')">
        <RefreshCw />
      </Button>
      <Button variant="ghost" size="icon-sm" title="关闭其他标签页" aria-label="关闭其他标签页" :disabled="!canCloseOthers" @click="emit('closeOthers')">
        <Layers />
      </Button>
      <Button variant="ghost" size="icon-sm" title="关闭全部标签页" aria-label="关闭全部标签页" :disabled="tabs.length <= 1" @click="emit('closeAll')">
        <X />
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger as-child>
          <Button variant="ghost" size="icon-sm" title="已打开页面" aria-label="已打开页面">
            <ChevronDown />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" class="max-h-[60vh] min-w-44 max-w-[75vw] overflow-y-auto">
          <DropdownMenuItem v-for="tab in tabs" :key="tab.key" :class="{ 'bg-accent': tab.key === activeKey }" @select="emit('activate', tab.key)">
            <span class="truncate">{{ tab.title }}</span>
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem :disabled="activeKey === pinnedKey" @select="emit('close', activeKey)">
            关闭当前标签页
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  </nav>
</template>

<style scoped>
.work-tabs {
  display: flex;
  height: 44px;
  flex: 0 0 auto;
  align-items: center;
  gap: 6px;
  padding: 0 8px;
  border-bottom: 1px solid var(--border);
  background: var(--background);
}
.work-tabs-root {
  flex: 1;
  min-width: 0;
}
.work-tabs-list {
  display: flex;
  width: 100%;
  height: auto;
  justify-content: flex-start;
  gap: 4px;
  padding: 3px;
  overflow-x: auto;
  border-radius: 0;
  scrollbar-width: none;
  background: transparent;
}
.work-tabs-list::-webkit-scrollbar {
  display: none;
}
.work-tab-item {
  display: flex;
  height: 34px;
  flex: 0 0 auto;
  align-items: center;
  border: 1px solid transparent;
  border-radius: 6px;
}
.work-tab-item:hover,
.work-tab-item.is-active,
.work-tab-chosen,
.work-tab-drag {
  border-color: var(--border);
  background: var(--accent);
}
.work-tab-ghost {
  opacity: 0.35;
}
.work-tab-grip {
  display: grid;
  width: 23px;
  height: 100%;
  place-items: center;
  color: var(--muted-foreground);
  cursor: grab;
  touch-action: none;
}
.work-tab-grip svg {
  width: 15px;
  height: 15px;
  pointer-events: none;
}
.work-tab-chosen .work-tab-grip {
  cursor: grabbing;
}
.work-tab-trigger {
  height: 30px;
  min-width: 0;
  max-width: 12rem;
  padding: 0 10px;
  background: transparent !important;
  box-shadow: none !important;
}
.work-tab-trigger span {
  overflow: hidden;
  text-overflow: ellipsis;
}
.is-movable .work-tab-trigger {
  padding-left: 2px;
}
.work-tab-close {
  width: 26px;
  height: 26px;
  margin: 0 3px;
  color: var(--muted-foreground);
}
.work-tab-close:hover,
.work-tab-close:focus-visible {
  background: var(--background);
  color: var(--foreground);
}
.work-tab-close svg,
.workspace-tab-actions svg {
  width: 15px;
  height: 15px;
}
.workspace-tab-actions {
  display: flex;
  flex: none;
  gap: 2px;
  padding-left: 5px;
  border-left: 1px solid var(--border);
}
@media (max-width: 480px) {
  .work-tabs {
    padding-left: 2px;
  }
  .work-tab-trigger {
    max-width: 7.5rem;
  }
}
</style>
