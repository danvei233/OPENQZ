import test from 'node:test'
import assert from 'node:assert/strict'
import { createAdminEmbedSession, embedMessages, parseAdminOrigins } from '../src/admin-instance-embed.mjs'

const adminOrigin = 'http://127.0.0.1:15173'
const portalOrigin = 'http://127.0.0.1:15174'

function setup() {
  const sent = []
  const origins = new Set([adminOrigin, portalOrigin])
  const parent = { postMessage: (data, origin) => sent.push({ data, origin }) }
  const session = createAdminEmbedSession({ parent, origins })
  const init = (overrides = {}, event = {}) => session.receive({
    origin: adminOrigin,
    source: parent,
    data: { type: embedMessages.init, instanceId: 'vm-1', token: 'one', mode: 'dark', canWrite: true, ...overrides },
    ...event,
  })
  return { sent, parent, session, init }
}

test('accepts only valid origin configuration and exact parent window', () => {
  assert.deepEqual(parseAdminOrigins(' https://admin.example.com/ , https://other.example.com/path, *, null, https://example.com:8123 '), [
    'https://admin.example.com', 'https://example.com:8123',
  ])
  const { parent, init, session } = setup()
  assert.equal(init({}, { origin: 'https://untrusted.example' }), null)
  assert.equal(init({}, { source: { ...parent } }), null)
  assert.equal(init({ token: '' }), null)
  assert.equal(init({ mode: 'system' }), null)
  assert.equal(session.current, null)
  assert.deepEqual(init(), { instanceId: 'vm-1', token: 'one', mode: 'dark', canWrite: true, active: true })
})

test('allows credential rotation and theme updates without allowing instance switches', () => {
  const { init, parent, session } = setup()
  assert.equal(init({ instanceId: 'vm-2' }).instanceId, 'vm-2')
  assert.equal(init({ instanceId: 'vm-1', token: 'two' }), null)
  assert.equal(init({ instanceId: 'vm-2', token: 'two' }, { origin: portalOrigin }), null)
  assert.equal(init({ instanceId: 'vm-2', token: 'two', canWrite: false, active: false }).canWrite, false)
  assert.deepEqual(session.receive({ source: parent, origin: adminOrigin, data: { type: embedMessages.theme, mode: 'light' } }), {
    instanceId: 'vm-2', token: 'two', mode: 'light', canWrite: false, active: false,
  })
  assert.equal(session.receive({ source: parent, origin: adminOrigin, data: { type: embedMessages.active, active: true } }).active, true)
})

test('accepts numeric instance IDs and rotates a token received with a decimal string ID', () => {
  const { init, session } = setup()
  assert.equal(init({ instanceId: 420 }).instanceId, 420)
  assert.equal(init({ instanceId: '421', token: 'invalid' }), null)
  assert.equal(init({ instanceId: '420', token: 'two' }).instanceId, 420)
  assert.equal(session.current.token, 'two')
})

test('announces readiness and only notifies the initialized parent origin about the matching credential', () => {
  const { init, sent, session } = setup()
  session.announce()
  session.notify(embedMessages.expired, 'one')
  assert.deepEqual(sent, [
    { data: { type: embedMessages.ready }, origin: adminOrigin },
    { data: { type: embedMessages.ready }, origin: portalOrigin },
  ])
  init()
  init({ token: 'two' })
  session.notify(embedMessages.expired, 'one')
  session.notify(embedMessages.loaded)
  session.notify(embedMessages.expired, 'two')
  session.notify(embedMessages.expired, 'two')
  assert.deepEqual(sent.slice(2), [
    { data: { type: embedMessages.loaded }, origin: adminOrigin },
    { data: { type: embedMessages.expired }, origin: adminOrigin },
  ])
})

test('announces readiness to the known allowed parent origin', () => {
  const { sent, session } = setup()
  session.announce(portalOrigin)
  assert.deepEqual(sent, [{ data: { type: embedMessages.ready }, origin: portalOrigin }])
})

test('the instance console requests a theme change from its active parent workspace', () => {
  const { init, sent, session } = setup()
  session.requestTheme('light')
  assert.deepEqual(sent, [])

  init()
  session.requestTheme('auto')
  session.requestTheme('light')
  assert.deepEqual(sent, [{
    data: { type: 'openqz:instance-embed:theme-request', mode: 'light' },
    origin: adminOrigin,
  }])
  assert.equal(session.current.mode, 'dark')

  init({ active: false })
  session.requestTheme('light')
  assert.equal(sent.length, 1)
})
