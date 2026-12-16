<script setup lang="ts">
import { ref } from 'vue'
import {
  Folder,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowDown,
} from 'lucide-vue-next'
defineProps<{ ctrl: boolean; alt: boolean }>()
const emit = defineEmits<{ key: [string]; folder: [] }>()
const keys = [
  'Ctrl',
  'Tab',
  'Esc',
  '-',
  '/',
  'ArrowLeft',
  'ArrowUp',
  'ArrowDown',
  'ArrowRight',
  'Alt',
  'Home',
  'End',
  'Pg Up',
  'Pg Dn',
  'Insert',
  'Delete',
  '|',
  ':',
  ';',
  '!',
  '~',
  '@',
  '$',
  '*',
]
const arrows: Record<string, typeof ArrowLeft> = {
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowDown,
}
const rail = ref<HTMLElement>()
let startX = 0,
  left = 0,
  dragging = false,
  pointer: number | undefined
function down(e: PointerEvent) {
  dragging = false
  if (e.pointerType !== 'mouse' || e.button !== 0) return
  pointer = e.pointerId
  startX = e.clientX
  left = rail.value!.scrollLeft
}
function move(e: PointerEvent) {
  if (e.pointerId !== pointer || !e.buttons) return
  const dx = e.clientX - startX
  if (!dragging && Math.abs(dx) < 5) return
  if (!dragging && e.isTrusted) rail.value!.setPointerCapture(e.pointerId)
  dragging = true
  rail.value!.scrollLeft = left - dx
}
function end() {
  pointer = undefined
}
function suppress(e: MouseEvent) {
  if (dragging && e.detail) {
    e.preventDefault()
    e.stopPropagation()
  }
  dragging = false
}
</script>
<template>
  <div
    class="rail"
    ref="rail"
    role="toolbar"
    aria-label="终端快捷键"
    @wheel.prevent="rail!.scrollLeft += $event.deltaX || $event.deltaY"
    @pointerdown="down"
    @pointermove="move"
    @pointercancel="end"
    @pointerup="end"
    @click.capture="suppress"
  >
    <button class="folder" aria-label="常用目录" @click="emit('folder')">
      <Folder fill="currentColor" :size="19" />
    </button>
    <button
      v-for="k in keys"
      :key="k"
      :aria-label="k"
      :class="{
        mod: k === 'Ctrl' || k === 'Alt',
        lit: (k === 'Ctrl' && ctrl) || (k === 'Alt' && alt),
      }"
      @click="emit('key', k)"
    >
      <component v-if="arrows[k]" :is="arrows[k]" :size="21" /><template
        v-else
        >{{ k }}</template
      >
    </button>
  </div>
</template>
<style scoped>
.rail {
  display: flex;
  flex: 1;
  min-width: 0;
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
  touch-action: pan-x;
  overscroll-behavior-x: contain;
  scroll-snap-type: x proximity;
  box-shadow:
    inset -6px 0 7px -7px #0008,
    inset 6px 0 7px -7px #0009;
}
.rail::-webkit-scrollbar {
  display: none;
}
button {
  position: relative;
  display: grid;
  place-items: center;
  flex: 0 0 clamp(45px, 18.4%, 74px);
  touch-action: pan-x;
  scroll-snap-align: start;
  white-space: nowrap;
}
button:active {
  background: #26384914;
}
.folder:after {
  content: '';
  position: absolute;
  right: 0;
  height: 60%;
  width: 1px;
  background: #ccc;
}
.mod:after {
  content: '';
  position: absolute;
  bottom: 13%;
  height: 2px;
  width: 20px;
  background: #818c8d;
}
.lit {
  color: #159582;
}
.lit:after {
  background: currentColor;
}
</style>
