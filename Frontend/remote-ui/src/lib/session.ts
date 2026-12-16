export type Mode = 'mouse' | 'touch'
export type Point = { x: number; y: number }
export type Device = {
  id: string
  protocol: 'rdp' | 'ssh'
  audio: boolean
  dynamic: boolean
  host: string
  name: string
  mode: Mode
  clipboard: boolean
  showTouches: boolean
  swap: boolean
  resolution: string
  scale: number
  debug: boolean
  autoHideBar: boolean
  preferHardware: boolean
  rdp: Record<string, unknown>
  fontSize?: number
  offline?: boolean
}
export const defaults: Device = {
  id: 'local',
  protocol: 'rdp',
  audio: true,
  dynamic: false,
  host: '',
  name: '',
  mode: 'mouse',
  clipboard: true,
  showTouches: false,
  swap: false,
  resolution: 'auto',
  scale: 175,
  debug: false,
  autoHideBar: true,
  preferHardware: true,
  rdp: {},
}
export const linux: Device = {
  ...defaults,
  id: 'linux',
  host: 'linux.local',
  name: 'Linux SSH',
  protocol: 'ssh',
  audio: false,
}
export function upgradeDevices(data: Device[]) {
  const result = data.map((d) => ({
    ...defaults,
    ...d,
    showTouches: d.showTouches === true,
  }))
  if (!data.some((d) => 'protocol' in d)) result.push({ ...linux })
  return result
}
export type RemoteInput =
  | {
      type: 'pointer'
      action: 'move' | 'down' | 'up'
      button: 0 | 2
      /** Held button mask after this event, including during moves. */
      buttons: 0 | 1 | 2
      x: number
      y: number
      modifiers: string[]
    }
  | {
      type: 'wheel'
      x: number
      y: number
      delta: number
      deltaX: number
      deltaY: number
    }
  | { type: 'key'; key: string; modifiers: string[] }
  | { type: 'text'; value: string }
  | {
      type: 'display'
      width: number
      height: number
      scale: number
      clipboard: boolean
      audio: boolean
      dynamic: boolean
    }
export const limit = (v: number, min: number, max: number) =>
  Math.max(min, Math.min(v, max))
export function screenSize(w: number, h: number, res: string, dpi: number) {
  const [width, height] =
    res === 'auto'
      ? [Math.round(w < h ? 872 : Math.max(1366, w * 1.25)), 0]
      : res.split('x').map(Number)
  const pxHeight = height || Math.round((h * width) / w)
  return {
    width,
    height: pxHeight,
    logicalW: (width * 100) / dpi,
    logicalH: (pxHeight * 100) / dpi,
  }
}
export function mapPoint(
  p: Point,
  offset: Point,
  scale: number,
  w: number,
  h: number,
  pixelRatio = 1,
): Point {
  return {
    x: limit((p.x - offset.x) / scale, 0, w - 1 / pixelRatio),
    y: limit((p.y - offset.y) / scale, 0, h - 1 / pixelRatio),
  }
}
export function moveCursor(
  p: Point,
  delta: Point,
  scale: number,
  w: number,
  h: number,
  pixelRatio = 1,
) {
  return {
    x: limit(p.x + delta.x / scale, 0, w - 1 / pixelRatio),
    y: limit(p.y + delta.y / scale, 0, h - 1 / pixelRatio),
  }
}
export function buttonFor(right: boolean, swap: boolean): 0 | 2 {
  return right !== swap ? 2 : 0
}
export function anchorZoom(point: Point, previous: Point, factor: number) {
  return {
    x: point.x - (point.x - previous.x) * factor,
    y: point.y - (point.y - previous.y) * factor,
  }
}
export const modifierKeys = ['Win', 'Shift', 'Ctrl', 'Alt', 'AltGr']
export const shortcutKeys = [...modifierKeys, 'Del', 'Esc', 'Tab']
export const navigation = [
  'Home',
  'ArrowUp',
  'PgUp',
  'ArrowLeft',
  '',
  'ArrowRight',
  'End',
  'ArrowDown',
  'PgDn',
  'Insert',
  'Delete',
  'Enter',
]
export const numbers = [
  '7',
  '8',
  '9',
  '4',
  '5',
  '6',
  '1',
  '2',
  '3',
  '0',
  '.',
  'Enter',
]
export const fitScale = (
  w: number,
  h: number,
  logicalW: number,
  logicalH: number,
) => Math.min(w / logicalW, h / logicalH)
export function axisOffset(value: number, viewport: number, content: number) {
  return content <= viewport
    ? (viewport - content) / 2
    : limit(value, viewport - content, 0)
}

