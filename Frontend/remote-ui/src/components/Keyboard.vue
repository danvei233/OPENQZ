<script setup lang="ts">
import { ref, onMounted, onBeforeUnmount, nextTick } from 'vue'
import {
  ChevronDown,
  ChevronUp,
  ChevronRight,
  ChevronLeft,
  Delete,
  CornerDownLeft,
  Mouse,
  Camera,
  Upload,
} from 'lucide-vue-next'
import Glyph from './Glyph.vue'
import { usesTouchInput } from '../lib/inputDevice'
import { fullscreen } from '../lib/fullscreen'
import { floatingKeyboard, sessionPolicy } from '../lib/keyboardDock'
import { keyboardSwap } from '../lib/keyboardSwap'
import {
  keyboardGeometry,
  navigation,
  numbers,
  modifierKeys,
  shortcutKeys,
} from '../lib/session'
defineProps<{ terminal?: boolean; canUpload?: boolean }>()
const emit = defineEmits<{
  upload: []
  key: [string, string[]]
  text: [string]
  close: []
  right: []
  space: [number]
  boundary: [top: number, swapping: boolean]
  edge: [number | null]
}>()
const strip = ref<HTMLDivElement>(),
  ime = ref<HTMLTextAreaElement>(),
  insetProbe = ref<HTMLElement>(),
  windowEdge = ref<HTMLElement>(),
  panel = ref<HTMLElement>()
const extended = ref(false),
  numeric = ref(false)
const held = ref<string[]>([]),
  locked = ref<string[]>([]),
  native = ref(false),
  nativeHeight = ref(0)
const arrows: Record<string, typeof ChevronUp> = {
  ArrowUp: ChevronUp,
  ArrowLeft: ChevronLeft,
  ArrowRight: ChevronRight,
  ArrowDown: ChevronDown,
}
type MobileKeyboard = EventTarget & {
  readonly boundingRect: DOMRect
  readonly overlaysContent?: boolean
}
const vk = (navigator as Navigator & { virtualKeyboard?: MobileKeyboard })
  .virtualKeyboard
