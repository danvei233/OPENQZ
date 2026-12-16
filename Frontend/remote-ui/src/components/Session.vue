<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import { Move } from 'lucide-vue-next'
import SessionAudio from './SessionAudio.vue'
import { displayFor, displayOnResize } from '../lib/display'
import { remote } from '../lib/remote'
import Keyboard from './Keyboard.vue'
import RemoteStats from './RemoteStats.vue'
import FloatingFullscreen from './FloatingFullscreen.vue'
import { fullscreenOverlay } from '../lib/fullscreenOverlay'
import ConnectionBar from './ConnectionBar.vue'
import {
  classifyPair,
  swipeAxis,
  wheelVector,
  type ScrollAxis,
  type ScrollArea,
  midpoint,
  distance,
  nearTap,
  doubleTapMs,
  longPressMs,
  dragHoldMs,
  directStroke,
  anchoredView,
  singleAction,
  type PairMode,
  mapPoint,
  moveCursor,
  anchorZoom,
  buttonFor,
  limit,
  fitScale,
  axisOffset,
  type Device,
  type Point,
  type RemoteInput,
} from '../lib/session'
const props = defineProps<{
  device: Device
  visible: boolean
  mobileFullscreen: boolean
  desktopControls: boolean
  canUpload: boolean
}>()
const emit = defineEmits<{ switcher: []; remote: [RemoteInput]; pin: []; upload: [] }>()
const surface = ref<HTMLElement>(),
  desk = ref<HTMLElement>(),
  keyboard = ref<InstanceType<typeof Keyboard>>()
const W = ref(innerWidth),
  H = ref(innerHeight),
  layoutHeight = ref(innerHeight),
  stripTop = ref<number | null>(null)
let swappingPad = false
function keyboardBoundary(top: number, swapping: boolean) {
  if (!kbOpen.value) return
  swappingPad = swapping
  stripTop.value = top
}
function configured() {
  const fb = remote.frame
  if (fb.width && fb.height)
    return displayFor(
      W.value,
      H.value,
      `${fb.width}x${fb.height}`,
      props.device.scale,
      false,
      1,
    )
  return displayFor(
    W.value,
    H.value,
    props.device.resolution,
    props.device.scale,
    props.device.dynamic,
    window.devicePixelRatio || 1,
  )
}
const screen = ref(configured())
const zoom = ref(1),
  base = computed(() =>
    fitScale(W.value, H.value, screen.value.logicalW, screen.value.logicalH),
  )
const scale = computed(() => base.value * zoom.value)
const offset = ref({ x: 0, y: 0 }),
  cursor = ref({ x: 0, y: 0 }),
  kbOpen = ref(false),
  toast = ref(''),
  touch = ref(false)
