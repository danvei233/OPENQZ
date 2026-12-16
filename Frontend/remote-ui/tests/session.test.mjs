import test from 'node:test'
import assert from 'node:assert/strict'
import {
  axisOffset,
  fitScale,
  screenSize,
  mapPoint,
  moveCursor,
  anchorZoom,
  buttonFor,
  shortcutKeys,
  navigation,
  numbers,
} from '../src/lib/session.ts'
test('Absolute tap coordinates include viewport translation and zoom', () => {
  assert.deepEqual(
    mapPoint({ x: 30, y: 60 }, { x: -100, y: 20 }, 0.5, 1200, 800),
    { x: 260, y: 80 },
  )
})
test('Relative mode keeps cursor position across taps and accumulates drags', () => {
  let p = { x: 160, y: 120 }
  for (const d of [
    { x: 0, y: 0 },
    { x: 15, y: -5 },
    { x: -10, y: 20 },
  ])
    p = moveCursor(p, d, 0.5, 1000, 700)
  assert.deepEqual(p, { x: 170, y: 150 })
  assert.deepEqual(moveCursor(p, { x: 1234, y: -1000 }, 1, 1000, 700), {
    x: 999,
    y: 0,
  })
})
test('Swap affects primary and secondary buttons in both directions', () => {
  assert.deepEqual(
    [
      buttonFor(false, false),
      buttonFor(true, false),
      buttonFor(false, true),
      buttonFor(true, true),
    ],
    [0, 2, 2, 0],
  )
})
test('Pinch keeps the remote point beneath the center', () => {
  const c = { x: 134, y: 258 },
    prev = { x: -35, y: -78 },
    next = anchorZoom(c, prev, 1.9)
  assert.deepEqual(
    mapPoint(c, next, 1.9, 900, 900),
    mapPoint(c, prev, 1, 900, 900),
  )
})
test('Fixed display fits portrait or landscape and includes desktop scaling', () => {
  const s = screenSize(360, 792, '1604x768', 125)
  assert.equal(s.logicalW, 1283.2)
  assert.equal(s.logicalH, 614.4)
  for (const [w, h] of [
    [360, 792],
    [860, 398],
    [1440, 900],
  ]) {
    const z = fitScale(w, h, s.logicalW, s.logicalH)
    assert.ok(s.logicalW * z <= w + 0.01 && s.logicalH * z <= h + 0.01)
    assert.ok(axisOffset(0, h, s.logicalH * z) >= -0.01)
  }
})
test('Panning is bounded and small content is centered', () => {
  assert.equal(axisOffset(320, 360, 990), 0)
  assert.equal(axisOffset(-900, 360, 990), -630)
  assert.equal(axisOffset(-90, 360, 200), 80)
})
test('Keyboard order and right-hand key layouts', () => {
  assert.deepEqual(shortcutKeys, [
    'Win',
    'Shift',
    'Ctrl',
    'Alt',
    'AltGr',
    'Del',
    'Esc',
    'Tab',
  ])
  assert.equal(navigation.length, 12)
  assert.equal(navigation[4], '')
  assert.deepEqual(numbers, [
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
  ])
})