const v = window.visualViewport
const options = new URLSearchParams(location.search)
const debug = options.get('imeDebug') === '1'
const details = ref('')
const safeProbe = ref<HTMLElement>()
const mode = options.get('imeMode') === 'system' ? '系统栏' : '安全区'
const mobile = usesTouchInput()
const immersive = matchMedia('(display-mode: fullscreen)')
const isImmersive = () => fullscreen.value || immersive.matches
const anchor = ref<number | null>(null)
let restingHeight = window.innerHeight
let baselineWidth = window.innerWidth
let baselineFullscreen = isImmersive()
let geometryTimeout = 0
function checkGeometry() {
  clearTimeout(geometryTimeout)
  if (!sessionPolicy.active()) return
  geometryTimeout = window.setTimeout(() => {
    if (
      disposed ||
      extended.value ||
      document.activeElement !== ime.value ||
      !sessionPolicy.active() ||
      observedOpen
    )
      return
    // No usable top, API or layout event. Let the browser resume native
    // resizing for this session without forcing focus or inventing an offset.
    const current = metrics()
    if (!current?.native && !current?.floating) {
      const rect = vk?.boundingRect
      sessionPolicy.missingBounds(
        debug
          ? `回退前 窗 ${window.innerHeight} 可见 ${Math.round(v?.height ?? 0)} 上沿 ${Math.round(rect?.top ?? 0)} 高 ${Math.round(rect?.height ?? 0)} CSS ${insetProbe.value?.offsetHeight ?? 0}`
          : '',
      )
    }
    viewport()
  }, 1500)
}
let closeTimer = 0
let waitTimer = 0
let disposed = false
let observedOpen = false
let source = '布局'
function metrics(ignorePad = false) {
  const parent = panel.value?.parentElement
  if (!parent || disposed) return
  const bottom = parent.getBoundingClientRect().bottom
  if (!mobile) return { native: false, inset: 0, bottom, floating: false }
  if (
    baselineWidth !== window.innerWidth ||
    baselineFullscreen !== isImmersive()
  ) {
    baselineWidth = window.innerWidth
    baselineFullscreen = isImmersive()
    restingHeight = bottom
  }
  restingHeight = Math.max(restingHeight, bottom)
  const visible =
    v && Math.abs((v.scale || 1) - 1) < 0.01 ? v.height + v.offsetTop : bottom
  const probe = insetProbe.value
  const rect = vk?.boundingRect
  const keyboard =
    rect?.height && rect.width && (rect.top > 0 || !probe?.offsetHeight)
      ? rect
      : probe?.offsetHeight
        ? {
            top: probe.offsetTop,
            width: probe.offsetWidth,
            height: probe.offsetHeight,
          }
        : undefined
  const floating = floatingKeyboard(window.innerWidth, restingHeight, keyboard)
  const bounds = keyboardGeometry(
    restingHeight,
    bottom,
    visible,
    extended.value && !ignorePad,
    floating ? undefined : keyboard,
    window.innerWidth,
  )
  source = bounds.inset
    ? keyboard &&
      !floating &&
      Math.abs(bottom - bounds.inset - keyboard.top) < 1
      ? '键盘上沿'
      : '可视区'
    : floating
      ? '悬浮'
      : '布局'
  return { ...bounds, bottom, floating }
}
function setAnchor(edge: number | null) {
  if (anchor.value === edge) return
  anchor.value = edge
  emit('edge', edge)
}
function cancelClose() {
  clearTimeout(closeTimer)
  closeTimer = 0
}
// Only an explicit user gesture requests focus. A resize/blur must never
// reopen the IME or replace it with an on-screen keyboard.
function viewport() {
  // No independent resize/blur handler may re-anchor a moving strip.
  if (swapping.value) return
  const bounds = metrics()
  if (!bounds) return
  if (
    padY.value !== null &&
    (window.innerWidth !== swapWidth || isImmersive() !== swapFullscreen)
  ) {
    padY.value = null
    savedIme = 0
  }
  // If the browser restores the layout after the animation, finish expanding
  // the pad on its resize event without requiring another tap.
  if (padY.value !== null && extended.value && padProbe.value) {
    padProbe.value.style.setProperty('--rest', restingHeight + 'px')
    panelHeight.value = padProbe.value.getBoundingClientRect().height
    padY.value = Math.min(bounds.bottom, restingHeight - panelHeight.value)
  }
  if (
    waitingForIme &&
    !bounds.native &&
    !bounds.floating &&
    document.activeElement === ime.value
  )
    return
  waitingForIme = false
  clearTimeout(waitTimer)
  // Let CSS follow the session container even while the host is resizing.
  // Absolute anchoring is only needed if the keyboard overlays that container.
  if (!(
    observedOpen &&
    !bounds.native &&
    !bounds.floating &&
    !extended.value
  )) {
    native.value = bounds.native
    nativeHeight.value = bounds.inset
    setAnchor(bounds.inset > 0 ? bounds.bottom - bounds.inset : null)
  }
  nextTick(measure)
  if (
    extended.value ||
    bounds.native ||
    (bounds.floating && document.activeElement === ime.value)
  ) {
    observedOpen = !extended.value && (bounds.native || bounds.floating)
    cancelClose()
    return
  }
  if (!mobile || closeTimer) return
  if (!observedOpen && document.activeElement === ime.value) return
  // Ignore a brief zero-size frame while the IME changes its layout.
  closeTimer = window.setTimeout(() => {
    closeTimer = 0
    const current = metrics()
    if (
      !current ||
      extended.value ||
      current.native ||
      (current.floating && document.activeElement === ime.value)
    )
      return
    if (observedOpen || document.activeElement !== ime.value) emit('close')
  }, 180)
}
function focus() {
  cancelClose()
  const input = ime.value
  if (!input || !mobile || extended.value) return
  const current = metrics()
  if (
    document.activeElement === input &&
    observedOpen &&
    !current?.native &&
    !current?.floating
  ) {
    input.blur()
    cancelClose()
  }
  observedOpen = false
  input.focus({ preventScroll: true })
  checkGeometry()
  viewport()
}
function measure() {
  if (disposed) return
  if (debug && panel.value) {
    const parent = panel.value.parentElement!
    const bar = parent.querySelector('.tools, .strip')
    const n = (value?: number) => Math.round(value ?? 0)
    details.value = [
      `V8 ${mode} · ${vk?.overlaysContent ? '覆盖' : sessionPolicy.failed() ? '回退' : '缩放'} · API ${vk ? '有' : '无'} · ${window.top === window ? '顶层' : '内嵌'}`,
      `全屏 ${isImmersive() ? '开' : '关'} · 初始 ${restingHeight} · 页面 ${n(parent.getBoundingClientRect().bottom)}`,
      `可见 ${n(v?.height)} + ${n(v?.offsetTop)} · 窗口 ${window.innerHeight}`,
      `键盘 ${n(vk?.boundingRect.height)} · CSS ${n(insetProbe.value?.offsetHeight)} · 上沿 ${n(vk?.boundingRect.top)} · 栏底 ${n(bar?.getBoundingClientRect().bottom)}`,
      `定位 ${source} · 根 ${document.documentElement.clientHeight} · 屏幕 ${screen.height}`,
      `青线 会话 ${n(parent.getBoundingClientRect().bottom)} · 粉线 窗口 ${n(windowEdge.value?.getBoundingClientRect().bottom)}`,
      `安全区 顶 ${n(safeProbe.value?.offsetTop)} 底 ${n(safeProbe.value?.offsetHeight)} · 可用 ${screen.availHeight} · Y ${n(window.screenY)}`,
      ...(sessionPolicy.previous() ? [sessionPolicy.previous()] : []),
    ].join('\n')
  }
  const host = panel.value?.parentElement
  if (strip.value && host) {
    // One layout read gives the actual usable bottom even if the IME resize
    // and the pad resize arrive on different frames.
    const row = strip.value.getBoundingClientRect()
    emit(
      'boundary',
      row.bottom - row.height - (host.getBoundingClientRect().top || 0),
      swapping.value,
    )
  }
  if (padY.value !== null && host && strip.value) {
    emit(
      'space',
      Math.max(
        0,
        host.clientHeight -
          padY.value +
          strip.value.getBoundingClientRect().height,
      ),
    )
  } else {
    emit('space', (panel.value?.offsetHeight || 0) + nativeHeight.value)
  }
}
const observer = new ResizeObserver(viewport)
onMounted(() => {
  vk?.addEventListener('geometrychange', resizeInput)
  document.addEventListener('fullscreenchange', resizeInput)
  document.addEventListener('oq-fullscreen', resizeInput)
  document.addEventListener('webkitfullscreenchange', resizeInput)
  immersive.addEventListener('change', resizeInput)
  if (insetProbe.value) observer.observe(insetProbe.value)
  window.addEventListener('pageshow', resizeInput)
  screen.orientation?.addEventListener('change', resizeInput)
  observer.observe(panel.value!)
  observer.observe(panel.value!.parentElement!)
  v?.addEventListener('resize', resizeInput)
  v?.addEventListener('scroll', resizeInput)
  window.addEventListener('resize', resizeInput)
  window.addEventListener('oq-viewport', resizeInput)
  if (mobile) focus()
  else viewport()
})
onBeforeUnmount(() => {
  disposed = true
  clearTimeout(geometryTimeout)
  cancelSwap()
  cancelClose()
  ime.value?.blur()
  vk?.removeEventListener('geometrychange', resizeInput)
  document.removeEventListener('fullscreenchange', resizeInput)
  document.removeEventListener('oq-fullscreen', resizeInput)
  document.removeEventListener('webkitfullscreenchange', resizeInput)
  immersive.removeEventListener('change', resizeInput)
  clearTimeout(waitTimer)
  window.removeEventListener('pageshow', resizeInput)
  screen.orientation?.removeEventListener('change', resizeInput)
  clearTimeout(repeat)
  clearInterval(timer)
  v?.removeEventListener('resize', resizeInput)
  v?.removeEventListener('scroll', resizeInput)
  window.removeEventListener('resize', resizeInput)
  window.removeEventListener('oq-viewport', resizeInput)
  observer.disconnect()
  emit('edge', null)
  emit('space', 0)
})
const padProbe = ref<HTMLElement>()
const padY = ref<number | null>(null)
const swapping = ref(false)
const stripHeight = ref(0)
const panelHeight = ref(0)
let swapFrame = 0
let deadline = 0
let advanceSwap: (() => void) | undefined
function cancelSwap() {
  cancelAnimationFrame(swapFrame)
  clearTimeout(deadline)
  advanceSwap = undefined
}
function resizeInput() {
  if (advanceSwap) advanceSwap()
  else viewport()
}
let savedIme = 0
let swapWidth = 0
let swapFullscreen = false
let waitingForIme = false