const bottom = computed(() =>
  Math.max(50, stripTop.value ?? layoutHeight.value),
)
const space = computed(() => Math.max(0, layoutHeight.value - bottom.value))
const overlay = fullscreenOverlay()
const { shown: showFullscreen } = overlay
function corner(e: PointerEvent) {
  if (e.pointerType !== 'mouse' || e.buttons) return
  const bounds = (e.currentTarget as HTMLElement).getBoundingClientRect()
  overlay.hover(
    e.pointerType,
    e.buttons,
    bounds.right - e.clientX,
    bounds.bottom - space.value - e.clientY,
  )
}
watch(
  () => props.visible,
  (visible) => {
    if (visible) overlay.reveal()
    else overlay.reset()
  },
  { immediate: true },
)
const mouse = computed(() => props.device.mode === 'mouse')
const mousePointer = ref(props.desktopControls)
const shape = remote.pointerShape
// SDL hides the canvas cursor during startup, and noVNC may draw its own
// behind the input plane. Keep a usable local pointer until a shape arrives.
const pointerStyle = computed(() =>
  !mousePointer.value ? 'none' : !shape.css || shape.css === 'none' ? 'default' : shape.css,
)
function trackPointer(e: PointerEvent) {
  mousePointer.value = e.pointerType === 'mouse'
}
const pos = computed(() => ({
  x: cursor.value.x * scale.value + offset.value.x,
  y: cursor.value.y * scale.value + offset.value.y,
}))
let toastTimer = 0
function notice(s: string) {
  toast.value = s
  clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => (toast.value = ''), 1300)
}
function send(e: RemoteInput) {
  emit('remote', e)
}
function moveView(x: number, y: number) {
  offset.value = {
    x: axisOffset(x, W.value, screen.value.logicalW * scale.value),
    y: axisOffset(y, bottom.value, screen.value.logicalH * scale.value),
  }
}
function ensureVisible() {
  const { x, y } = pos.value
  moveView(
    offset.value.x + limit(x, 10, W.value - 11) - x,
    offset.value.y + limit(y, 10, bottom.value - 14) - y,
  )
}
function setZoom(f: number, center = { x: W.value / 2, y: bottom.value / 2 }) {
  const z = limit(f, 1, 6),
    p = anchorZoom(center, offset.value, z / zoom.value)
  zoom.value = z
  moveView(p.x, p.y)
  keepPointerInFrame()
}
function reset() {
  zoom.value = 1
  moveView(0, 0)
  const s = screen.value
  cursor.value = {
    x: s.logicalW * 0.5,
    y: Math.min(
      s.logicalH * 0.58,
      (s.logicalW < 990 ? 0 : s.logicalH * 0.12) + 443,
    ),
  }
  publishDisplay()
}
function publishDisplay() {
  const s = screen.value
  send({
    type: 'display',
    width: s.width,
    height: s.height,
    scale: props.device.scale,
    clipboard: props.device.clipboard,
    audio: props.device.audio,
    dynamic: props.device.dynamic,
  })
}
function point(e: PointerEvent | WheelEvent) {
  const r = surface.value!.getBoundingClientRect()
  return { x: e.clientX - r.left, y: e.clientY - r.top }
}
function direct(p: Point) {
  return mapPoint(
    p,
    offset.value,
    scale.value,
    screen.value.logicalW,
    screen.value.logicalH,
    props.device.scale / 100,
  )
}
let physicalMods: string[] = []
function modifiers() {
  return [...new Set([...(keyboard.value?.held || []), ...physicalMods])]
}
function pointer(
  action: 'down' | 'up' | 'move',
  right = false,
  at = cursor.value,
) {
  const button = buttonFor(right, props.device.swap)
  const ratio = props.device.scale / 100
  send({
    type: 'pointer',
    action,
    button,
    buttons:
      action === 'down' || (action === 'move' && dragging)
        ? button === 2
          ? 2
          : 1
        : 0,
    modifiers: modifiers(),
    x: Math.round(at.x * ratio),
    y: Math.round(at.y * ratio),
  })

  if (action === 'up') {
    keyboard.value?.release()
    physicalMods = []
  }
}
let touchTimer = 0
function hideTouch() {
  clearTimeout(touchTimer)
  touch.value = false
}
function tap(right = false) {
  pointer('down', right)
  pointer('up', right)
  indicate()
}
function indicate() {
  if (!mouse.value && props.device.showTouches) {
    clearTimeout(touchTimer)
    touch.value = true
    touchTimer = window.setTimeout(hideTouch, 240)
  }
}
// Scroll in remote logical pixels. Direct touch targets the initial contact,
// whereas a virtual mouse sends the wheel to the pane beneath the cursor.
let scrollArea: ScrollArea = 'files'
let axis: ScrollAxis | undefined
function wheel(delta: Point, area: ScrollArea, at = cursor.value) {
  if (!delta.x && !delta.y) return false
  const r = props.device.scale / 100
  send({
    type: 'wheel',
    delta: delta.y,
    deltaX: delta.x,
    deltaY: delta.y,
    x: Math.round(at.x * r),
    y: Math.round(at.y * r),
  })
  return true
}
function swipe(delta: Point, directTouch: boolean) {
  if (!delta.x && !delta.y) return
  axis ??= swipeAxis(delta)
  const offset = wheelVector(delta, axis, scale.value)
  wheel(offset, scrollArea, directTouch ? direct(start) : cursor.value)
}
function key(k: string, mods: string[] = []) {
  send({ type: 'key', key: k, modifiers: mods })
}
function typeText(value: string) {
  send({ type: 'text', value })
}
// Keep native IME composition in the textarea. Physical shortcuts use the same
// dispatch path as the remote shortcut strip.
function physical(e: KeyboardEvent) {
  if (
    !props.visible ||
    e.target instanceof HTMLCanvasElement ||
    e.target instanceof HTMLButtonElement ||
    e.defaultPrevented ||
    e.target instanceof HTMLTextAreaElement ||
    e.target instanceof HTMLInputElement ||
    (e.target instanceof Element && e.target.closest('.connection')) ||
    e.isComposing
  )
    return
  if (e.key === 'Escape' && kbOpen.value) {
    kbOpen.value = false
    e.preventDefault()
    return
  }
  if (['Control', 'Shift', 'Alt', 'Meta'].includes(e.key)) return
  if (e.key === 'F11' || e.key === 'F12') return
  e.preventDefault()
  if (keyboard.value?.held.length) keyboard.value?.send(e.key)
  else
    key(
      e.key,
      [
        e.ctrlKey ? 'Ctrl' : '',
        e.shiftKey ? 'Shift' : '',
        e.altKey ? 'Alt' : '',
        e.metaKey ? 'Win' : '',
      ].filter(Boolean),
    )
}
// The gesture plane sits above the live framebuffer, including its nested
// scroll containers. Only the connection bar and keyboard sit above it.
const fingers = new Map<number, Point>()
const pending = new Map<number, Point>()
let frame = 0
let start: Point, last: Point, mid: Point, initialMid: Point, pinchAnchor: Point
let initialDistance = 1,
  initialZoom = 1
