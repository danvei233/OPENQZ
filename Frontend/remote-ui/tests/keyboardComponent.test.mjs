// Exercise the real Vue SFC against deterministic host geometry. This models
// Vue lifecycle, events, timers and emitted styles, not a mobile compositor.
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { setTimeout as wait } from 'node:timers/promises'
import { createRenderer, nextTick, defineComponent } from 'vue'
import { parse, compileScript } from 'vue/compiler-sfc'
import ts from 'typescript'
import * as session from '../src/lib/session.ts'
import * as dock from '../src/lib/keyboardDock.ts'
import * as swap from '../src/lib/keyboardSwap.ts'
import * as device from '../src/lib/inputDevice.ts'
import * as vue from 'vue'

const vk = Object.assign(new EventTarget(), { overlaysContent: false })
const vv = Object.assign(new EventTarget(), { height: 792, offsetTop: 0 })
const full = Object.assign(new EventTarget(), { matches: true })
const win = Object.assign(new EventTarget(), {
  innerHeight: 792,
  innerWidth: 360,
  visualViewport: vv,
  setTimeout,
  setInterval,
})
win.top = win
Object.assign(globalThis, {
  window: win,
  document: new EventTarget(),
  devicePixelRatio: 1.94,
  screen: {
    height: 792,
    width: 360,
    availHeight: 792,
    orientation: Object.assign(new EventTarget(), { type: 'portrait-primary' }),
  },
  location: { search: '' },
  matchMedia: (q) =>
    q === '(display-mode: fullscreen)'
      ? full
      : { matches: q === '(pointer: coarse)' },
  ResizeObserver: class {
    observe() {}
    disconnect() {}
  },
  requestAnimationFrame: (cb) => setTimeout(cb, 10),
  cancelAnimationFrame: clearTimeout,
})
Object.defineProperty(navigator, 'virtualKeyboard', {
  value: vk,
  configurable: true,
})

function component() {
  const file = new URL('../src/components/Keyboard.vue', import.meta.url)
  const { descriptor } = parse(readFileSync(file, 'utf8'), {
    filename: file.pathname,
  })
  const { content } = compileScript(descriptor, {
    id: 'ime',
    inlineTemplate: true,
  })
  const { outputText } = ts.transpileModule(content, {
    compilerOptions: {
      module: ts.ModuleKind.CommonJS,
      target: ts.ScriptTarget.ES2022,
    },
  })
  const blank = defineComponent({ render: () => null })
  const modules = {
    vue,
    '../lib/inputDevice': device,
    '../lib/keyboardDock': dock,
    '../lib/session': session,
    '../lib/keyboardSwap': swap,
    '../lib/fullscreen': { fullscreen: vue.ref(false) },
    './Glyph.vue': { default: blank },
    'lucide-vue-next': new Proxy({}, { get: () => blank }),
  }
  const out = {}
  new Function('require', 'exports', outputText)((name) => modules[name], out)
  return out.default
}
class Host {
  constructor(tag) {
    this.tag = tag
  }
  props = {}
  children = []
  offsetWidth = 0
  offsetHeight = 0
  style = { setProperty() {} }
  get offsetTop() {
    return this.props.class === 'insetProbe' ? 494 : 0
  }
  get clientHeight() {
    return win.innerHeight
  }
  getBoundingClientRect() {
    if (this.props.class === 'padProbe') return { height: 242 }
    if (this.props.class === 'strip') {
      const style = this.parentElement.props.style
      return {
        height: 48,
        bottom: style.top
          ? parseFloat(style.top) + 48
          : Number(style.bottom.match(/- ([.\d]+)px/)?.[1] || win.innerHeight),
      }
    }
    return { bottom: win.innerHeight }
  }
  focus() {
    document.activeElement = this
  }
  blur() {
    document.activeElement = null
    this.props.onBlur?.()
  }
  find(predicate) {
    if (predicate(this)) return this
    for (const child of this.children) {
      const found = child.find(predicate)
      if (found) return found
    }
  }
}
const renderer = createRenderer({
  createElement: (tag) => new Host(tag),
  createComment: () => new Host('comment'),
  createText: () => new Host('text'),
  setText() {},
  setElementText() {},
  parentNode: (n) => n.parentElement,
  nextSibling: (n) =>
    n.parentElement.children[n.parentElement.children.indexOf(n) + 1],
  insert(n, p, before) {
    n.parentElement = p
    p.children.splice(
      before ? p.children.indexOf(before) : p.children.length,
      0,
      n,
    )
  },
  remove(n) {
    const list = n.parentElement.children
    list.splice(list.indexOf(n), 1)
  },
  patchProp(n, k, prev, value) {
    n.props[k] = value
  },
})
const Keyboard = component()
const tick = async () => {
  await nextTick()
  await nextTick()
}
function mount(terminal = false) {
  full.matches = true
  win.innerHeight = vv.height = 792
  vk.boundingRect = { width: 0, height: 0, top: 0 }
  const root = new Host('root')
  const state = { edge: null, close: 0, space: 0 }
  const app = renderer.createApp(Keyboard, {
    terminal,
    onEdge: (y) => (state.edge = y),
    onClose: () => state.close++,
    onSpace: (s) => (state.space = s),
  })
  app.mount(root)
  const byClass = (cls) =>
    root.find((n) => n.props.class?.split(' ').includes(cls))
  const tap = (k) =>
    root.find((n) => n.props['aria-label'] === k).props.onClick()
  return { byClass, state, tap, unmount: () => app.unmount() }
}
async function geometry(top = 0, width = 360, height = 792 - top) {
  vk.boundingRect = top
    ? { top, width, height }
    : { width: 0, height: 0, top: 0 }
  vk.dispatchEvent(new Event('geometrychange'))
  await tick()
}

