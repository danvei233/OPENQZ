import test from 'node:test'
import assert from 'node:assert/strict'
import { terminalGestures } from '../src/lib/terminalGestures.ts'
import { keyboardGeometry } from '../src/lib/session.ts'
function device() {
  const state = { font: 12, scroll: 0, taps: 0 }
  return {
    state,
    ...terminalGestures(
      () => state.font,
      (n) => (state.font = n),
      (n) => (state.scroll += n),
      () => state.taps++,
    ),
  }
}
test('Keyboard top wins over a stale fullscreen viewport and does not double count a cutout', () => {
  const vk = { width: 360, top: 494, height: 298 }
  for (const bottom of [792, 690, 494]) {
    const g = keyboardGeometry(792, bottom, 454, false, vk)
    assert.equal(g.native, true)
    assert.equal(bottom - g.inset, 494)
  }
  assert.equal(
    keyboardGeometry(792, 792, 792, false, { top: 0, height: 0, width: 0 })
      .native,
    false,
  )
  assert.equal(keyboardGeometry(792, 792, 792, true, vk).inset, 0)
})
test('Pinch scales relative to initial size without opening the keyboard or scrolling after one finger lifts', () => {
  const d = device()
  d.begin(1, { x: 20, y: 60 })
  d.begin(2, { x: 120, y: 60 })
  d.move(2, { x: 170, y: 60 })
  assert.equal(d.state.font, 18)
  d.move(2, { x: 220, y: 60 })
  assert.equal(d.state.font, 24)
  d.move(2, { x: 325, y: 60 })
  assert.equal(d.state.font, 26)
  d.move(2, { x: 70, y: 60 })
  assert.equal(d.state.font, 8)
  d.end(2, { x: 70, y: 60 })
  d.move(1, { x: 20, y: 150 })
  d.end(1, { x: 20, y: 150 })
  assert.deepEqual(d.state, { font: 8, scroll: 0, taps: 0 })
})
test('Only a single stationary tap opens the keyboard', () => {
  const d = device()
  d.begin(1, { x: 10, y: 150 })
  d.end(1, { x: 10, y: 105 })
  d.begin(1, { x: 10, y: 150 })
  d.end(1, { x: 110, y: 150 })
  d.begin(2, { x: 10, y: 80 })
  d.end(2, { x: 10, y: 80 }, true)
  assert.deepEqual(d.state, { font: 12, scroll: 3, taps: 0 })
  d.begin(3, { x: 10, y: 80 })
  d.end(3, { x: 11, y: 81 })
  assert.equal(d.state.taps, 1)
})

test('Non-fullscreen ignores mismatched keyboard coordinates and does not move the strip to the title bar', () => {
  // Android address bar present, IME at 398 CSS px. Some hosts also expose
  // a second, incompatible keyboard rectangle in screen coordinates.
  const bogus = { top: 40, height: 298, width: 360 }
  for (const layout of [696, 532, 398]) {
    const g = keyboardGeometry(696, layout, 398, false, bogus)
    assert.equal(g.native, true)
    assert.equal(layout - g.inset, 398)
  }
  assert.deepEqual(keyboardGeometry(696, 696, 696, false, bogus), {
    native: false,
    inset: 0,
  })
})
test('Viewport restoration clears the IME inset with no fallback keyboard', () => {
  const frames = [
    [696, 398],
    [398, 398],
    [581, 581],
    [696, 696],
  ]
  const states = frames.map(([layout, visual]) =>
    keyboardGeometry(696, layout, visual, false),
  )
  assert.deepEqual(
    states.map((s) => s.inset),
    [298, 0, 0, 0],
  )
  assert.deepEqual(
    states.map((s) => s.native),
    [true, true, true, false],
  )
})

test('Client origin wins when a keyboard does not extend to the screen edge', () => {
  for (const [top, height] of [
    [494, 282],
    [494, 298],
    [454, 298],
  ]) {
    const rect = { top, height, width: 360 }
    const g = keyboardGeometry(792, 792, 510, false, rect, 360)
    assert.equal(792 - g.inset, top)
  }
})
test('Unknown keyboard origin uses visual viewport, never screen minus height', () => {
  const rect = { top: 0, width: 360, height: 298 }
  assert.equal(keyboardGeometry(792, 792, 481, false, rect, 360).inset, 311)
  assert.equal(keyboardGeometry(792, 792, 792, false, rect, 360).inset, 0)
})
test('Layout wins over stale keyboard geometry on native resize', () => {
  assert.deepEqual(
    keyboardGeometry(
      792,
      494,
      494,
      false,
      { width: 360, height: 338, top: 454 },
      360,
    ),
    { native: true, inset: 0 },
  )
})
