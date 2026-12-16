import test from 'node:test'
import assert from 'node:assert/strict'
import 'vue'
test('Fullscreen starts on first mobile interaction, respects exit and supports manual toggle', async () => {
  const callbacks = new Map()
  let calls = 0
  const root = {
    async requestFullscreen({ navigationUI }) {
      assert.equal(navigationUI, calls ? 'show' : 'hide')
      calls++
      doc.fullscreenElement = root
    },
  }
  const doc = {
    documentElement: root,
    fullscreenElement: null,
    async exitFullscreen() {
      doc.fullscreenElement = null
    },
    addEventListener(event, fn) {
      callbacks.set(event, fn)
    },
    removeEventListener(event) {
      callbacks.delete(event)
    },
  }
  globalThis.document = doc
  globalThis.window = Object.assign(new EventTarget(), {
    setTimeout,
    matchMedia: () => ({ matches: false }),
  })
  try {
    const { installFullscreen, fullscreen, toggleFullscreen, restoreOffer } =
      await import('../src/lib/fullscreen.ts')
    const clear = installFullscreen(() => true)
    const touch = (button = false) =>
      callbacks.get('pointerup')({
        pointerType: 'touch',
        isTrusted: true,
        target: { closest: () => button },
      })
    touch(true)
    assert.equal(calls, 0)
    touch()
    await Promise.resolve()
    assert.equal(fullscreen.value, true)
    await toggleFullscreen()
    touch()
    assert.equal(fullscreen.value, false)
    assert.equal(calls, 1)
    globalThis.location = { search: '?imeMode=system' }
    await toggleFullscreen()
    assert.equal(fullscreen.value, true)
    // Backgrounding can remove fullscreen before or after visibilitychange.
    for (const early of [false, true]) {
      if (early) window.dispatchEvent(new Event('blur'))
      if (!early) {
        doc.hidden = true
        callbacks.get('visibilitychange')()
      }
      doc.fullscreenElement = null
      callbacks.get('fullscreenchange')()
      doc.hidden = true
      callbacks.get('visibilitychange')()
      assert.equal(restoreOffer.value, false)
      const before = calls
      doc.hidden = false
      callbacks.get('visibilitychange')()
      assert.equal(restoreOffer.value, true)
      touch(true)
      assert.equal(calls, before)
      touch()
      await Promise.resolve()
      assert.equal(calls, before + 1)
      assert.equal(fullscreen.value, true)
      assert.equal(restoreOffer.value, false)
    }
    doc.hidden = true
    callbacks.get('visibilitychange')()
    doc.hidden = false
    callbacks.get('visibilitychange')()
    assert.equal(restoreOffer.value, false)
    doc.fullscreenElement = null
    callbacks.get('fullscreenchange')()
    assert.equal(fullscreen.value, false)
    const beforeExit = calls
    doc.hidden = true
    callbacks.get('visibilitychange')()
    doc.hidden = false
    callbacks.get('visibilitychange')()
    touch()
    assert.equal(calls, beforeExit)
    clear()
    assert.equal(callbacks.size, 0)
  } finally {
    delete globalThis.window
    delete globalThis.location
    delete globalThis.document
  }
})