for (const terminal of [false, true]) {
  test(
    (terminal ? 'SSH' : 'Windows') +
      ' transitions between dock, floating keyboard and dismissal',
    async (t) => {
      const app = mount(terminal)
      t.after(app.unmount)
      assert.equal(vk.overlaysContent, false)
      await geometry(494)
      assert.equal(app.state.edge, 494)
      const probe = app.byClass('insetProbe')
      probe.offsetHeight = 335
      await geometry(494)
      assert.equal(app.state.edge, 494)
      await geometry(445, 190, 230)
      assert.equal(app.state.edge, null)
      assert.equal(app.state.space, 0)
      assert.equal(app.state.close, 0)
      probe.offsetWidth = 360
      probe.offsetHeight = 298
      await geometry()
      assert.equal(app.state.edge, 494)
      probe.offsetHeight = 0
      await geometry()
      await wait(230)
      assert.equal(app.state.close, 1)
    },
  )
}
test('native layout ownership, stable 123/ABC target, delayed native opening and full layout restoration', async (t) => {
  const app = mount()
  t.after(app.unmount)
  const input = document.activeElement
  await geometry(494)
  app.tap('123')
  assert.equal(document.activeElement, null)
  await geometry()
  win.innerHeight = 736
  win.dispatchEvent(new Event('resize'))
  await wait(370)
  const panel = app.byClass('keyboard')
  assert.ok(app.byClass('extended'))
  assert.equal(panel.props.style.top, '502px')
  assert.equal(panel.props.style.bottom, '0px')
  win.innerHeight = 792
  win.dispatchEvent(new Event('resize'))
  await tick()
  assert.equal(panel.props.style.top, '502px')
  assert.equal(panel.props.style.bottom, '0px')
  app.tap('ABC')
  assert.equal(document.activeElement, input)
  await wait(380)
  assert.match(panel.props.style.bottom, /494px/)
  await geometry(494)
  assert.equal(app.state.edge, 494)
  assert.equal(app.state.close, 0)
  full.matches = false
  full.dispatchEvent(new Event('change'))
  await tick()
  assert.equal(vk.overlaysContent, false)
  assert.equal(app.state.edge, 494)
})
test('resizes-content follows the layout without double compensation', async (t) => {
  const app = mount()
  t.after(app.unmount)
  const input = document.activeElement
  for (const height of [494, 460, 494]) {
    vv.height = win.innerHeight = height
    win.dispatchEvent(new Event('resize'))
    await tick()
    assert.equal(vk.overlaysContent, false)
    assert.equal(app.state.edge, null)
    assert.equal(app.byClass('keyboard').props.style.bottom, '0px')
    assert.equal(document.activeElement, input)
  }
})