// The layout viewport can already have been resized by an Android WebView.
// Never subtract the part already removed by the host a second time.
export function keyboardGeometry(
  restingHeight: number,
  layoutBottom: number,
  visualBottom: number,
  extended: boolean,
  keyboard?: { top: number; height: number; width: number },
  viewportWidth = 0,
) {
  if (extended) return { native: false, inset: 0 }
  // The toolbar already sits at the layout bottom. Only reserve occlusion
  // *inside* that box. Client-space IME top is authoritative for an overlay.
  const usable = (y: number) =>
    Number.isFinite(y) && y >= 64 && restingHeight - y > 90
  const layoutResized = usable(layoutBottom)
  const visual = usable(visualBottom) ? visualBottom : layoutBottom
  const full = !viewportWidth || (keyboard?.width ?? 0) >= viewportWidth * 0.9
  const api =
    keyboard &&
    full &&
    keyboard.width > 0 &&
    keyboard.height > 0 &&
    usable(keyboard.top)
      ? keyboard.top
      : undefined
  const alreadyFits = layoutResized && visual >= layoutBottom - 1
  const edge = alreadyFits
    ? layoutBottom
    : Math.min(layoutBottom, api ?? visual)
  // A height alone is not an edge. Never infer its origin from the screen.
  return { native: usable(edge), inset: Math.max(0, layoutBottom - edge) }
}

export const distance = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y)
export const midpoint = (a: Point, b: Point) => ({
  x: (a.x + b.x) / 2,
  y: (a.y + b.y) / 2,
})
export const doubleTapMs = 340
export const longPressMs = 500
export const dragHoldMs = 140
export function nearTap(a: Point, b: Point | undefined, elapsed: number) {
  return !!b && elapsed >= 0 && elapsed < doubleTapMs && distance(a, b) <= 28
}
export type PairMode = 'pending' | 'scroll' | 'pinch' | 'drag' | 'pan'
export function classifyPair(
  prev: PairMode,
  spanChange: number,
  travel: number,
  mouse: boolean,
  double: boolean,
): PairMode {
  if (prev !== 'pending') return prev
  // A finger can land a frame earlier than its partner. Don't switch a
  // committed two-finger scroll into a zoom because their spacing drifts.
  if (spanChange >= 7 && spanChange > travel * 1.15) return 'pinch'
  if (travel < 5) return 'pending'
  return !mouse ? 'pan' : double ? 'drag' : 'scroll'
}
export function singleAction(
  mode: Mode,
  physical: boolean,
  double: boolean,
  middle: boolean,
) {
  if (middle) return 'pan'
  if (physical || double) return 'drag'
  return mode === 'mouse' ? 'cursor' : 'direct'
}
// The framebuffer doesn't expose the demo's window/scrollbar hit targets.
// Keep a fast vertical swipe for scrolling; a short pause or sideways stroke
// grabs the object at the initial contact. Lock the decision until lift.
export function directStroke(delta: Point, elapsed: number) {
  return elapsed >= dragHoldMs || Math.abs(delta.x) >= Math.abs(delta.y)
    ? 'drag' : 'scroll'
}
export function anchoredView(anchor: Point, center: Point, scale: number) {
  return { x: center.x - anchor.x * scale, y: center.y - anchor.y * scale }
}

export function barFraction(initial: number, dx: number, travel: number) {
  return travel > 0 ? limit(initial + dx / travel, 0, 1) : 0.5
}

// Lock a clearly horizontal or vertical swipe. A diagonal remains free.
export type ScrollAxis = 'x' | 'y' | 'both'
export function swipeAxis(delta: Point): ScrollAxis {
  const x = Math.abs(delta.x),
    y = Math.abs(delta.y)
  return x > 1.65 * y ? 'x' : y > 1.65 * x ? 'y' : 'both'
}
export function wheelVector(delta: Point, axis: ScrollAxis, scale: number) {
  return {
    x: axis === 'y' || !delta.x ? 0 : -delta.x / scale,
    y: axis === 'x' || !delta.y ? 0 : -delta.y / scale,
  }
}
export type ScrollArea =
  'files' | 'navigation' | 'title' | 'surface' | 'trackX' | 'trackY'