function innerPadUnit() {
  const landscape = window.innerWidth >= restingHeight
  return Math.min(
    window.innerWidth * 0.01,
    restingHeight * (landscape ? 0.0085 : 0.0115),
  )
}

function change() {
  const returning = extended.value
  const row = strip.value?.getBoundingClientRect()
  const pad = padProbe.value
  const canSwap =
    mobile &&
    row &&
    pad &&
    (returning ? savedIme > 0 : native.value || swapping.value || waitingForIme)
  cancelSwap()
  clearTimeout(waitTimer)
  cancelClose()
  stop()
  waitingForIme = false
  if (canSwap && row && pad) {
    if (!returning && !swapping.value) savedIme = row.bottom
    swapWidth = window.innerWidth
    swapFullscreen = isImmersive()
    stripHeight.value = row.height
    padY.value = row.bottom
    swapping.value = true
    // Measure the pad against the resting screen, never the keyboard-reduced host.
    pad.style.setProperty('--rest', restingHeight + 'px')
    panelHeight.value = pad.getBoundingClientRect().height
    const padTop = restingHeight - panelHeight.value
    const target = returning ? savedIme : padTop
    const advance = keyboardSwap(
      row.bottom,
      target,
      restingHeight,
      savedIme,
      returning,
      matchMedia('(prefers-reduced-motion: reduce)').matches,
    )
    const start = performance.now()
    const frame = () => {
      if (advanceSwap !== frame) return
      cancelAnimationFrame(swapFrame)
      const b = metrics(true)
      if (!b || disposed) return
      if (window.innerWidth !== swapWidth || isImmersive() !== swapFullscreen) {
        cancelSwap()
        swapping.value = false
        padY.value = null
        savedIme = 0
        viewport()
        return
      }
      const edge = b.bottom - b.inset
      const { y, done } = advance(performance.now() - start, edge)
      padY.value = Math.min(y, b.bottom)
      if (!done) {
        swapFrame = requestAnimationFrame(frame)
        nextTick(measure)
        return
      }
      cancelSwap()
      swapping.value = false
      if (returning) {
        // A late first IME event must not send the strip to the screen bottom.
        padY.value = null
        setAnchor(savedIme)
        nativeHeight.value = Math.max(0, b.bottom - savedIme)
        native.value = true
        observedOpen = b.native
        waitingForIme =
          !b.native && !b.floating && document.activeElement === ime.value
        // A hardware keyboard or a floating IME might never resize the page.
        if (waitingForIme)
          waitTimer = window.setTimeout(() => {
            waitingForIme = false
            observedOpen = false
            viewport()
          }, 850)
      }
      viewport()
      nextTick(measure)
    }
    advanceSwap = frame
    swapFrame = requestAnimationFrame(frame)
    // The browser may suspend painting during an OS keyboard transition.
    deadline = window.setTimeout(frame, 320)
  } else {
    padY.value = null
    swapping.value = false
  }
  // Keep focus changes in the trusted click, in the same turn as the swap.
  extended.value = !returning
  if (returning) focus()
  else {
    numeric.value = false
    ime.value?.blur()
    viewport()
  }
}
let previousKey = '',
  previousTime = 0