let pairMode: PairMode = 'pending'
let moved = false,
  multi = false,
  dragging = false,
  rightDrag = false,
  physicalMouse = false
let single: ReturnType<typeof singleAction> | 'scroll' = 'cursor'
let downTime = 0,
  lastTap = -1000,
  lastTwo = -1000
let singlePoint: Point | undefined, pairPoint: Point | undefined
let doublePair = false
let pairStart: Point[] = []
let pairTime = 0
let tapPointerType = ''
let holdTimer = 0, tapTimer = 0
let secondContact = false, longPressed = false
let strokeTime = 0

// Windows can open a file on the *second down*. Delay the first click until
// the second stroke is known, so a drag only ever sends down → moves → up.
function commitTap() {
  if (!singlePoint && !pairPoint) return
  clearTimeout(tapTimer)
  const right = !!pairPoint
  singlePoint = pairPoint = undefined
  pointer('down', right)
  pointer('up', right)
  if (resizeDeferred) resize()
}
function press(right = false) {
  rightDrag = right
  pointer('down', right)
  dragging = true
}
function hold() {
  flush()
  if (fingers.size !== 1 || multi || moved || dragging) return
  if (pairPoint) commitTap()
  if (secondContact) press()
  else {
    longPressed = true
    tap(true)
  }
}

function pair() {
  const [a, b] = Array.from(fingers.values())
  return { center: midpoint(a, b), span: distance(a, b) }
}

