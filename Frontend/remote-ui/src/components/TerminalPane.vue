<script setup lang="ts">
import { ref, onMounted, onUnmounted, watch, nextTick } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { remote } from '../lib/remote'
import { terminalGestures } from '../lib/terminalGestures'

import { usesTouchInput } from '../lib/inputDevice'
const props = defineProps<{
  host: string
  visible: boolean
  typing: boolean
  font: number
  clipboard: boolean
  select: boolean
}>()
const emit = defineEmits<{
  close: []
  keyboard: []
  font: [number]
  notice: [string]
}>()
const root = ref<HTMLElement>()
const connecting = ref(true)
const term = new Terminal({
  theme: {
    background: '#14162a',
    foreground: '#2cb77a',
    cursor: '#27ae72',
    cursorAccent: '#15172b',
    selectionBackground: '#327963',
  },
  fontFamily: 'Consolas, "Liberation Mono", monospace',
  fontSize: props.font,
  lineHeight: 1.24,
  scrollback: 2500,
  cursorInactiveStyle: 'block',
  cursorBlink: false,
  allowProposedApi: false,
  allowTransparency: false,
  scrollOnUserInput: true,
})
const fit = new FitAddon()
term.loadAddon(fit)
let channel: { close: () => void; done: Promise<unknown> } | undefined
let alive = true
function send(d: string) {
  term.input(d)
}
function focus() {
  if (
    props.visible &&
    !usesTouchInput() &&
    !document.activeElement?.matches('textarea[data-ime]')
  )
    term.focus()
}
function copy() {
  if (!props.clipboard) return emit('notice', 'Clipboard is disabled')
  const text = term.getSelection()
  if (!text) return emit('notice', 'Select text first')
  if (!navigator.clipboard) return emit('notice', 'Clipboard unavailable')
  navigator.clipboard.writeText(text).then(
    () => emit('notice', 'Copied'),
    () => emit('notice', 'Clipboard unavailable'),
  )
}
function paste(value: string) {
  term.paste(value)
}
defineExpose({ send, focus, copy, paste })
// An IME or extended keypad clips the viewport. Keep the PTY grid and
// pan just enough to follow its cursor, including after new output.
let gridHeight = 0, restoring = 0
function revealCursor() {
  const el = root.value
  if (!el || !gridHeight || !(props.typing || restoring)) return
  const buffer = term.buffer.active
  const line = buffer.baseY + buffer.cursorY - buffer.viewportY + 1
  const bottom = line * gridHeight / term.rows
  const shift = Math.max(0, Math.min(gridHeight, bottom) - el.clientHeight)
  el.style.transform = `translateY(-${shift}px)`
}
function resize() {
  const el = root.value
  if (!el?.clientWidth || !el.clientHeight) return
  if (gridHeight && (props.typing || restoring)) return revealCursor()
  el.style.transform = ''
  fit.fit()
  gridHeight = el.clientHeight
}
watch(() => props.typing, (typing) => {
  clearTimeout(restoring)
  restoring = typing ? 0 : window.setTimeout(() => {
    restoring = 0
    resize()
  }, 420)
})
const observer = new ResizeObserver(resize)
async function connect() {
  const output = term.onWriteParsed(() => {
    // sshterm writes its four-line banner locally, before opening the socket.
    const buffer = term.buffer.active
    if (buffer.baseY + buffer.cursorY > 4 || buffer.cursorX > 0) {
      connecting.value = false
      output.dispose()
    }
  })
  try {
    channel = await remote.terminal(term, (s) => emit('notice', s))
    if (!alive) {
      channel.close()
      return
    }
    await channel.done
    channel = undefined
    if (alive) emit('close')
  } catch (e) {
    channel = undefined
    if (alive) term.writeln('\r\n' + String(e))
  } finally {
    connecting.value = false
    output.dispose()
  }
}
function guard(e: Event) {
  if (!props.clipboard) {
    e.stopImmediatePropagation()
    e.preventDefault()
    emit('notice', 'Clipboard is disabled')
  }
}
onMounted(() => {
  term.open(root.value!)
  term.onCursorMove(revealCursor)
  term.onScroll(revealCursor)
  if (term.textarea) term.textarea.inputMode = 'none'
  resize()
  connect()

  observer.observe(root.value!)
  focus()
})
watch(
  () => props.font,
  (n) => {
    term.options.fontSize = n
    resize()
  },
)
watch(
  () => props.visible,
  async (v) => {
    if (v) {
      await nextTick()
      resize()
      focus()
    } else {
      gestures.reset()
      term.blur()
    }
  },
)
onUnmounted(() => {
  alive = false
  clearTimeout(restoring)
  observer.disconnect()
  channel?.close()
  term.dispose()
})
const gestures = terminalGestures(
  () => props.font,
  (size) => emit('font', size),
  (lines) => term.scrollLines(lines),
  () => emit('keyboard'),
)
function gesture(e: PointerEvent) {
  if (props.select || e.pointerType !== 'touch') return
  e.preventDefault()
  e.stopPropagation()
  const point = { x: e.clientX, y: e.clientY }
  if (e.type === 'pointerdown') {
    const target = e.currentTarget as HTMLElement
    if (e.isTrusted) target.setPointerCapture(e.pointerId)
    gestures.begin(e.pointerId, point)
  } else if (e.type === 'pointermove') gestures.move(e.pointerId, point)
  else gestures.end(e.pointerId, point, e.type !== 'pointerup')
}
watch(
  () => props.select,
  () => gestures.reset(),
)
</script>
<template>
  <div
    class="pane"
    data-ime
    :class="{ touching: !select }"
    @paste.capture="guard"
    @copy.capture="guard"
    @pointerdown.capture="gesture"
    @pointermove.capture="gesture"
    @pointerup.capture="gesture"
    @pointercancel.capture="gesture"
    @lostpointercapture.capture="gesture"
  >
    <div class="terminalRoot" ref="root" />
    <div v-if="connecting" class="notice pending" role="status">
      正在连接 SSH…
    </div>
    <div v-if="!select" class="glass" @mousedown.prevent />
  </div>
</template>
<style scoped>
.pending {
  bottom: 18%;
  white-space: nowrap;
}
.pane {
  flex: 1;
  min-height: 0;
  background: #14162a;
  position: relative;
  overflow: hidden;
}
.terminalRoot {
  position: absolute;
  inset: 4px 0 1px 6px;
  user-select: text;
  -webkit-user-select: text;
}
.terminalRoot :deep(.xterm) {
  height: 100%;
}
.terminalRoot :deep(.xterm-viewport) {
  background-color: #14162a;
  scrollbar-width: none;
  overflow-x: hidden;
}
.terminalRoot :deep(.xterm-viewport::-webkit-scrollbar) {
  display: none;
}
.terminalRoot :deep(.xterm-screen) {
  text-align: left;
}
.touching {
  touch-action: none;
}
.glass {
  display: none;
}
@media (pointer: coarse) {
  .glass {
    display: block;
    position: absolute;
    inset: 0;
    touch-action: none;
  }
}
</style>