function send(k: string) {
  if (modifierKeys.includes(k)) {
    const double = previousKey === k && performance.now() - previousTime < 340
    previousTime = performance.now()
    previousKey = k
    if (locked.value.includes(k)) {
      locked.value = locked.value.filter((a) => a !== k)
      held.value = held.value.filter((a) => a !== k)
    } else if (held.value.includes(k) && double) {
      locked.value.push(k)
    } else if (held.value.includes(k)) {
      held.value = held.value.filter((a) => a !== k)
      if (k === 'Win') emit('key', 'Win', [])
    } else held.value.push(k)
    return
  }
  previousKey = ''
  if (k === 'Right click') emit('right')
  else emit('key', k, [...held.value])
  held.value = [...locked.value]
}
function input(e: Event) {
  const a = e.target as HTMLTextAreaElement
  if ((e as InputEvent).isComposing) return
  if (a.value) {
    if (a.value.length === 1) send(a.value)
    else emit('text', a.value)
  }
  a.value = ''
}
function beforeInput(e: InputEvent) {
  if (e.isComposing) return
  const special: Record<string, string> = {
    deleteContentBackward: 'Backspace',
    deleteContentForward: 'Delete',
    insertLineBreak: 'Enter',
    insertParagraph: 'Enter',
  }
  if (special[e.inputType]) {
    e.preventDefault()
    send(special[e.inputType])
  }
}
function nativeKey(e: KeyboardEvent) {
  if (!e.isComposing && e.key === 'Escape') {
    e.preventDefault()
    emit('close')
    return
  }
  if (
    !e.isComposing &&
    e.key.length > 1 &&
    [
      'Enter',
      'Tab',
      'Backspace',
      'ArrowUp',
      'ArrowDown',
      'ArrowLeft',
      'ArrowRight',
      'Delete',
    ].includes(e.key)
  ) {
    e.preventDefault()
    send(e.key)
  }
}
let repeat = 0,
  timer = 0
