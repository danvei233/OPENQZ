import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'

const window = {}
vm.runInNewContext(readFileSync(new URL('../public/remote/rdp/dead-watch.js', import.meta.url), 'utf8'), { window })
function simulate(sample, seconds = 40) {
  const watch = window.freerdpDeadWatch.create()
  for (let t = 1; t <= seconds; t++) {
    const result = watch.tick({ now: t * 1000, paints: 1, input: 0, messages: Math.min(t, 6), lastMessage: Math.min(t, 6) * 1000,
      pending: 0, read: 0, sent: 0, buffered: 0, actions: 0, ...sample(t) })
    if (result) return [t, result.reason]
  }
  return null
}
test('quiet Windows desktop after sound stops stays connected', () => {
  assert.equal(simulate(() => ({})), null)
})
test('incoming traffic with a blocked FreeRDP reader triggers recovery', () => {
  assert.deepEqual(simulate(t => ({ messages: t, pending: t * 32, read: 1 })), [13, 'reader'])
  assert.equal(simulate(t => ({ messages: t, pending: 256, read: t })), null)
})
test('detect a stuck upload but allow a full buffer with steady progress', () => {
  assert.deepEqual(simulate(t => ({ sent: t * 64, buffered: t * 64 })), [16, 'writer'])
  assert.equal(simulate(t => ({ sent: t * 128, buffered: t * 64 })), null)
})
test('repeated unanswered actions require actual sends; a reply or background gap resets the wait', () => {
  const actions = t => ({ actions: Number(t >= 7) + Number(t >= 11), sent: t * 16 })
  assert.deepEqual(simulate(actions), [25, 'silent'])
  assert.equal(simulate(t => ({ ...actions(t), sent: 0 })), null)
  assert.equal(simulate(t => ({ ...actions(t), messages: t })), null)
  assert.equal(simulate(t => ({ ...actions(t), now: 1000 * t + (t > 12 ? 90000 : 0) })), null)
})

test('pending video copy can stall even when the receive queue is empty', () => {
  assert.deepEqual(simulate(t => ({ copy: 1, messages: t })), [13, 'decoder'])
  assert.equal(simulate(t => ({ copy: t, messages: t })), null)
})

test('detect frozen graphics despite regular incoming packets, including a stalled input loop', () => {
  const activity = t => ({ messages: t, actions: Math.floor(Math.max(0, t - 150) / 4), sent: t * 10 })
  assert.deepEqual(simulate(activity, 200), [166, 'graphics'])
  assert.deepEqual(simulate(t => ({ ...activity(t), sent: 0 }), 200), [166, 'graphics'])
  assert.equal(simulate(t => ({ ...activity(t), paints: Math.floor(t / 9) }), 200), null)
  assert.equal(simulate(t => ({ ...activity(t), paints: null }), 200), null)
  assert.equal(simulate(t => ({ messages: t, actions: Math.min(t, 3) }), 220), null)
})

test('a decoder accepting new input without producing any more frames stalls independently of network traffic', () => {
  assert.deepEqual(simulate(t => ({ videoInput: t, videoOutput: 1, messages: t, paints: t })), [14, 'decoder'])
  assert.equal(simulate(t => ({ videoInput: t, videoOutput: Math.floor(t / 4) })), null)
  assert.equal(simulate(t => ({ videoInput: Math.min(t, 4), videoOutput: 1 })), null)
})

async function session(hash, storage = new Map()) {
  const sockets = [], requests = [], timers = new Map()
  const document = new EventTarget()
  const location = { hash, host: 'master.test', pathname: '/remote/rdp/index.html', reload() { this.reloaded = true } }
  const window = new EventTarget()
  window.WebSocket = class {
    constructor(url) { this.url = url; sockets.push(this) }
    send() {}
    close() { this.closed = true }
  }
  const user = { value: '', dispatchEvent() {} }
  document.getElementById = () => user
  const env = { window, location, document, EventTarget, Event, CustomEvent, MessageEvent, performance,
    navigator: { onLine: true }, history: { replaceState(_, __, url) { location.hash = url.slice(location.pathname.length) } },
    setTimeout(fn, ms) { timers.set(ms, fn); return ms }, clearTimeout(ms) { timers.delete(ms) },
    sessionStorage: { getItem: k => storage.get(k), setItem: (k,v) => storage.set(k,v) },
    fetch: async (_, { headers }) => {
      requests.push(headers)
      return { ok: true, json: async () => ({ protocol: 'rdp', direct: 'wss://node.test/', ticket: 'ticket', resume: 'b'.repeat(43) }) }
    },
  }
  vm.runInNewContext(readFileSync(new URL('../public/remote/remote.js', import.meta.url), 'utf8'), env)
  document.dispatchEvent(new Event('DOMContentLoaded'))
  const engine = window.oqz
  await engine.ready
  const transport = engine.prepareRDP()
  await new Promise(resolve => setImmediate(resolve))
  const ws = sockets[0]
  ws.onmessage({ data: '{"ready":true}' })
  await transport
  const client = new window.WebSocket('unused')
  await new Promise(resolve => setImmediate(resolve))
  engine.show()
  return { engine, client, ws, requests, timers, location, document }
}
test('preconnected socket counts each payload once and recovery uses a fresh relay grant', async () => {
  const a = await session('#' + 'a'.repeat(43))
  assert.equal(a.ws.url, 'wss://node.test/')
  a.ws.onmessage({ data: new ArrayBuffer(8192) })
  a.client.send(new Uint8Array(42))
  assert.equal(a.engine.traffic.rx, 8192)
  assert.equal(a.engine.traffic.tx, 42)
  a.engine.recover('silent')
  a.document.hidden = true
  a.document.dispatchEvent(new Event('visibilitychange'))
  a.document.hidden = false
  a.document.dispatchEvent(new Event('visibilitychange'))
  a.timers.get(900)()
  assert.equal(a.location.reloaded, true)
  const b = await session(a.location.hash)
  assert.equal(b.requests[0]['X-Remote-Resume'], '1')
  assert.equal(b.requests[0].Authorization, 'Bearer ' + 'b'.repeat(43))
  assert.equal(b.ws.url, 'wss://master.test/api/v1/remote/socket')
  assert.equal(b.location.hash, '')
  assert.equal(b.engine.traffic.tx, 0)
})

test('high bandwidth requests LAN graphics without disabling compression or overriding explicit options', () => {
  const context = {}
  vm.runInNewContext(readFileSync(new URL('../public/remote/rdp/options.js', import.meta.url), 'utf8'), context)
  const resolve = (strategy, extra) => Array.from(context.FreeRDPOptions.resolve({ strategy }, extra, {}))
  assert.ok(resolve('quality').includes('/network:lan'))
  assert.ok(!resolve('quality').includes('-compression'))
  for (const preference of [undefined, 'recommended', 'bandwidth']) assert.ok(resolve(preference).includes('/network:lan'))
  assert.deepEqual(resolve('quality', '/network:auto').filter(arg => arg.startsWith('/network:')), ['/network:auto'])
})

test('decoder recovery requests a fresh session with compatibility graphics only for this reconnect', async () => {
  const a = await session('#' + 'a'.repeat(43))
  a.engine.recover('decoder')
  a.timers.get(900)()
  const b = await session(a.location.hash)
  assert.equal(b.requests[0]['X-Remote-Resume'], '1')
  assert.equal(b.engine.compatGraphics, true)
  assert.equal(a.engine.compatGraphics, false)
})