function capture(e: PointerEvent) {
  const element = e.currentTarget as HTMLElement
  // WebViews may cancel ownership between pointerdown and capture.
  try {
    element.setPointerCapture(e.pointerId)
  } catch {
    /* implicit touch capture remains available */
  }
}
function down(e: PointerEvent) {
  trackPointer(e)
  if (!kbOpen.value) remote.focus()
  if (fingers.size >= 2 || fingers.has(e.pointerId)) return
  flush()
  axis = undefined
  const p = point(e)
  if (!mouse.value || e.pointerType === 'mouse') {
    const x = p.x - offset.value.x,
      y = p.y - offset.value.y
    if (
      x < 0 ||
      y < 0 ||
      x > screen.value.logicalW * scale.value ||
      y > screen.value.logicalH * scale.value
    )
      return
  }
  capture(e)
  fingers.set(e.pointerId, p)
  if (fingers.size === 2) {
    clearTimeout(holdTimer)
    if (dragging) {
      abortDrag()
    }
    multi = true
    pairMode = 'pending'
    pairStart = [...fingers.values()]
    pairTime = performance.now()
    scrollArea = 'surface'

    const { center, span } = pair()
    mid = initialMid = center
    initialDistance = Math.max(1, span)
    initialZoom = zoom.value
    pinchAnchor = {
      x: (center.x - offset.value.x) / scale.value,
      y: (center.y - offset.value.y) / scale.value,
    }
    doublePair = nearTap(center, pairPoint, e.timeStamp - lastTwo)
    if (pairPoint && !doublePair) commitTap()
    singlePoint = pairPoint = undefined
    return
  }
  downTime = strokeTime = e.timeStamp
  physicalMouse = e.pointerType === 'mouse'
  secondContact = !physicalMouse && tapPointerType === e.pointerType &&
    nearTap(p, singlePoint, downTime - lastTap)
  clearTimeout(tapTimer)
  if (!secondContact && (physicalMouse || !pairPoint)) commitTap()
  singlePoint = undefined
  physicalMods = [
    e.ctrlKey ? 'Ctrl' : '',
    e.shiftKey ? 'Shift' : '',
    e.altKey ? 'Alt' : '',
    e.metaKey ? 'Win' : '',
  ].filter(Boolean)
  start = last = p
  moved = multi = dragging = longPressed = false
  rightDrag = physicalMouse && e.button === 2
  single = singleAction(
    props.device.mode,
    physicalMouse,
    secondContact,
    physicalMouse && e.button === 1,
  )
  if ((!mouse.value && !secondContact) || physicalMouse) cursor.value = direct(p)
  scrollArea = 'surface'
  if (!physicalMouse)
    holdTimer = window.setTimeout(hold, secondContact ? dragHoldMs : longPressMs)
}