function stop() {
  clearTimeout(repeat)
  clearInterval(timer)
}
function hold(k: string) {
  stop()
  send(k)
  repeat = window.setTimeout(() => {
    timer = window.setInterval(() => send(k), 85)
  }, 450)
}
let dragStart = 0,
  scrollStart = 0,
  dragged = false
function begin(e: PointerEvent) {
  dragged = false
  dragStart = e.clientX
  scrollStart = strip.value!.scrollLeft
}
function drag(e: PointerEvent) {
  if (
    e.pointerType === 'mouse' &&
    e.buttons === 1 &&
    Math.abs(e.clientX - dragStart) > 4
  ) {
    dragged = true
    strip.value!.scrollLeft = scrollStart + dragStart - e.clientX
  }
}
function shortcut(k: string) {
  if (dragged) return
  if (k === 'ABC' || k === '123') change()
  else send(k)
}
function release() {
  held.value = [...locked.value]
  previousKey = ''
}
defineExpose({ send, held, release, focus })
</script>
<template>
  <!-- Keep the focus target outside the moving shortcut strip so the browser
       never has to pan the page to reveal a caret behind the keyboard. -->
  <span
    v-if="mobile"
    aria-hidden="true"
    class="insetProbe"
    ref="insetProbe"
  ></span>
  <div
    v-if="mobile && !terminal"
    ref="padProbe"
    class="padProbe"
    aria-hidden="true"
  ></div>
  <template v-if="debug">
    <span ref="safeProbe" class="safeProbe" aria-hidden="true" />
    <div aria-hidden="true" class="imeDebug">{{ details }}</div>
    <div aria-hidden="true" class="layoutEdge" />
    <div aria-hidden="true" ref="windowEdge" class="windowEdge" />
  </template>
  <textarea
    v-if="mobile"
    ref="ime"
    data-ime
    autocomplete="off"
    autocapitalize="off"
    autocorrect="off"
    spellcheck="false"
    aria-label="远程输入"
    @blur="viewport"
    @beforeinput="beforeInput"
    @input="input"
    @compositionend="input"
    @keydown="nativeKey"
  />
  <section
    class="keyboard"
    :class="{
      native,
      viewportDock: mobile && !terminal,
      anchoredPad: padY !== null,
      expandedPad: extended || swapping,
    }"
    ref="panel"
    :style="{
      '--panel-height': panelHeight + 'px',
      '--pad-unit':
        padY === null ? undefined : Math.min(innerPadUnit(), 6.2) + 'px',
      top: padY !== null ? padY - stripHeight + 'px' : undefined,
      bottom:
        padY !== null
          ? '0px'
          : anchor === null
            ? nativeHeight + 'px'
            : 'max(0px, calc(100% - ' + anchor + 'px))',
    }"
    @pointerup="stop"
    @pointercancel="stop"
    @pointerleave="stop"
    @contextmenu.prevent
    @mousedown.prevent
  >
    <div
      v-if="!terminal"
      class="strip"
      @pointerdown.prevent="begin"
      ref="strip"
      @pointermove="drag"
      @wheel.prevent="strip!.scrollLeft += $event.deltaX || $event.deltaY"
    >
      <button
        v-for="k in [...shortcutKeys, extended ? 'ABC' : '123']"
        :key="k"
        :class="{
          mod: modifierKeys.includes(k),
          active: held.includes(k),
          lock: locked.includes(k),
        }"
        :aria-label="k"
        :aria-pressed="held.includes(k)"
        @click="shortcut(k)"
      >
        <Glyph v-if="k === 'Win'" name="start" :size="22" /><template v-else>{{
          k
        }}</template>
      </button>
      <button
        v-if="canUpload"
        class="upload"
        title="选择文件，随后在远程文件夹中粘贴"
        @click="!dragged && emit('upload')"
      >
        <Upload :size="17" />上传文件
      </button>
    </div>
    <div v-if="extended || swapping" :inert="!extended" class="extended">
      <div class="pad">
        <button v-for="n in 12" :key="n" @click="send('F' + n)">
          F{{ n }}
        </button>
      </div>
      <div class="pad">
        <button aria-label="鼠标右键" @click="send('Right click')">
          <Mouse />
        </button>
        <button aria-label="Backspace" @pointerdown="hold('Backspace')">
          <Delete />
        </button>
        <button @click="send('/')">/</button>
        <button aria-label="Print Screen" @click="send('PrintScreen')">
          <Camera />
        </button>
        <button aria-label="Return" @click="send('Enter')">
          <CornerDownLeft />
        </button>
        <button @click="send('*')">*</button>
        <button style="grid-column: 3" @click="send('-')">-</button>
        <button class="swapKey" @click="numeric = !numeric">
          {{ numeric ? 'Special Keys' : 'Number Keys' }}
        </button>
        <button @click="send('+')">+</button>
      </div>
      <div class="pad">
        <template v-for="k in numeric ? numbers : navigation" :key="k">
          <button
            v-if="k"
            :aria-label="k"
            :class="{ longLabel: k.length === 4 }"
            @pointerdown="arrows[k] ? hold(k) : null"
            @click="!arrows[k] && send(k)"
          >
            <component
              v-if="arrows[k]"
              :is="arrows[k]"
              :stroke-width="3"
            /><template v-else>{{
              k === 'Delete'
                ? 'Del'
                : k === 'Insert'
                  ? 'Ins'
                  : k === 'Enter'
                    ? '↵'
                    : k
            }}</template></button
          ><span v-else />
        </template>
      </div>
    </div>
  </section>
