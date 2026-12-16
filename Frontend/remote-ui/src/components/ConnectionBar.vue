<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { Pin, PinOff, ZoomIn, ZoomOut } from 'lucide-vue-next'
import Glyph from './Glyph.vue'
import { barFraction, limit } from '../lib/session'

const props = defineProps<{
  width: number
  zoomed: boolean
  keyboard: boolean
  visible: boolean
  autoHide: boolean
  desktopControls: boolean
}>()
const emit = defineEmits<{ zoom: []; switcher: []; keyboard: []; reveal: []; pin: [] }>()
const bar = ref<HTMLElement>()
const barWidth = ref(135)
const ratio = ref(0.5)
const grabbed = ref(false)
const folded = ref(false)
const tucked = ref(false)
const hidden = computed(() => folded.value || tucked.value)
const travel = computed(() => Math.max(0, props.width - barWidth.value - 8))
const position = computed(() => 4 + ratio.value * travel.value)
const observer = new ResizeObserver(() => {
  if (bar.value?.offsetWidth) barWidth.value = bar.value.offsetWidth
})
onMounted(() => observer.observe(bar.value!))
onUnmounted(() => {
  observer.disconnect()
  clearTimeout(hideTimer)
  clearTimeout(pinTimer)
  document.removeEventListener('pointermove', outside, true)
})

let active: number | undefined
let hideTimer: number | undefined
let pinTimer: number | undefined
const showPin = ref(false)
function clearPin() {
  cancelOffer()
  showPin.value = false
}
function cancelOffer() {
  clearTimeout(pinTimer)
}
function offerPin(e: PointerEvent) {
  if (!props.desktopControls || e.pointerType !== 'mouse' || e.buttons) return
  clearTimeout(pinTimer)
  pinTimer = window.setTimeout(() => {
    if (active === undefined && !hidden.value) showPin.value = true
  }, 750)
}
function scheduleHide(delay = 650) {
  clearTimeout(hideTimer)
  if (!props.visible || !props.autoHide || props.keyboard || folded.value) return
  hideTimer = window.setTimeout(() => {
    if (!folded.value && active === undefined && !bar.value?.matches(':hover, :focus-within')) {
      clearPin()
      tucked.value = true
    }
  }, delay)
}
function reveal() {
  clearTimeout(hideTimer)
  tucked.value = false
}
function enter(e: PointerEvent) {
  if (!props.autoHide || e.pointerType !== 'mouse' || e.buttons) return
  reveal()
  folded.value = false
  // A browser may skip pointerleave when the hovered tab disappears.
  document.addEventListener('pointermove', outside, true)
}
function outside(e: PointerEvent) {
  if (e.pointerType === 'mouse' && !bar.value?.contains(e.target as Node)) leave()
}
function leave() {
  document.removeEventListener('pointermove', outside, true)
  clearPin()
  scheduleHide()
}
watch(
  () => [props.visible, props.autoHide, props.keyboard, props.desktopControls],
  () => {
    reveal()
    clearPin()
    if (props.autoHide) folded.value = false
    scheduleHide(2600)
  },
  { immediate: true },
)
let startX = 0,
  startY = 0,
  initial = 0.5
