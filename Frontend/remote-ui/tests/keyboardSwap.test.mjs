import test from 'node:test'
import assert from 'node:assert/strict'
import { keyboardSwap } from '../src/lib/keyboardSwap.ts'

for (const back of [false, true]) {
  const [a, b] = back ? [550, 494] : [494, 550]
  test(
    (back ? 'ABC' : '123') +
      ' follows IME progress monotonically including stale events',
    () => {
      const move = keyboardSwap(a, b, 792, 494, back, false)
      const sample = (t, f) => move(t, back ? 792 - 298 * f : 494 + 298 * f)
      assert.equal(sample(0, 0).y, a)
      assert.equal(sample(35, 0.25).y, a + (b - a) / 4)
      assert.equal(sample(65, 0.5).y, (a + b) / 2)
      assert.equal(sample(85, 0.15).y, (a + b) / 2)
      assert.equal(sample(115, 0.75).y, a + (3 * (b - a)) / 4)
      assert.deepEqual(sample(160, 1), { y: b, done: true })
    },
  )
  test(
    (back ? 'ABC' : '123') +
      ' interpolates a single browser update without overshoot',
    () => {
      const move = keyboardSwap(a, b, 792, 494, back, false)
      let y = a
      for (let t = 0; t <= 320; t += 16) {
        const state = move(t, back ? 494 : 792)
        assert.ok(
          (state.y - y) * (b - a) >= 0 && state.y >= 494 && state.y <= 550,
        )
        y = state.y
      }
      assert.equal(y, b)
      assert.equal(keyboardSwap(a, b, 792, 494, back, true)(0, 600).y, b)
    },
  )
}
