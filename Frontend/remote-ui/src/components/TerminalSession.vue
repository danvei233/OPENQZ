<script setup lang="ts">
import { computed, ref, watch, nextTick, onUnmounted } from 'vue'
import {
  Plus,
  EllipsisVertical,
  Ellipsis,
  Keyboard as KeyboardIcon,
  Folder,
  Pointer,
  TextSelect,
  Settings,
  Braces,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowDown,
  House,
  PanelsTopLeft,
  X,
  Copy,
  ClipboardPaste,
  Trash2,
  ChevronDown,
} from 'lucide-vue-next'
import { terminalDock } from '../lib/terminalDock'
import TerminalStrip from './TerminalStrip.vue'
import FloatingFullscreen from './FloatingFullscreen.vue'
import { fullscreenOverlay } from '../lib/fullscreenOverlay'
import TerminalPane from './TerminalPane.vue'
import Keyboard from './Keyboard.vue'
import FullscreenButton from './FullscreenButton.vue'
import type { Device } from '../lib/session'
import { usesTouchInput } from '../lib/inputDevice'
import { encodeKey } from '../lib/shell'

const props = defineProps<{ device: Device; visible: boolean }>()
const emit = defineEmits<{
  home: []
  close: []
  switcher: []
  font: [number]
}>()
const touchInput = usesTouchInput()
const anchor = ref<number | null>(null)
// Percentages in this flex column exclude its safe-area padding.
const spacerHeight = computed(() => {
  if (mode.value === 'keys')
    return 'calc(var(--bar) + max(0px, 100% + var(--edge-top) - var(--rest) + var(--grid) + env(safe-area-inset-bottom)))'
  if (mode.value !== 'kbd')
    return 'calc(var(--bar) + env(safe-area-inset-bottom))'
  if (anchor.value === null) return 'calc(var(--bar) + ' + space.value + 'px)'
  return `calc(var(--bar) + max(0px, 100% + var(--edge-top) - ${anchor.value}px))`
})
const inputPanel = ref<InstanceType<typeof Keyboard>>()
const overlay = fullscreenOverlay()
const { shown } = overlay
function corner(e: PointerEvent) {
  if (e.pointerType !== 'mouse' || e.buttons) return
  const bounds = (e.currentTarget as HTMLElement).getBoundingClientRect()
  overlay.hover(
    e.pointerType,
    e.buttons,
    bounds.right - e.clientX,
    bounds.bottom - e.clientY,
  )
}
let serial = 1
const tabs = ref([1]),
  active = ref(1),
  strip = ref<HTMLElement>(),
  panes = new Map<number, InstanceType<typeof TerminalPane>>()
const ctrl = ref(false),
  alt = ref(false),
  select = ref(false),
  space = ref(0),
  popup = ref(''),
  message = ref('')
const mode = ref<'off' | 'kbd' | 'keys'>('off')
const {
  dock,
  resting,
  bottom: dockBottom,
} = terminalDock(mode, anchor, space, () => props.visible)
const font = computed(() => props.device.fontSize ?? 14)
const labels = [
  'Ctrl',
  'Esc',
  '-',
  '/',
  'ArrowLeft',
  'ArrowUp',
  'ArrowDown',
  'ArrowRight',
  'Alt',
  'Tab',
  'Insert',
  'Delete',
  'Home',
  'Pg Up',
  'Pg Dn',
  'End',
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
  ArrowDown,
  ArrowUp,
}
const pane = () => panes.get(active.value)
const title = computed(() => props.device.name || props.device.host)
function attach(id: number, el: unknown) {
  if (el) panes.set(id, el as InstanceType<typeof TerminalPane>)
  else panes.delete(id)
}
function menu(s: string) {
  popup.value = popup.value === s ? '' : s
}
let fontFrame = 0,
  pendingSize = font.value