</template>
<style scoped>
.keyboard {
  position: absolute;
  left: 0;
  right: 0;
  z-index: 9;
  --u: min(1vw, 6.2px, 1.15dvh);
  background: #090909e6;
  color: white;
  touch-action: manipulation;
  padding-bottom: env(safe-area-inset-bottom);
}
.keyboard.viewportDock {
  position: fixed;
  left: var(--edge-left, 0px);
  right: var(--edge-right, 0px);
}
.imeDebug,
.windowEdge,
.layoutEdge {
  position: absolute;
  z-index: 20;
  pointer-events: none;
}
.imeDebug {
  top: calc(var(--edge-top) + 58px);
  left: 5px;
  white-space: pre;
  font: 12px/1.5 monospace;
  padding: 4px 7px;
  background: #090e1beb;
  color: #fff;
  border-left: 3px solid cyan;
}
.layoutEdge {
  bottom: 0;
  inset-inline: 0 50%;
  height: 3px;
  background: cyan;
}
.windowEdge {
  position: fixed;
  bottom: 0;
  inset-inline: 50% 0;
  height: 3px;
  background: #ff3596;
}
.safeProbe {
  position: absolute;
  visibility: hidden;
  pointer-events: none;
  top: env(safe-area-inset-top, 0px);
  height: env(safe-area-inset-bottom, 0px);
}
.insetProbe {
  position: absolute;
  pointer-events: none;
  visibility: hidden;
  top: env(keyboard-inset-top, 0px);
  width: env(keyboard-inset-width, 0px);
  height: env(keyboard-inset-height, 0px);
}
.keyboard.expandedPad {
  background: #000;
}
.keyboard.native {
  padding-bottom: 0;
}
textarea {
  opacity: 0;
  position: absolute;
  top: calc(var(--edge-top) + 4px);
  resize: none;
  overflow: hidden;
  left: 4px;
  width: 1px;
  height: 1px;
  font-size: 16px;
  pointer-events: none;
}
.keyboard button {
  display: flex;
  align-items: center;
  justify-content: center;
  position: relative;
  min-width: 0;
  line-height: 1.1;
  font-weight: 400;
  touch-action: manipulation;
}
.strip {
  display: flex;
  gap: calc(2.25 * var(--u));
  overflow-x: auto;
  scrollbar-width: none;
  padding: calc(1.1 * var(--u));
  touch-action: pan-x;
  overscroll-behavior: contain;
}
.strip button,
.pad button {
  background: #555c;
  box-shadow:
    inset 0 1px #ffffff29,
    0 1px 1px #000;
  border-radius: 2px;
  height: calc(11.1 * var(--u));
  flex: 1 0 calc(16.15 * var(--u));
  font-size: clamp(14px, 4 * var(--u), 20px);
  touch-action: pan-x;
}
.mod:after {
  content: '';
  position: absolute;
  bottom: 5%;
  width: 27%;
  height: 2px;
  background: #222;
}
.strip .active:after {
  background: #76bfff;
}
.strip .lock:after {
  height: 4px;
  background: #fff;
}
.strip .active {
  background: #16588b;
}
.strip .upload {
  min-width: 100px;
  gap: 5px;
  white-space: nowrap;
}
.padProbe {
  visibility: hidden;
  pointer-events: none;
  position: absolute;
  top: 0;
  width: 1px;
  height: calc(
    min(67.2vw, 416.64px, var(--rest, 100dvh) * 0.41) +
      env(safe-area-inset-bottom)
  );
}
.anchoredPad {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  background: #090909;
  padding-bottom: env(safe-area-inset-bottom);
}
.anchoredPad .strip {
  flex: none;
}
/* Clip the fixed grid behind the IME instead of compressing its rows. */
.anchoredPad .extended {
  --u: var(--pad-unit);
  flex: 1 1 0;
  min-height: 0;
  overflow: clip;
}
.anchoredPad .pad {
  height: calc(
    var(--panel-height) - env(safe-area-inset-bottom, 0px) - 2.2 * var(--u)
  );
}
.extended {
  display: flex;
  gap: 4%;
  background: #000;
  padding: calc(1.1 * var(--u));
  height: min(calc(67.2 * var(--u)), 41dvh);
}
.pad {
  display: grid;
  flex: 1;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  grid-template-rows: repeat(4, minmax(0, 1fr));
  gap: calc(2.2 * var(--u));
}
.pad button {
  height: auto;
  background: #3d3d3d;
  overflow: hidden;
  font-size: clamp(10px, 3.55 * var(--u), 18px);
}
.pad button:has(svg) {
  padding: 0 2px;
}
.pad button:nth-child(1),
.pad button:nth-child(3) {
  font-size: clamp(10px, 3.3 * var(--u), 18px);
}
.pad button.longLabel {
  font-size: clamp(9px, 3 * var(--u), 17px);
}
.pad .swapKey {
  grid-column: span 2;
  white-space: normal;
}
.keyboard button:active {
  background: #888;
}
main.cutout-landscape .padProbe {
  height: calc(var(--rest, 100dvh) * 0.37 + env(safe-area-inset-bottom));
}
@media (min-aspect-ratio: 1/1) {
  .keyboard {
    --u: min(1vw, 0.85dvh, 6px);
  }
  .strip button {
    height: clamp(32px, 6.7dvh, 50px);
    flex-basis: max(56px, 8%);
    font-size: 16px;
  }
  .extended {
    height: 37dvh;
  }
}
</style>
