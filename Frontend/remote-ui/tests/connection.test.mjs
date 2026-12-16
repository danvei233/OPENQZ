import test from 'node:test'
import assert from 'node:assert/strict'
import { newActivityId, connectionCycle } from '../src/lib/connection.ts'
import { defaults } from '../src/lib/session.ts'

test('Tap indicator starts off for direct touch', () => {
  assert.equal(defaults.showTouches, false)
})
test('Each connection gets its own activity ID', () => {
  const id = newActivityId()
  assert.match(
    id,
    /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/,
  )
  assert.notEqual(id, newActivityId())
})
function setup(t) {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  const events = []
  let online = true
  const cycle = connectionCycle(
    (n) => events.push(n),
    () => events.push('ready'),
    () => online,
  )
  return {
    events,
    cycle,
    tick: (n) => t.mock.timers.tick(n),
    network: (v) => (online = v),
  }
}
test('Initial connection can be canceled without reopening later', (t) => {
  const { cycle, events, tick } = setup(t)
  cycle.start(false)
  tick(1000)
  cycle.cancel()
  tick(8000)
  assert.deepEqual(events, [0])
  cycle.start(false)
  tick(1800)
  assert.deepEqual(events, [0, 0, 'ready'])
})
test('Retry increments, then succeeds once when the network is available', (t) => {
  const { cycle, events, tick } = setup(t)
  cycle.start(true)
  tick(2100)
  tick(2100)
  cycle.online()
  tick(650)
  assert.deepEqual(events, [1, 2, 'ready'])
})
test('Offline retry waits for online and respects cancellation', (t) => {
  const { cycle, events, tick, network } = setup(t)
  network(false)
  cycle.start(true)
  tick(2100)
  tick(2100)
  assert.deepEqual(events, [1, 2, 3])
  network(true)
  cycle.online()
  tick(650)
  assert.deepEqual(events, [1, 2, 3, 'ready'])
  cycle.start(true)
  cycle.cancel()
  cycle.online()
  tick(6500)
  assert.deepEqual(events, [1, 2, 3, 'ready', 1])
})
