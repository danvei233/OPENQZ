import { reactive } from 'vue'
import type { Terminal } from '@xterm/xterm'
import type { RemoteInput, Device } from './session'
import { displayFor } from './display'

type Protocol = 'vmconnect' | 'rdp' | 'vnc' | 'ssh'
type Display = Extract<RemoteInput, { type: 'display' }>
type TerminalChannel = { close: () => void; done: Promise<unknown> }
type State = {
  phase: 'connecting' | 'desktop' | 'error' | 'login' | 'closed'
  message: string
}
declare global {
  interface Window {
    oqz: {
      info?: { protocol: Protocol; name: string; direct?: string }
      compatGraphics?: boolean
      traffic: { rx: number; tx: number; lastRx: number }
      state: State
      route?: string
      resume: boolean
      canRetry: boolean
      online: boolean
      display?: Display & { auto: boolean }
      resizeDisplay?(width: number, height: number): void
      video?: { preferHardware: boolean; support(): string }
      metrics?(): { frames?: number; resolution?: string; codec?: string; decoder: string; acceleration?: string; rtt?: number; kbps?: number }
      settings?: {
        apply(options: Device['rdp']): void
        read(): Device['rdp']
        valid(): boolean
        commitUsb(): boolean
        edit(active: boolean): void
      }
      exit(): void
      reopen(path?: 'direct' | 'relay'): void
      submit(user: string, password: string): void
      sdl(e: Event): void
      sendText(text: string): Promise<boolean>
      exitFullscreen?: () => Promise<void>
      rfb?: {
        sendKey(key: number): void
        sendCtrlAltDel(): void
        _handleMouseButton(
          x: number,
          y: number,
          down: boolean,
          mask: number,
        ): void
        _handleMouseMove(x: number, y: number): void
      }
    }
    sshApp: { start(cfg: object): Promise<TerminalChannel> }
  }
}
const engine = window.oqz
const frame = reactive({ width: 0, height: 0 })
const pointerShape = reactive({ css: '', image: '', hotX: 0, hotY: 0 })
function syncPointer() {
  const css = canvas?.style.cursor || ''
  if (css === pointerShape.css) return
  const bitmap = /url\(["']?(data:image\/png;base64,[\w+/=]+|blob:[^"')]+)["']?\)\s*(\d+)?\s*(\d+)?/i.exec(css)
  Object.assign(pointerShape, {
    css, image: bitmap?.[1] || '', hotX: Number(bitmap?.[2] || 0), hotY: Number(bitmap?.[3] || 0),
  })
}
let canvas: HTMLCanvasElement
let resizeObserver: MutationObserver
let held = 0
const aliases: Record<string, string> = {
  Ctrl: 'Control',
  Win: 'Meta',
  Del: 'Delete',
  Esc: 'Escape',
  AltGr: 'AltGraph',
  PgUp: 'PageUp',
  PgDn: 'PageDown',
}
const codes: Record<string, string> = {
  Control: 'ControlLeft',
  Alt: 'AltLeft',
  AltGraph: 'AltRight',
  Shift: 'ShiftLeft',
  Meta: 'MetaLeft',
  ' ': 'Space',
  '-': 'Minus',
  '.': 'Period',
  '/': 'Slash',
  ',': 'Comma',
  '=': 'Equal',
  ';': 'Semicolon',
  "'": 'Quote',
  '`': 'Backquote',
  '[': 'BracketLeft',
  ']': 'BracketRight',
  '\\': 'Backslash',
}
const vk: Record<string, number> = {
  Enter: 13,
  Tab: 9,
  Backspace: 8,
  Escape: 27,
  Delete: 46,
  Control: 17,
  Alt: 18,
  AltGraph: 18,
  Shift: 16,
  Meta: 91,
  ArrowUp: 38,
  ArrowDown: 40,
  ArrowLeft: 37,
  ArrowRight: 39,
  Insert: 45,
  Home: 36,
  End: 35,
  PageUp: 33,
  PageDown: 34,
  PrintScreen: 44,
}
const shifted = '~!@#$%^&*()_+{}|:"<>?'
const plain = "`1234567890-=[]\\;',./"
function dispatch(event: Event) {
  if (engine.rfb) canvas.dispatchEvent(event)
  else engine.sdl(event)
}
function keyEvent(key: string, down: boolean, mods: string[]) {
  key = aliases[key] || key
  const code =
    codes[key] ||
    (/^[a-z]$/i.test(key)
      ? 'Key' + key.toUpperCase()
      : /^\d$/.test(key)
        ? 'Digit' + key
        : key)
  const keyCode =
    vk[key] ||
    (/^F\d+$/.test(key)
      ? 111 + Number(key.slice(1))
      : key.toUpperCase().charCodeAt(0))
  dispatch(
    new KeyboardEvent(down ? 'keydown' : 'keyup', {
      key,
      code,
      keyCode,
      which: keyCode,
      location:
        code === 'AltRight'
          ? 2
          : code.endsWith('Left') && key !== 'ArrowLeft'
            ? 1
            : 0,
      bubbles: true,
      cancelable: true,
      ctrlKey: mods.includes('Ctrl'),
      altKey: mods.includes('Alt'),
      shiftKey: mods.includes('Shift'),
      metaKey: mods.includes('Win'),
    }),
  )
}
function combo(key: string, mods: string[] = []) {
  if (
    engine.rfb &&
    key === 'Del' &&
    mods.includes('Ctrl') &&
    mods.includes('Alt')
  )
    return engine.rfb.sendCtrlAltDel()
  const i = shifted.indexOf(key)
  if (i >= 0 || /^[A-Z]$/.test(key)) {
    if (!mods.includes('Shift')) mods = [...mods, 'Shift']
    key = i >= 0 ? plain[i] : key.toLowerCase()
  }
  const chord = [...mods, key]
  for (const k of chord) keyEvent(k, true, mods)
  for (const k of chord.reverse()) keyEvent(k, false, mods)
}
async function text(value: string) {
  if (engine.rfb) {
    for (const ch of value) {
      const point = ch.codePointAt(0)!
      engine.rfb.sendKey(point < 256 ? point : 0x1000000 + point)
    }
  } else if (engine.info?.protocol === 'rdp' && (await engine.sendText(value)))
    combo('v', ['Ctrl'])
  else if (/^[\x20-\x7e\n\t\r]*$/.test(value)) {
    for (const ch of value.replace(/\r\n?/g, '\n'))
      combo(ch === '\n' ? 'Enter' : ch === '\t' ? 'Tab' : ch)
  } else throw Error('当前控制台仅支持英文键盘，请使用 Web RDP 发送中文')
}
let dragKeys: string[] = []
const wheelDelta = [0, 0]
function pointer(e: Extract<RemoteInput, { type: 'pointer' | 'wheel' }>) {
  const rect = canvas.getBoundingClientRect()
  const x = Math.max(0, Math.min(canvas.width - 1, e.x)),
    y = Math.max(0, Math.min(canvas.height - 1, e.y))
  // SDL reads the full transformed CSS rectangle, including local pinch zoom.
  const cx = rect.left + x * rect.width / canvas.width
  const cy = rect.top + y * rect.height / canvas.height
  const init = {
    clientX: cx,
    clientY: cy,
    screenX: cx,
    screenY: cy,
    bubbles: true,
    cancelable: true,
    view: window,
  }
  if (e.type === 'wheel') {
    if (engine.rfb) {
      // noVNC clamps DOM wheel positions to CSS bounds. Use its native
      // framebuffer button path so a scaled desktop can scroll at either edge.
      for (const [axis, delta] of [e.deltaX, e.deltaY].entries()) {
        wheelDelta[axis] += delta
        if (Math.abs(wheelDelta[axis]) < 50) continue
        const mask = 1 << ((axis ? 3 : 5) + Number(wheelDelta[axis] > 0))
        engine.rfb._handleMouseButton(x, y, true, mask)
        engine.rfb._handleMouseButton(x, y, false, mask)
        wheelDelta[axis] = 0
      }
      return
    }
    dispatch(new PointerEvent('pointermove', {
      ...init, pointerId: 1, pointerType: 'mouse', isPrimary: true, button: -1, buttons: held,
    }))
    dispatch(
      new WheelEvent('wheel', {
        ...init,
        deltaX: e.deltaX,
        deltaY: e.deltaY,
        deltaMode: 0,
      }),
    )
    return
  }
  const { action, button } = e
  if (action === 'down') {
    dragKeys = [...e.modifiers]
    for (const mod of dragKeys) keyEvent(mod, true, dragKeys)
  }
  held = e.buttons
  if (engine.rfb) {
    // The Vue gesture plane already owns capture, so avoid noVNC's document overlay.
    if (action === 'move') engine.rfb._handleMouseMove(x, y)
    else engine.rfb._handleMouseButton(x, y, action === 'down', 1 << button)
  } else {
    const m = { ...init, button, buttons: held }
    if (action === 'down')
      dispatch(
        new PointerEvent('pointermove', {
          ...init,
          pointerId: 1,
          pointerType: 'mouse',
          isPrimary: true,
          button: -1,
        }),
      )
    dispatch(
      new PointerEvent('pointer' + action, {
        ...m,
        pointerId: 1,
        pointerType: 'mouse',
        isPrimary: true,
        button: action === 'move' ? -1 : button,
      }),
    )
    dispatch(new MouseEvent('mouse' + action, m))
  }
  if (action === 'up') {
    for (const mod of dragKeys.reverse()) keyEvent(mod, false, [])
    dragKeys = []
  }
}
export const remote = {
  frame,
  pointerShape,
  dynamic() {
    return engine.info?.protocol === 'rdp' && !!engine.display?.dynamic
  },
  mountSurface(root: HTMLElement) {
    const target =
      document.getElementById('canvas') || document.getElementById('oq-screen')!
    root.append(target)
    function sync() {
      canvas =
        target instanceof HTMLCanvasElement
          ? target
          : target.querySelector('canvas')!
      if (!canvas?.width || !canvas.height || engine.state.phase !== 'desktop')
        return
      frame.width = canvas.width
      frame.height = canvas.height
      syncPointer()
    }
    resizeObserver?.disconnect()
    resizeObserver = new MutationObserver(sync)
    resizeObserver.observe(target, {
      attributes: true,
      attributeFilter: ['width', 'height', 'style'],
      childList: true,
      subtree: true,
    })
    window.addEventListener('oq-state', sync)
    sync()
  },
  focus() {
    canvas?.focus({ preventScroll: true })
  },
  configure(d: Device) {
    if (engine.video) engine.video.preferHardware = d.preferHardware
    if (engine.info?.protocol !== 'rdp') return
    engine.settings?.apply(d.rdp)
    d.rdp = engine.settings?.read() ?? {}
    for (const [id, on] of [
      ['optAudio', d.audio],
      ['optClipboard', d.clipboard],
    ] as const) {
      const box = document.getElementById(id) as HTMLInputElement
      box.checked = on
    }
    const { width, height } = displayFor(
      innerWidth,
      innerHeight,
      d.resolution,
      d.scale,
      d.dynamic,
      devicePixelRatio || 1,
    )
    engine.display = {
      type: 'display',
      width,
      height,
      scale: d.scale,
      dynamic: d.dynamic,
      auto: d.resolution === 'auto',
      audio: d.audio,
      clipboard: d.clipboard,
    }
  },
  async input(e: RemoteInput) {
    if (e.type === 'display' || !canvas || !engine.online) return
    if (e.type === 'key') {
      if (e.key.length === 1 && /[^\x20-\x7e]/.test(e.key)) return text(e.key)
      combo(e.key, e.modifiers)
    } else if (e.type === 'text') await text(e.value)
    else pointer(e)
  },
  terminal(term: Terminal, notice: (s: string) => void) {
    const hostname =
      engine
        .info!.name.toLowerCase()
        .replace(/[^a-z0-9-]+/g, '-')
        .replace(/^-+|-+$/g, '')
        .slice(0, 54) || 'guest'
    Object.assign(term, { showMessage: notice })
    return window.sshApp.start({
      term,
      persist: false,
      gui: false,
      shortcuts: false,
      endpoints: [
        { name: hostname, url: `wss://${location.host}/api/v1/remote/socket` },
      ],
      autoConnect: { username: 'root', hostname, forwardAgent: false },
    })
  },
}