function pinch(size: number) {
  pendingSize = size
  if (!fontFrame)
    fontFrame = requestAnimationFrame(() => {
      fontFrame = 0
      if (pendingSize !== font.value) {
        changeFont(pendingSize - font.value)
        notice(pendingSize + ' px')
      }
    })
}
function changeFont(n: number) {
  emit('font', Math.max(8, Math.min(26, font.value + n)))
}
let wheelDelta = 0
let lastWheel = 0
function zoomFont(e: WheelEvent) {
  if (!e.ctrlKey || !e.deltaY) return
  e.preventDefault()
  e.stopPropagation()
  const dy = e.deltaMode ? Math.sign(e.deltaY) * 100 : e.deltaY
  if (e.timeStamp - lastWheel > 180 || wheelDelta * dy < 0) wheelDelta = 0
  lastWheel = e.timeStamp
  wheelDelta += dy
  if (Math.abs(wheelDelta) < 12) return
  const step = -Math.sign(wheelDelta)
  wheelDelta = 0
  const next = Math.min(
    26,
    Math.max(8, (fontFrame ? pendingSize : font.value) + step),
  )
  cancelAnimationFrame(fontFrame)
  fontFrame = 0
  if (next !== font.value) {
    emit('font', next)
    notice(next + ' px')
  }
}
let timer = 0
function notice(s: string) {
  message.value = s
  clearTimeout(timer)
  timer = window.setTimeout(() => (message.value = ''), 1600)
}
function reset(keepKeyboard = false) {
  popup.value = ''
  ctrl.value = alt.value = false
  select.value = false
  if (keepKeyboard && mode.value === 'kbd') return
  mode.value = 'off'
  space.value = 0
}
watch(
  () => props.visible,
  (v) => {
    if (!v) {
      reset()
      overlay.reset()
    } else overlay.reveal()
  },
  { immediate: true },
)
onUnmounted(() => {
  clearTimeout(timer)
  cancelAnimationFrame(fontFrame)
  overlay.reset()
})
function add() {
  if (tabs.value.length >= 8) return notice('最多同时打开 8 个终端')
  reset(true)
  active.value = ++serial
  tabs.value.push(serial)
  nextTick(() => {
    if (strip.value) strip.value.scrollLeft = strip.value.scrollWidth
  })
}
function close(id: number) {
  const i = tabs.value.indexOf(id)
  if (tabs.value.length === 1) return emit('close')
  tabs.value.splice(i, 1)
  if (id === active.value) active.value = tabs.value[Math.max(0, i - 1)]
  reset(true)
}
function open(id: number) {
  if (id === active.value) menu('tab')
  else {
    reset(true)
    active.value = id
  }
}
function keyboard(v: 'off' | 'kbd' | 'keys') {
  popup.value = ''
  if (v === 'kbd') {
    select.value = false
    if (mode.value === 'kbd') {
      inputPanel.value?.focus()
      return
    }
  }
  mode.value = v
  if (v !== 'kbd') space.value = 0
  if (v !== 'kbd') nextTick(() => pane()?.focus())
}
function raw(data: string) {
  pane()?.send(
    data.length === 1 ? encodeKey(data, ctrl.value, alt.value) : data,
  )
  ctrl.value = alt.value = false
}
async function paste() {
  popup.value = ''
  if (!props.device.clipboard) return notice('Clipboard is disabled')
  try {
    const text = await navigator.clipboard.readText()
    if (text) pane()?.paste(text)
  } catch {
    notice('Clipboard unavailable')
  }
}
function key(k: string, mods: string[] = []) {
  if (k === 'Ctrl') {
    ctrl.value = !ctrl.value
    return
  }
  if (k === 'Alt') {
    alt.value = !alt.value
    return
  }
  if (k === 'v' && mods.includes('Ctrl')) {
    void paste()
    return
  }
  raw(encodeKey(k, mods.includes('Ctrl'), mods.includes('Alt')))
}
function insert(s: string) {
  popup.value = ''
  pane()?.send(s)
  if (mode.value === 'kbd') inputPanel.value?.focus()
  else pane()?.focus()
}
function clearScreen() {
  key('l', ['Ctrl'])
  popup.value = ''
}
function toggleSelect() {
  select.value = !select.value
  if (select.value) keyboard('off')
  notice(select.value ? '选择文本' : '触控输入')
}
</script>
<template>
  <section
    class="linux"
    :style="{ '--rest': resting + 'px' }"
    @mousedown.self.prevent
    @wheel.capture="zoomFont"
  >
    <div class="top" @pointerdown.prevent @mousedown.prevent>
      <div
        class="tabs"
        ref="strip"
        data-fullscreen-reveal
        @click.self="overlay.reveal()"
      >
        <button
          v-for="id in tabs"
          :key="id"
          :class="{ active: id === active }"
          @click="open(id)"
        >
          <span>{{ title }}{{ id > 1 ? ' ' + id : '' }}</span
          ><EllipsisVertical
            v-if="id === active"
            :size="14"
            :stroke-width="3"
          />
        </button>
      </div>
      <button class="add" aria-label="新建终端" @click="add">
        <Plus :size="24" />
      </button>
    </div>
    <div
      class="workspace"
      @pointermove.capture="corner"
      @pointerleave="overlay.leave"
    >
      <TerminalPane
        v-for="id in tabs"
        :key="id"
        :ref="(el) => attach(id, el)"
        v-show="active === id"
        :visible="visible && active === id"
        :typing="mode !== 'off'"
        :host="device.host"
        :font="font"
        :select="select"
        :clipboard="device.clipboard"
        @font="pinch"
        @keyboard="keyboard('kbd')"
        @close="close(id)"
        @notice="notice"
      />
      <FloatingFullscreen
        :show-fullscreen="shown"
        @used="overlay.reveal(1600)"
      />
    </div>
    <div ref="dock" class="sshDock" :style="{ bottom: dockBottom }">
      <div
        class="tools"
        data-ime
        @pointerdown.prevent
        @mousedown.prevent
        :class="{ expanded: mode === 'keys' }"
      >
        <button
          aria-label="选择文本"
          :class="{ lit: select }"
          @click="toggleSelect"
        >
          <TextSelect v-if="select" /><Pointer
            v-else
            fill="currentColor"
            :size="19"
          />
        </button>
        <TerminalStrip
          v-show="mode !== 'keys'"
          :ctrl="ctrl"
          :alt="alt"
          @key="key"
          @folder="menu('folder')"
        />
        <template v-if="mode === 'keys'">
          <div class="middle">
            <button aria-label="复制" @click="pane()?.copy()">
              <Copy :size="17" />
            </button>
            <button aria-label="粘贴" @click="paste">
              <ClipboardPaste :size="18" />
            </button>
            <button aria-label="常用命令" @click="menu('commands')">
              <Braces :size="19" :stroke-width="3" />
            </button>
            <button aria-label="常用目录" @click="menu('folder')">
              <Folder fill="currentColor" :size="19" />
            </button>
          </div>
          <button aria-label="终端设置" @click="menu('font')">
            <Settings :size="21" />
          </button>
        </template>
        <button
          v-if="mode === 'off'"
          :aria-label="touchInput ? '打开键盘' : '扩展按键'"
          @click="keyboard(touchInput ? 'kbd' : 'keys')"
        >
          <KeyboardIcon v-if="touchInput" :size="21" />
          <Ellipsis v-else :size="21" :stroke-width="3" />
        </button>
        <button
          v-else
          :class="{ lit: mode === 'keys' }"
          :aria-label="
            mode === 'keys'
              ? touchInput
                ? '返回键盘'
                : '收起面板'
              : '扩展按键'
          "
          @click="
            keyboard(mode === 'keys' ? (touchInput ? 'kbd' : 'off') : 'keys')
          "
        >
          <Ellipsis :size="21" :stroke-width="3" />
        </button>
      </div>
      <Transition name="grid">
        <div
          class="gridkeys"
          data-ime
          v-if="mode === 'keys'"
          @mousedown.prevent
        >
          <button
            v-for="k in labels"
            :key="k"
            :aria-label="k"
            :class="{
              mod: k === 'Ctrl' || k === 'Alt',
              lit: (k === 'Ctrl' && ctrl) || (k === 'Alt' && alt),
            }"
            @click="key(k)"
          >
            <component v-if="arrows[k]" :is="arrows[k]" :size="23" /><template
              v-else
              >{{ k }}</template
            >
          </button>
          <button class="fold" aria-label="收起扩展键" @click="keyboard('off')">
            <ChevronDown />
          </button>
        </div>
      </Transition>
    </div>
    <div class="imeSpacer" :style="{ height: spacerHeight }"></div>
    <Keyboard
      ref="inputPanel"
      v-if="mode === 'kbd'"
      terminal
      @key="key"
      @text="raw"
      @close="keyboard('off')"
      @space="space = $event"
      @edge="anchor = $event"
    />
    <template v-if="popup">
      <div class="shade" @mousedown.prevent @click="popup = ''"></div>
      <div
        class="sheetMenu"
        :class="{ fromTop: popup === 'tab' }"
        :style="
          popup === 'tab'
            ? {}
            : {
                bottom:
                  mode === 'keys'
                    ? 'calc(var(--grid) + var(--bar) + env(safe-area-inset-bottom))'
                    : space + 46 + 'px',
              }
        "
        @mousedown.prevent
      >
        <template v-if="popup === 'tab'">
          <button @click="emit('home')"><House />设备</button>
          <button @click="emit('switcher')"><PanelsTopLeft />会话</button>
          <FullscreenButton v-slot="{ fullscreen }" @click="popup = ''">{{
            fullscreen ? '退出全屏' : '全屏'
          }}</FullscreenButton>
          <button @click="popup = 'font'"><Settings />终端设置</button>
          <button @click="clearScreen"><Trash2 />清屏</button>
          <button @click="close(active)"><X />关闭标签</button>
        </template>
        <template v-else-if="popup === 'font'">
          <div class="fontRow">
            <button @click="changeFont(-1)">A−</button>{{ font }} px<button
              @click="changeFont(1)"
            >
              A+
            </button>
          </div>
          <button @click="popup = ''">完成</button>
        </template>
        <template v-else>
          <button
            v-for="value in popup === 'commands'
              ? ['pwd', 'ls -la', 'uname -a', 'whoami', 'history']
              : ['cd ~', 'cd ..', 'cd /', 'cd /tmp', 'cd /etc']"
            :key="value"
            @click="insert(value)"
          >
            {{ value }}
          </button>
        </template>
      </div>
    </template>
    <div class="notice" v-if="message" style="top: 14%">{{ message }}</div>
  </section>