let axis: 'x' | 'y' | undefined
let grip = false
function begin(e: PointerEvent) {
  if (active !== undefined || e.button !== 0) return
  clearPin()
  active = e.pointerId
  startX = e.clientX
  startY = e.clientY
  initial = ratio.value
  axis = undefined
  const el = e.target as HTMLElement
  grip = el.classList.contains('grip')
  try {
    el.setPointerCapture(e.pointerId)
  } catch {
    // Some embedded browsers only provide implicit capture.
  }
}
function drag(e: PointerEvent) {
  if (active !== e.pointerId) return
  const dx = e.clientX - startX
  const dy = e.clientY - startY
  if (!axis && Math.max(Math.abs(dx), Math.abs(dy)) >= 6)
    axis = Math.abs(dy) > Math.abs(dx) ? 'y' : 'x'
  if (axis === 'x' && (grip || folded.value)) {
    grabbed.value = true
    ratio.value = barFraction(initial, dx, travel.value)
  }
}
function cancel(e: PointerEvent) {
  if (active !== e.pointerId) return
  active = undefined
  grabbed.value = false
  scheduleHide()
}
function end(e: PointerEvent) {
  if (active !== e.pointerId) return
  drag(e)
  cancel(e)
  const dy = e.clientY - startY
  if (axis === 'y') {
    if (dy <= -11) folded.value = true
    if (dy >= 11) folded.value = false
  } else if (!axis) {
    // Fullscreen transitions can consume the compatibility click on touch.
    if (folded.value) folded.value = false
    else if (grip) emit('switcher')
  }
}
function blockSwipeClick(e: MouseEvent) {
  if (axis && e.detail) {
    e.preventDefault()
    e.stopPropagation()
  }
}
function nudge(direction: number) {
  ratio.value = limit(
    ratio.value + (direction * 24) / Math.max(1, travel.value),
    0,
    1,
  )
}
</script>
<template>
  <div
    class="connection"
    ref="bar"
    :class="{ grabbed, folded, tucked, 'auto-hide': autoHide }"
    :style="{ transform: 'translate3d(' + position + 'px,0,0)' }"
    data-fullscreen-reveal
    @pointerenter="enter"
    @pointerleave="leave"
    @focusin="reveal"
    @focusout="scheduleHide()"
    @pointerdown.prevent="begin"
    @pointermove="drag"
    @pointerup="end"
    @pointercancel="cancel"
    @lostpointercapture="cancel"
    @click.capture="blockSwipeClick"
    @click.self="emit('reveal')"
    @mousedown.prevent
    @contextmenu.prevent
    @keydown.up.prevent.stop="folded = true"
    @keydown.down.prevent.stop="folded = false"
  >
    <button
      class="tool"
      :inert="hidden"
      :aria-label="zoomed ? '缩小' : '放大'"
      @click="emit('zoom')"
    >
      <component
        :is="zoomed ? ZoomOut : ZoomIn"
        :size="27"
        :stroke-width="1.9"
      />
    </button>
    <button
      class="tool grip"
      :inert="hidden"
      aria-label="Windows · 会话切换"
      @pointerenter="offerPin"
      @pointerleave="cancelOffer"
      @click.stop.prevent="$event.detail === 0 && emit('switcher')"
      @keydown.left.prevent.stop="nudge(-1)"
      @keydown.right.prevent.stop="nudge(1)"
    >
      <Glyph name="win" :size="22" />
    </button>
    <div
      v-if="showPin && !hidden"
      class="pin-slot"
      @pointerdown.stop.prevent
      @pointerup.stop
      @click.stop
    >
      <button class="pin" :aria-label="autoHide ? '固定顶部工具栏' : '取消固定顶部工具栏'"
        :title="autoHide ? '固定顶部工具栏' : '取消固定顶部工具栏'"
        @click="emit('pin')">
        <component :is="autoHide ? Pin : PinOff" :size="17" />
      </button>
    </div>
    <button
      class="tool"
      :inert="hidden"
      aria-label="键盘"
      data-ime
      :aria-expanded="keyboard"
      @click="emit('keyboard')"
    >
      <Glyph name="keyboard" :size="30" />
    </button>
    <button
      v-if="tucked"
      class="edge-tab"
      aria-label="显示顶部工具栏"
      @click.stop="reveal(); scheduleHide(2600)"
    />
    <button
      v-if="folded"
      class="handle"
      aria-label="展开控制栏"
      title="轻点或下滑展开，左右拖动移位"
      @click.stop.prevent="$event.detail === 0 && (folded = false)"
      @keydown.left.prevent.stop="nudge(-1)"
      @keydown.right.prevent.stop="nudge(1)"
    />
  </div>