import {
  keyboardGeometry,
  singleAction,
  directStroke,
  anchoredView,
  nearTap,
  classifyPair,
} from '../src/lib/session.ts'
test('The IME height is charged only once across all Android resize modes', () => {
  for (const [layout, visible, inset] of [
    [792, 480, 312],
    [480, 480, 0],
    [630, 480, 150],
    [480, 792, 0],
  ]) {
    const metrics = keyboardGeometry(792, layout, visible, false)
    assert.equal(metrics.native, true)
    assert.equal(metrics.inset, inset)
    assert.equal(layout - metrics.inset, 480)
  }
  assert.equal(keyboardGeometry(792, 792, 771, false).native, false)
  assert.deepEqual(keyboardGeometry(792, 480, 480, true), {
    native: false,
    inset: 0,
  })
})
test('One-finger tracking never enters scrolling or panning in pointer mode', () => {
  assert.equal(singleAction('mouse', false, false, false), 'cursor')
  assert.equal(singleAction('touch', false, false, false), 'direct')
  assert.equal(singleAction('mouse', false, true, false), 'drag')
  assert.equal(singleAction('mouse', true, false, true), 'pan')
})
test('Direct touch can grab windows sideways, or in any direction after a pause', () => {
  assert.equal(directStroke({x: -22, y: 1}, 25), 'drag')
  assert.equal(directStroke({x: 1, y: -18}, 25), 'scroll')
  assert.equal(directStroke({x: 1, y: -18}, 220), 'drag')
})
test('A slide after tapping a distant point is not a drag', () => {
  assert.equal(nearTap({ x: 48, y: 60 }, { x: 124, y: 122 }, 120), false)
  assert.equal(nearTap({ x: 48, y: 60 }, { x: 49, y: 61 }, 120), true)
  assert.equal(nearTap({ x: 48, y: 60 }, { x: 49, y: 61 }, 410), false)
})
test('Two-finger input locks direction and never zooms during a scroll', () => {
  assert.equal(classifyPair('pending', 3, 1, true, false), 'pending')
  const scroll = classifyPair('pending', 1, 7, true, false)
  assert.equal(scroll, 'scroll')
  assert.equal(classifyPair(scroll, 18, 11, true, false), 'scroll')
  assert.equal(classifyPair('pending', 13, 6, true, false), 'pinch')
  assert.equal(classifyPair('pending', 1, 12, true, true), 'drag')
})
test('Pinching while translating keeps the original point under both fingers', () => {
  const anchor = { x: 170, y: 205 },
    center = { x: 149, y: 334 }
  const scale = 1.25
  assert.deepEqual(
    mapPoint(center, anchoredView(anchor, center, scale), scale, 500, 550),
    anchor,
  )
})

import { barFraction, swipeAxis, wheelVector } from '../src/lib/session.ts'
import { fileSystem } from '../src/lib/files.ts'
test('Win grip follows the finger, clamps at both edges and has a normalized position', () => {
  assert.equal(barFraction(0.5, 75, 300), 0.75)
  assert.equal(barFraction(0.5, -999, 210), 0)
  assert.equal(barFraction(0.5, 999, 210), 1)
  assert.equal(barFraction(0.5, 4, 0), 0.5)
})
test('Swiping left reveals the right side without vertical drift', () => {
  const p = { x: -60, y: 4 }
  assert.deepEqual(wheelVector(p, swipeAxis(p), 0.5), { x: 120, y: 0 })
})
test('Swiping up reveals lower rows, and free diagonals keep both deltas', () => {
  const p = { x: 2, y: -40 }
  assert.deepEqual(wheelVector(p, swipeAxis(p), 2), { x: 0, y: 20 })
  const q = { x: 30, y: 29 }
  assert.deepEqual(wheelVector(q, swipeAxis(q), 1), { x: -30, y: -29 })
})
test('Even the tall mobile preview has content to scroll and its data is session-local', () => {
  const a = fileSystem(),
    b = fileSystem()
  assert.ok(a.vhd.length * 24.5 > 2000)
  assert.equal(new Set(a.vhd.map((f) => f.name)).size, a.vhd.length)
  a.vhd[0].name = 'test'
  assert.equal(b.vhd[0].name, '11.vhdx')
})

test('175% scaling keeps the last native row and column reachable', () => {
  const end = { x: 1280, y: 720 }
  const zero = { x: 0, y: 0 }
  for (const point of [mapPoint(end, zero, 1, 1280, 720, 1.75), moveCursor(zero, end, 1, 1280, 720, 1.75)]) {
    assert.equal(Math.round(point.x * 1.75), 2239)
    assert.equal(Math.round(point.y * 1.75), 1259)
  }
})