test('quick reversal keeps the same row and releases an absent IME after ABC', async (t) => {
  const app = mount()
  t.after(app.unmount)
  const input = document.activeElement
  await geometry(494)
  const row = app.byClass('strip')
  row.scrollLeft = 340
  app.tap('123')
  await geometry()
  await wait(60)
  app.tap('ABC')
  await geometry(494)
  await wait(360)
  assert.equal(app.byClass('strip'), row)
  assert.equal(row.scrollLeft, 340)
  assert.equal(document.activeElement, input)
  assert.equal(app.state.edge, 494)
  app.tap('123')
  await geometry()
  await wait(350)
  app.tap('ABC')
  await wait(1250)
  assert.equal(app.state.edge, null)
  assert.equal(document.activeElement, input)
  assert.equal(app.state.close, 0)
})
test('rotation during the pad transition discards portrait positioning', async (t) => {
  const app = mount()
  t.after(() => {
    app.unmount()
    win.innerWidth = 360
    screen.orientation.type = 'portrait-primary'
  })
  await geometry(494)
  app.tap('123')
  await geometry()
  win.innerWidth = 792
  vv.height = win.innerHeight = 360
  screen.orientation.type = 'landscape-primary'
  screen.orientation.dispatchEvent(new Event('change'))
  await tick()
  const panel = app.byClass('keyboard')
  assert.ok(app.byClass('extended'))
  assert.equal(panel.props.style.top, undefined)
  assert.equal(panel.props.style.bottom, '0px')
  app.tap('ABC')
  await geometry(172, 792, 188)
  assert.equal(app.state.edge, 172)
})

test('uses API top rather than subtracting height, then follows the visual viewport alone', async (t) => {
  const app = mount()
  t.after(app.unmount)
  vv.height = 510
  await geometry(494, 360, 282)
  assert.equal(app.state.edge, 494)
  vv.height = 480
  await geometry()
  assert.equal(app.state.edge, 480)
})
test('floating keyboard reports dismissal while input retains focus', async (t) => {
  const app = mount(true)
  t.after(app.unmount)
  await geometry(395, 200, 200)
  assert.equal(app.state.edge, null)
  await geometry()
  await wait(230)
  assert.equal(app.state.close, 1)
})

test('late native layout recovery after 123 completes without tapping the window', async (t) => {
  const app = mount()
  t.after(app.unmount)
  vv.height = win.innerHeight = 494
  win.dispatchEvent(new Event('resize'))
  await tick()
  app.tap('123')
  await wait(350)
  assert.equal(app.byClass('keyboard').props.style.top, '446px')
  vv.height = win.innerHeight = 792
  win.dispatchEvent(new Event('resize'))
  await tick()
  assert.equal(app.byClass('keyboard').props.style.top, '502px')
  assert.equal(app.byClass('keyboard').props.style.bottom, '0px')
})
test('overlay mode keeps 792 layout and anchors both clients to API top, no height guessing', async (t) => {
  dock.sessionPolicy.set(true, vk)
  t.after(() => dock.sessionPolicy.set(false))
  for (const terminal of [false, true]) {
    const app = mount(terminal)
    try {
      await geometry(494, 360, 282)
      assert.equal(win.innerHeight, 792)
      assert.equal(app.state.edge, 494)
      assert.equal(vk.overlaysContent, true)
      await geometry(460, 360, 316)
      assert.equal(app.state.edge, 460)
    } finally {
      app.unmount()
    }
  }
})
test('missing overlay geometry restores native resize without losing focus', async (t) => {
  dock.sessionPolicy.set(true, vk)
  const app = mount()
  t.after(() => {
    app.unmount()
    dock.sessionPolicy.set(false)
  })
  const input = document.activeElement
  await wait(1050)
  assert.equal(vk.overlaysContent, true)
  await wait(600)
  assert.equal(vk.overlaysContent, false)
  assert.equal(document.activeElement, input)
  win.innerHeight = vv.height = 454
  win.dispatchEvent(new Event('resize'))
  await tick()
  assert.equal(app.byClass('keyboard').props.style.bottom, '0px')
})
