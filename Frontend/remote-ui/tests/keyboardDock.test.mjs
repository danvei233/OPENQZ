import test from 'node:test'
import assert from 'node:assert/strict'
import {
  floatingKeyboard,
  createSessionPolicy,
} from '../src/lib/keyboardDock.ts'
import { keyboardGeometry } from '../src/lib/session.ts'
import { readFileSync } from 'node:fs'
test('safe viewport and native resize are the default even with API support', () => {
  assert.match(
    readFileSync(new URL('../index.html', import.meta.url), 'utf8'),
    /viewport-fit=contain, interactive-widget=resizes-content/,
  )
  for (const filename of ['App.vue', 'components/Keyboard.vue']) {
    assert.doesNotMatch(
      readFileSync(new URL('../src/' + filename, import.meta.url), 'utf8'),
      /resizes-visual|overlaysContent\s*=(?!=)|fullscreenCoordinates|imeNav|winremote\.ime/,
    )
  }
})
test('partial resize reserves only the remaining overlap', () => {
  assert.deepEqual(
    keyboardGeometry(
      792,
      736,
      454,
      false,
      { top: 494, width: 360, height: 282 },
      360,
    ),
    { native: true, inset: 242 },
  )
})
test('floating geometry, CSS only, normal docked and fullscreen offsets', () => {
  assert.equal(
    floatingKeyboard(1200, 800, { width: 430, height: 300, top: 500 }),
    true,
  )
  assert.equal(
    floatingKeyboard(1200, 800, { width: 1200, height: 300, top: 190 }),
    true,
  )
  assert.equal(floatingKeyboard(1200, 800, undefined, 410), true)
  assert.equal(
    floatingKeyboard(360, 792, { width: 360, height: 298, top: 454 }),
    false,
  )
  assert.equal(
    floatingKeyboard(360, 792, { width: 360, height: 298, top: 494 }),
    false,
  )
})
test('fullscreen policy uses reported top 494 even with height 282, and releases without double offset', () => {
  const vk = { overlaysContent: false }
  const policy = createSessionPolicy()
  policy.set(true, vk)
  assert.equal(vk.overlaysContent, true)
  const layout = vk.overlaysContent ? 792 : 454
  const result = keyboardGeometry(
    792,
    layout,
    layout,
    false,
    { width: 360, top: 494, height: 282 },
    360,
  )
  assert.equal(layout - result.inset, 494)
  policy.set(false)
  assert.equal(vk.overlaysContent, false)
  assert.equal(keyboardGeometry(792, 454, 454, false).inset, 0)
})
test('no geometry falls back once until leaving fullscreen, including permission failure', () => {
  const policy = createSessionPolicy()
  const vk = { overlaysContent: false }
  policy.set(true, vk)
  policy.missingBounds('before')
  policy.missingBounds('after')
  assert.equal(policy.previous(), 'before')
  policy.set(true, vk)
  assert.equal(vk.overlaysContent, false)
  assert.equal(policy.failed(), true)
  policy.set(false)
  assert.equal(policy.previous(), '')
  policy.set(true, vk)
  assert.equal(vk.overlaysContent, true)
  policy.set(false)
  policy.set(true, Object.freeze({ overlaysContent: false }))
  assert.equal(policy.active(), false)
  policy.set(false)
  const external = { overlaysContent: true }
  policy.set(true, external)
  policy.set(false)
  assert.equal(external.overlaysContent, true)
})