</template>
<style scoped>
.connection {
  --radius: 12px;
  --bar-top: calc(var(--edge-top) + clamp(5px, 1.1vmin, 12px));
  position: absolute;
  top: var(--bar-top);
  left: 0;
  z-index: 4;
  display: flex;
  gap: 9px;
  padding: 0 7.5px;
  color: #242424;
  touch-action: none;
  user-select: none;
  will-change: transform;
}
.auto-hide {
  transition: translate 240ms cubic-bezier(.22,.75,.25,1);
}
.auto-hide.tucked {
  translate: 0 calc(-100% - var(--bar-top));
}
.tucked::before {
  box-shadow: none !important;
}
/* Bridge the gap while the pointer moves from the white tab to a tool. */
.auto-hide:not(.folded):not(.tucked)::after {
  content: '';
  position: absolute;
  inset: calc(-1 * var(--bar-top)) 0 100%;
}
.edge-tab {
  position: absolute;
  top: 100%;
  left: 50%;
  transform: translateX(-50%);
  width: 84px;
  height: 14px;
}
.edge-tab::before {
  content: '';
  width: 60px;
  height: 4px;
  border-radius: 8px;
  background: white;
  box-shadow: 0 1px 5px #0009, 0 0 1px #0009;
}
.pin-slot {
  position: absolute;
  left: 50%;
  top: 100%;
  transform: translateX(-50%);
  padding: 7px 10px;
  animation: pin-in 160ms ease-out;
}
.pin {
  width: 34px;
  height: 34px;
  border-radius: 50%;
  background: #fafafa;
  box-shadow: 0 2px 9px #0004;
}
.pin:hover { color: #0965b2; background: #e5f2ff; }
@keyframes pin-in {
  from { opacity: 0; translate: 0 -8px; }
}
/* Only the visible shell contracts. Its center stays put, even at the edges. */
.connection::before {
  content: '';
  position: absolute;
  pointer-events: none;
  inset: 0;
  border-radius: var(--radius);
  background: #f5f5f5f2;
  backdrop-filter: blur(9px);
  box-shadow:
    0 1px 3px #10172221,
    0 4px 14px #10172229,
    inset 0 0 0 1px #141a2410;
  transition:
    inset 165ms cubic-bezier(0.22, 0.76, 0.2, 1),
    border-radius 160ms,
    box-shadow 130ms;
}
button {
  display: grid;
  place-items: center;
  touch-action: none;
}
.tool {
  width: 34px;
  height: 37px;
  position: relative;
  transition:
    opacity 115ms 50ms,
    transform 165ms cubic-bezier(0.22, 0.76, 0.2, 1);
}
/* Fill each complete third, including padding, without taking the gap's taps. */
.tool::before {
  content: '';
  pointer-events: none;
  position: absolute;
  inset: 0 -4.5px;
  transition: background-color 100ms;
}
.tool:first-child::before {
  left: -7.5px;
  border-radius: var(--radius) 0 0 var(--radius);
}
.tool:nth-of-type(3)::before {
  right: -7.5px;
  border-radius: 0 var(--radius) var(--radius) 0;
}
.grip {
  color: #050505;
  cursor: grab;
}
button :deep(svg) {
  pointer-events: none;
}
.folded {
  pointer-events: none;
}
.folded::before {
  inset: 0 calc(50% - 34px) calc(100% - 15px);
  border-radius: 20px;
}
.folded .tool {
  opacity: 0;
  transform: translateY(-9px) scale(0.72);
  transition:
    opacity 75ms,
    transform 125ms;
  pointer-events: none;
}
.handle {
  pointer-events: auto;
  position: absolute;
  left: calc(50% - 40px);
  width: 80px;
  top: -4px;
  height: 32px;
  border-radius: 16px;
}
.handle::before {
  content: '';
  position: absolute;
  top: 9.5px;
  width: 44px;
  height: 4px;
  background: #35373b;
  border-radius: 10px;
  pointer-events: none;
  animation: lineIn 140ms ease-out;
}
@keyframes lineIn {
  from {
    opacity: 0;
    transform: scaleX(0.45);
  }
}
.grabbed button {
  cursor: grabbing;
}
.grabbed::before {
  box-shadow:
    0 2px 5px #0002,
    0 6px 18px #0003;
}
@media (hover: hover) {
  .tool:hover::before {
    background: #10172219;
  }
  .handle:hover::before {
    background: #1468b8;
  }
}
.tool:active::before {
  background: #10172228;
}
@media (min-width: 750px) and (min-height: 540px) {
  .connection {
    --bar-top: calc(var(--edge-top) + 14px);
    --radius: 14px;
  }
  .tool {
    width: 45px;
    height: 46px;
  }
  .tool :deep(svg) {
    transform: scale(1.12);
  }
}
@media (prefers-reduced-motion: reduce) {
  .auto-hide,
  .connection::before,
  .tool,
  .folded .tool,
  .tool::before {
    transition: none;
  }
  .pin-slot, .handle::before {
    animation: none;
  }
}
</style>