</template>
<style scoped>
.linux {
  position: absolute;
  inset: 0 var(--edge-right) 0 var(--edge-left);
  display: flex;
  flex-direction: column;
  background: #f8f9fb;
  color: #202022;
  padding-top: var(--edge-top);
  --bar: clamp(38px, 10.6vw, 46px);
  --grid: min(78vw, calc(var(--rest) * 0.39), 345px);
  font:
    clamp(14px, 3.85vw, 17px) Roboto,
    Arial,
    sans-serif;
}
button {
  display: flex;
  align-items: center;
  justify-content: center;
  touch-action: manipulation;
}
button:active {
  background-color: #26384914;
}
.workspace {
  position: relative;
  display: flex;
  flex: 1;
  min-height: 0;
  flex-direction: column;
  overflow: hidden;
}
.workspace :deep(.temporary-fullscreen) {
  bottom: 14px;
  background: #34384de6;
  box-shadow:
    inset 0 0 0 1px #ffffff24,
    0 2px 6px #0003;
}
.top {
  order: -2;
}
.grid-leave-active {
  transition: opacity 145ms ease-out;
  pointer-events: none;
}
.grid-leave-to {
  opacity: 0;
}
@media (prefers-reduced-motion: reduce) {
  .grid-leave-active {
    transition: none;
  }
}
.sshDock {
  height: var(--bar);
  position: fixed;
  inset-inline: var(--edge-left, 0px) var(--edge-right, 0px);
  z-index: 2;
  background: #f8f9fb;
}
.imeSpacer {
  background: #14162a;
  flex-shrink: 0;
}
.top,
.tools,
.tabs,
.middle {
  display: flex;
  align-items: stretch;
}
.top,
.tools {
  height: var(--bar);
  flex-shrink: 0;
}
.tabs {
  flex: 1;
  overflow-x: auto;
  scrollbar-width: none;
  padding: 0 2px;
  gap: 1px;
}
.tabs button {
  padding: 0 8px 0 10px;
  gap: 5px;
  max-width: 68vw;
  flex-shrink: 0;
  position: relative;
  border-radius: 12px 12px 0 0;
  font-size: 1.04em;
}
.tabs span {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.tabs .active {
  background: #14162a;
  color: #2eb779;
}
.add {
  width: min(13.4vw, 58px);
  box-shadow: -2px 0 3px #0003;
  flex-shrink: 0;
}
.tools > button {
  width: 14.285%;
  max-width: 72px;
}
.middle {
  flex: 1;
  box-shadow:
    inset -6px 0 7px -7px #0008,
    inset 6px 0 7px -7px #0009;
  justify-content: center;
}
.middle button {
  width: 20%;
  max-width: 88px;
  position: relative;
}
.expanded .middle button {
  width: 25%;
}
.mod {
  position: relative;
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
  color: #19a596;
}
.lit:after {
  background: currentColor;
}
.gridkeys {
  background: #f8f9fb;
  height: calc(var(--grid) + env(safe-area-inset-bottom));
  padding-bottom: env(safe-area-inset-bottom);
  position: relative;
  display: grid;
  grid-template-columns: repeat(4, min(14.285vw, 80px));
  grid-template-rows: repeat(6, 1fr);
  justify-content: center;
  flex-shrink: 0;
}
.gridkeys .mod:after {
  bottom: 22%;
}
.fold {
  position: absolute;
  bottom: env(safe-area-inset-bottom);
  right: 0;
  height: 40px;
  width: 14%;
}
.shade {
  position: absolute;
  inset: 0;
  z-index: 12;
}
.sheetMenu {
  position: absolute;
  bottom: 47px;
  left: 8px;
  max-height: calc(100% - var(--grid) - var(--bar) - 22px);
  overflow: auto;
  z-index: 13;
  background: white;
  border-radius: 9px;
  box-shadow: 0 3px 18px #0004;
  padding: 5px;
  min-width: 182px;
}
.sheetMenu.fromTop {
  top: calc(var(--bar) + var(--edge-top));
  bottom: auto;
  max-height: 75%;
}
.sheetMenu button {
  width: 100%;
  justify-content: flex-start;
  gap: 14px;
  padding: 10px;
}
.sheetMenu :deep(svg) {
  width: 19px;
  height: 19px;
}
.fontRow {
  display: flex;
  white-space: nowrap;
  align-items: center;
  justify-content: space-between;
}
.fontRow button {
  width: auto;
}
</style>