function move(e: PointerEvent) {
  if (
    !fingers.has(e.pointerId) &&
    !(e.pointerType === 'mouse' && !fingers.size)
  )
    return
  if (!fingers.size) {
    trackPointer(e)
    commitTap()
  }
  strokeTime = e.timeStamp
  pending.set(e.pointerId, point(e))
  if (!frame) frame = requestAnimationFrame(() => flush())
}
// Apply both fingers together, once per display frame. Always flush the
// final position before release, including a swipe shorter than one frame.
function flush(final = false) {
  if (frame) cancelAnimationFrame(frame)
  frame = 0
  if (!pending.size) return
  const p = pending.values().next().value!
  for (const [id, pt] of pending) if (fingers.has(id)) fingers.set(id, pt)
  pending.clear()
  if (!fingers.size) {
    cursor.value = direct(p)
    pointer('move')
    return
  }
  if (multi) {
    if (fingers.size !== 2) return
    const { center, span } = pair()
    // Wait for both contacts before comparing centroid and span, so the
    // first half of a horizontal swipe is not treated as a pinch.
    if (
      pairMode === 'pending' &&
      !final &&
      performance.now() - pairTime < 45 &&
      [...fingers.values()].some((v, i) => distance(v, pairStart[i]) < 1)
    )
      return
    pairMode = classifyPair(
      pairMode,
      Math.abs(span - initialDistance),
      distance(center, initialMid),
      mouse.value,
      doublePair,
    )
    if (pairMode === 'pending') return
    moved = true
    const delta = { x: center.x - mid.x, y: center.y - mid.y }
    if (pairMode === 'pinch') {
      zoom.value = limit((initialZoom * span) / initialDistance, 1, 6)
      const next = anchoredView(pinchAnchor, center, scale.value)
      moveView(next.x, next.y)
      keepPointerInFrame()
    } else if (pairMode === 'pan') {
      moveView(offset.value.x + delta.x, offset.value.y + delta.y)
    } else if (pairMode === 'drag') {
      if (!dragging) {
        pointer('down', true)
        dragging = rightDrag = true
      }
      relative(delta)
      pointer('move', true)
    } else swipe(delta, false)
    mid = center
    return
  }
  if (longPressed || (!moved && distance(start, p) < (physicalMouse ? 1 : 7))) return
  clearTimeout(holdTimer)
  if (pairPoint) commitTap()
  moved = true
  const delta = { x: p.x - last.x, y: p.y - last.y }
  last = p
  if (single === 'direct') single = directStroke(delta, strokeTime - downTime)
  if (single === 'pan') {
    moveView(offset.value.x + delta.x, offset.value.y + delta.y)
    keepPointerInFrame()
    return
  }
  if (single === 'scroll') {
    swipe(delta, true)
    return
  }
  if (single === 'drag' && !dragging) press(rightDrag)
  if (mouse.value && !physicalMouse) relative(delta)
  else cursor.value = direct(p)
  pointer('move', rightDrag)
}
function relative(delta: Point) {
  cursor.value = moveCursor(
    cursor.value,
    delta,
    scale.value,
    screen.value.logicalW,
    screen.value.logicalH,
    props.device.scale / 100,
  )
  ensureVisible()
}
function up(e: PointerEvent) {
  if (!fingers.has(e.pointerId)) return
  clearTimeout(holdTimer)
  if (!pending.size) strokeTime = e.timeStamp
  if (!multi || fingers.size === 2) pending.set(e.pointerId, point(e))
  flush(true)
  fingers.delete(e.pointerId)
  if (fingers.size) return
  if (dragging) {
    pointer('up', rightDrag)
    dragging = false
  } else if (!moved && multi) {
    if (mouse.value) {
      if (doublePair) tap(true)
      else {
        lastTwo = e.timeStamp
        pairPoint = initialMid
        tapTimer = window.setTimeout(commitTap, doubleTapMs)
      }
    }
  } else if (!moved && !longPressed && single !== 'pan') {
    if (pairPoint) commitTap()
    if (physicalMouse) tap(e.button === 2)
    else if (secondContact) {
      if (e.timeStamp - downTime < dragHoldMs) tap()
      tap()
    } else if (e.timeStamp - downTime >= longPressMs) tap(true)
    else {
      lastTap = e.timeStamp
      tapPointerType = e.pointerType
      singlePoint = start
      indicate()
      tapTimer = window.setTimeout(commitTap, doubleTapMs)
    }
  }
  physicalMods = []
  if (resizeDeferred && !singlePoint && !pairPoint) resize()
}
function lost(e: PointerEvent) {
  if (fingers.has(e.pointerId)) cancel()
}
function cancel() {
  clearTimeout(tapTimer)
  clearTimeout(holdTimer)
  hideTouch()
  if (frame) cancelAnimationFrame(frame)
  frame = 0
  pending.clear()
  fingers.clear()
  singlePoint = pairPoint = undefined
  abortDrag()
  physicalMods = []
  if (resizeDeferred && props.visible && surface.value) resize()
}
function abortDrag() {
  // Release a held button on cancellation, blur or a second touch.
  if (dragging) {
    const ratio = props.device.scale / 100
    send({
      type: 'pointer',
      action: 'up',
      modifiers: modifiers(),
      button: buttonFor(rightDrag, props.device.swap),
      buttons: 0,
      x: Math.round(cursor.value.x * ratio),
      y: Math.round(cursor.value.y * ratio),
    })
    keyboard.value?.release()
  }
  dragging = false
}
function scroll(e: WheelEvent) {
  commitTap()
  if (e.ctrlKey) setZoom(zoom.value * Math.exp(-e.deltaY * 0.004), point(e))
  else {
    const multiplier =
      e.deltaMode === 1 ? 24 : e.deltaMode === 2 ? bottom.value : 1
    const dx = e.shiftKey && !e.deltaX ? e.deltaY : e.deltaX
    const dy = e.shiftKey && !e.deltaX ? 0 : e.deltaY
    const at = direct(point(e))
    wheel(
      {
        x: (dx * multiplier) / scale.value,
        y: (dy * multiplier) / scale.value,
      },
      'surface',
      at,
    )
  }
}

