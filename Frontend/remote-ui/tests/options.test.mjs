import test from 'node:test'
import assert from 'node:assert/strict'
import { defaults, upgradeDevices } from '../src/lib/session.ts'
import { displayFor, displayOnResize } from '../src/lib/display.ts'
import { demoShell, encodeKey } from '../src/lib/shell.ts'
test('Legacy devices keep preferences and receive a single Linux entry', () => {
  const d = upgradeDevices([{ id: 'abc', clipboard: false }])
  assert.equal(d[0].clipboard, false)
  assert.equal(d[0].audio, true)
  assert.equal(d[0].dynamic, false)
  assert.equal(d[1].protocol, 'ssh')
  assert.deepEqual(upgradeDevices(d), d)
  assert.equal(upgradeDevices(d.slice(0, 1)).length, 1)
})
test('Fixed remote size tolerates tall, short and inverted browser windows', () => {
  for (const res of ['auto', '1604x768']) {
    const screen = displayFor(360, 780, res, 125, false, 2)
    assert.equal(
      displayOnResize(screen, 1280, 600, false, 125, 1, false, false),
      screen,
    )
    const flipped = displayOnResize(
      screen,
      780,
      360,
      false,
      125,
      2,
      true,
      false,
    )
    assert.equal(flipped.logicalW, screen.logicalH)
    assert.equal(flipped.height, screen.width)
    assert.deepEqual(
      displayOnResize(flipped, 360, 780, false, 125, 2, true, false),
      screen,
    )
  }
})
test('Auto fullscreen fits 752 once without following the IME or subsequent resizes', () => {
  const tab = displayFor(360, 680, 'auto', 125, false, 3)
  const update = (prev, h, typing, entering) =>
    displayOnResize(prev, 360, h, false, 125, 3, false, typing, entering)
  assert.equal(update(tab, 454, true, true), tab)
  const full = update(tab, 752, false, true)
  assert.equal(full.width, tab.width)
  assert.equal(full.logicalW, tab.logicalW)
  assert.ok(Math.abs(full.height * 360 / full.width - 752) < 0.5)
  assert.equal(update(full, 454, true, false), full)
  assert.equal(update(full, 752, false, false), full)
  assert.equal(update(full, 696, false, false), full)
})
test('Dynamic sizing follows device pixels, preserves DPI and ignores IME', () => {
  const base = displayFor(360, 780, 'auto', 150, true, 3)
  assert.equal(base.width, 1080)
  assert.equal(displayOnResize(base, 360, 420, true, 150, 3, false, true), base)
  const next = displayOnResize(base, 440, 810, true, 150, 3, false, false)
  assert.equal(next.logicalW, 880)
  assert.equal(next.height, 2430)
  assert.equal(
    displayOnResize(next, 440, 810, true, 150, 3, false, false),
    next,
  )
})
test('Terminal special keys, history, tab completion, isolation, and exit', () => {
  let data = '',
    closed = false
  const input = demoShell(
    (v) => (data += v),
    () => (closed = true),
    'linux.local',
    () => 60,
  )
  input('cd Doc')
  input(encodeKey('Tab'))
  input('\r')
  assert.match(data, /Documents/)
  input('pwd\r')
  data = ''
  input(encodeKey('ArrowUp'))
  input('\r')
  assert.match(data, /\/home\/demo\/Documents/)
  input('cat hello.txt\r')
  assert.match(data, /Hello, Linux!/)
  input('exit')
  input(encodeKey('c', true))
  assert.equal(closed, false)
  input('exit\r')
  assert.equal(closed, true)
  assert.equal(encodeKey('Pg Up'), '\x1b[5~')
  assert.equal(encodeKey('b', false, true), '\x1bb')
})

test('Auto captures initial device pixels independently of remote desktop scaling', () => {
  const s = displayFor(1280, 720, 'auto', 175, false, 1.75)
  assert.deepEqual(s, { width: 2240, height: 1260, logicalW: 1280, logicalH: 720 })
  assert.equal(displayOnResize(s, 1280, 440, true, 175, 1.75, true, true), s)
})