// When the viewport moves independently, keep the cursor on screen. Otherwise
// the first relative movement would snap the entire view back to the old cursor.
function keepPointerInFrame() {
  if (!mouse.value) return
  const { x, y } = pos.value
  if (x < 0 || x >= W.value - 10 || y < 0 || y >= bottom.value - 14) {
    cursor.value = direct({
      x: limit(x, 20, W.value - 20),
      y: limit(y, 20, bottom.value - 20),
    })
    pointer('move')
  }
}
function toggleZoom() {
  cancel()
  if (mouse.value) {
    setZoom(zoom.value > 1 ? 1 : 2, pos.value)
    return
  }
  zoom.value = zoom.value > 1 ? 1 : 2
  moveView(0, 0)
}
const handleLocation = ref<Point>()
const handlePosition = computed(() => {
  const p = handleLocation.value || { x: W.value / 2, y: bottom.value * 0.326 }
  return {
    left: limit(p.x, 26, W.value - 26) + 'px',
    top: limit(p.y, Math.min(76, bottom.value / 2), bottom.value - 26) + 'px',
  }
})
let panStart: Point | undefined,
  panLast: Point | undefined,
  panId: number | undefined,
  panTap: Point | undefined
let panTime = -1000,
  relocate = false
function panHandle(e: PointerEvent) {
  if (e.type === 'pointerdown') {
    if (panId !== undefined) return
    capture(e)
    panId = e.pointerId
    panStart = panLast = point(e)
    relocate = nearTap(panStart, panTap, e.timeStamp - panTime)
    panTap = undefined
    return
  }
  if (e.pointerId !== panId || !panStart || !panLast) return
  const p = point(e)
  if (e.type === 'pointermove') {
    const delta = { x: p.x - panLast.x, y: p.y - panLast.y }
    if (relocate) handleLocation.value = p
    else {
      // Drag the viewport across the remote screen, not the remote mouse.
      moveView(
        offset.value.x - delta.x * zoom.value,
        offset.value.y - delta.y * zoom.value,
      )
      keepPointerInFrame()
    }
    panLast = p
    return
  }
  if (e.type === 'pointerup' && distance(panStart, p) < 5) {
    panTime = e.timeStamp
    panTap = p
  }
  panId = panLast = panStart = undefined
}
// FreeRDP discards its WebGL drawing buffer after presenting a frame.
// Move the live surface into the switcher without resizing its framebuffer.
const preview = shallowRef<HTMLElement | null>(null)
const deskStyle = computed(() => {
  const { logicalW: w, logicalH: h } = screen.value
  const ratio = Math.min(1000 / w, 490 / h)
  return {
    width: w + 'px',
    height: h + 'px',
    transformOrigin: '0 0',
    transform: preview.value
      ? `translate(${(1000 - w * ratio) / 2}px,${(490 - h * ratio) / 2}px) scale(${ratio})`
      : 'none',
  }
})
defineExpose({ preview, notice })
function switcher() {
  kbOpen.value = false
  emit('switcher')
}
let restoring = 0,
  resizeTimer = 0
let fittingFullscreen = false
let resizeDeferred = false
watch(() => props.mobileFullscreen, (active) => {
  fittingFullscreen = active && props.device.resolution === 'auto'
  resize()
}, { flush: 'post' })
function resize() {
  const width = surface.value?.clientWidth, height = surface.value?.clientHeight
  if (!width || !height) return
  layoutHeight.value = height
  clearTimeout(resizeTimer)
  if (kbOpen.value || restoring || !props.visible) return
  W.value = width
  H.value = height
  moveView(offset.value.x, offset.value.y)
  if (!window.oqz.display || (!remote.dynamic() && !fittingFullscreen)) return
  resizeTimer = window.setTimeout(() => {
    if (!props.visible || kbOpen.value || restoring || preview.value) return
    if (fingers.size || singlePoint || pairPoint) {
      resizeDeferred = true
      return
    }
    resizeDeferred = false
    const next = displayOnResize(screen.value, width, height, remote.dynamic(),
      props.device.scale, devicePixelRatio || 1, false, false, fittingFullscreen)
    fittingFullscreen = false
    if (next === screen.value) return
    // The framebuffer may resize later, or the server may refuse a new size.
    // Keep mapping touches to the displayed pixels until the canvas confirms it.
    window.oqz.resizeDisplay?.(next.width, next.height)
  }, 300)
}
const observer = new ResizeObserver(resize)
watch(kbOpen, (open) => {
  clearTimeout(restoring)
  restoring = 0
  if (!open) {
    stripTop.value = null
    swappingPad = false
    restoring = window.setTimeout(() => {
      restoring = 0
      resize()
    }, 420)
  }
})
watch(
  [
    () => remote.frame.width,
    () => remote.frame.height,
    () => props.device.resolution,
    () => props.device.scale,
    () => props.device.dynamic,
    () => props.device.audio,
    () => props.device.clipboard,
  ],
  (next, prev) => {
    if (next.slice(0, 5).every((v, i) => v === prev[i])) return publishDisplay()
    clearTimeout(resizeTimer)
    screen.value = configured()
    reset()
  },
)
watch(mouse, (enabled) => {
  cancel()
  if (enabled) ensureVisible()
})

watch(bottom, (v, old) => {
  // Do not follow the cursor through intermediate frames of the pad animation.
  if (swappingPad) return
  if (v < old) ensureVisible()
  else moveView(offset.value.x, offset.value.y)
})
watch(
  () => props.visible,
  (b) => {
    if (!b) {
      kbOpen.value = false
      cancel()
    } else {
      preview.value = null
      requestAnimationFrame(() => {
        if (props.visible && !kbOpen.value) { resize(); remote.focus() }
      })
    }
  },
)
onMounted(() => {
  W.value = surface.value!.clientWidth || innerWidth
  H.value = layoutHeight.value = surface.value!.clientHeight || innerHeight
  screen.value = configured()
  remote.mountSurface(desk.value!)
  observer.observe(surface.value!)
  window.screen.orientation?.addEventListener('change', resize)
  window.addEventListener('orientationchange', resize)
  reset()
  window.addEventListener('keydown', physical)
  window.addEventListener('blur', cancel)
  document.addEventListener('visibilitychange', cancel)
})
onUnmounted(() => {
  overlay.reset()
  observer.disconnect()
  clearTimeout(resizeTimer)
  window.screen.orientation?.removeEventListener('change', resize)
  window.removeEventListener('orientationchange', resize)
  cancel()
  clearTimeout(toastTimer)
  clearTimeout(restoring)
  window.removeEventListener('keydown', physical)
  window.removeEventListener('blur', cancel)
  document.removeEventListener('visibilitychange', cancel)
})
</script>
<template>
  <div
    class="session"
    @contextmenu.prevent
    @pointermove.capture="corner"
    @pointerleave="overlay.leave"
  >
    <RemoteStats v-if="visible && device.debug" :zoom="zoom" :dpi="device.scale" />
    <SessionAudio :id="device.id" :enabled="device.audio" :active="visible" />
    <div ref="surface" class="surface" :class="{ direct: !mouse }">
      <div
        :style="{
          width: screen.logicalW + 'px',
          height: screen.logicalH + 'px',
          transform:
            'translate(' +
            offset.x +
            'px,' +
            offset.y +
            'px) scale(' +
            scale +
            ')',
          transformOrigin: '0 0',
        }"
      >
        <Teleport :to="preview || 'body'" :disabled="!preview">
          <div ref="desk" class="desktop" :style="deskStyle" />
        </Teleport>
      </div>
      <div
        class="gesture-plane"
        :style="{ cursor: pointerStyle }"
        @pointerenter="trackPointer"
        aria-hidden="true"
        @pointerdown.stop.prevent="down"
        @pointermove.stop.prevent="move"
        @pointerup.stop.prevent="up"
        @lostpointercapture="lost"
        @pointercancel.stop="lost"
        @touchstart.stop.prevent
        @touchmove.stop.prevent
        @wheel.stop.prevent="scroll"
        @dragstart.prevent
      />
      <img
        v-if="mouse && !mousePointer && shape.image"
        class="cursor bitmap"
        :src="shape.image"
        alt=""
        :style="{ transform: `translate3d(${pos.x - shape.hotX}px,${pos.y - shape.hotY}px,0)` }"
      />
      <svg
        class="cursor"
        v-else-if="mouse && !mousePointer"
        :style="{ transform: 'translate3d(' + pos.x + 'px,' + pos.y + 'px,0)' }"
        viewBox="0 0 18 25"
      >
        <path
          d="M1 1L16 16H9.7l3.9 7.1-3.6 1.5-3.6-7.4L1 22Z"
          stroke="#101010"
          stroke-width="1.25"
          stroke-linejoin="round"
          fill="white"
        />
      </svg>
      <div
        v-else-if="touch && device.showTouches && !mouse"
        class="tap"
        :style="{ transform: 'translate3d(' + pos.x + 'px,' + pos.y + 'px,0)' }"
      />
    </div>
    <ConnectionBar
      :width="W"
      :visible="visible"
      :desktop-controls="desktopControls"
      :auto-hide="desktopControls && device.autoHideBar"
      @pin="emit('pin')"
      :zoomed="zoom > 1"
      :keyboard="kbOpen"
      @zoom="toggleZoom"
      @switcher="switcher"
      @keyboard="kbOpen = !kbOpen"
      @reveal="overlay.reveal()"
    />
    <FloatingFullscreen
      :show-fullscreen="showFullscreen"
      :space="space"
      @used="overlay.reveal(1600)"
    />
    <button
      v-if="!mouse && (zoom > 1 || kbOpen)"
      class="panHandle"
      :style="handlePosition"
      aria-label="平移"
      @pointerdown.prevent.stop="panHandle"
      @pointermove="panHandle"
      @pointerup="panHandle"
      @pointercancel="panHandle"
      @lostpointercapture="panHandle"
    >
      <Move :size="37" :stroke-width="1.05" />
    </button>
    <Keyboard
      v-if="kbOpen"
      ref="keyboard"
      :can-upload="canUpload"
      @upload="emit('upload')"
      @key="key"
      @text="typeText"
      @close="kbOpen = false"
      @right="tap(true)"
      @boundary="keyboardBoundary"
    />
    <div v-if="toast" class="notice" :style="{ bottom: space + 40 + 'px' }">
      {{ toast }}
    </div>
  </div>
</template>
<style scoped>
.surface {
  position: absolute;
  inset: 0;
  overflow: hidden;
  overflow: clip;
  overscroll-behavior: none;
}
.session {
  position: absolute;
  inset: 0 var(--edge-right) 0 var(--edge-left);
  overflow: clip;
  overscroll-behavior: none;
}
.gesture-plane {
  position: absolute;
  inset: 0;
  z-index: 1;
  touch-action: none;
  overscroll-behavior: none;
  user-select: none;
  -webkit-user-select: none;
  -webkit-touch-callout: none;
}
.surface {
  cursor: none;
  touch-action: none;
  background: black;
}
.direct,
.direct :deep(.desktop) {
  cursor: default;
}
.cursor,
.tap {
  position: absolute;
  left: 0;
  top: 0;
  z-index: 2;
  pointer-events: none;
  will-change: transform;
  width: 16px;
  filter: drop-shadow(1px 1px 1px #0003);
}
.cursor.bitmap {
  width: auto;
  max-width: none;
  filter: none;
}
.tap {
  border-radius: 50%;
  background: #168aed45;
  border: 1px solid #329dfd;
  width: 24px;
  height: 24px;
  translate: -50% -50%;
}
.panHandle {
  position: absolute;
  z-index: 3;
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 50%;
  background: #5557;
  box-shadow: 0 0 0 2px #7778;
  border: 2px solid #fff;
  color: white;
  transform: translate(-50%, -50%);
  touch-action: none;
  cursor: move;
}
.panHandle:active {
  background: #555a;
}
@media (max-width: 600px) {
  .cursor {
    width: 15px;
  }
}
</style>
